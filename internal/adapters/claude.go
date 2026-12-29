package adapters

import (
	"regexp"
	"strings"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

type Claude struct{ Root string }

func (c Claude) Name() string { return "claude-code" }

func (c Claude) Files() []string {
	return jsonlFiles(c.Root, nil)
}

func (c Claude) Parse(s *model.Session, line []byte) {
	r := decodeLine(line)
	t := r.time("timestamp")
	if strings.HasPrefix(s.ID, "agent-") && r.bool("isSidechain") {
		s.Parent = r.str("sessionId") // a subagent's own log
	}
	// A fork starts with a copy of the original's log. That work belongs to the original.
	if r["forkedFrom"] != nil {
		s.ForkedFrom = r.nested("forkedFrom").str("sessionId")
		setCWD(s, r.str("cwd"))
		s.Visited = nil // the original went there, not this one
		if r.str("type") == "user" && !r.bool("isMeta") {
			deriveGoal(s, contentOf(r.nested("message")).text)
		}
		return
	}
	switch r.str("type") {
	case "ai-title":
		if title := r.str("aiTitle"); title != "" {
			s.Title, s.GoalDerived = clampGoal(title), false
		}
	case "cost-state":
		s.CostUSD = r.float("totalCostUSD")
	case "user":
		setCWD(s, r.str("cwd"))
		s.GitBranch = r.str("gitBranch")
		s.Entrypoint = r.str("entrypoint")
		seen(s, t)
		body := contentOf(r.nested("message"))
		backgroundEnded(s, body.text)
		noteProject(s, body.text)
		from := r.nested("origin")
		if from.str("kind") == "peer" && from.str("senderTaskId") == "" { // a subagent's report names its task
			s.Peers = append(s.Peers, model.Peer{From: from.str("from"), Name: from.str("name"), At: t})
			s.Push(t, "user", "Another session sent a message")
		}
		switch {
		case r.bool("isMeta"), r.bool("isCompactSummary"): // not typed by you
		case strings.HasPrefix(body.text, "[Request interrupted"):
			s.Pending = nil
			s.Push(t, "user", "You interrupted")
			s.Set(model.StateIdle, model.BasisExplicit, "Interrupted, your turn")
		case body.toolResult:
			if id := r.nested("toolUseResult").str("backgroundTaskId"); id != "" && len(body.answers) > 0 {
				inBackground(s, t, id, body.answers[0].id)
			}
			toolErrors(s, t, body.errors)
			ended(s, t, body.answers, shellEdits(r)...)
			s.Set(model.StateWorking, model.BasisInferred, "Tool finished, model working")
		// Local slash commands and their output never reach the model.
		case strings.HasPrefix(body.text, "<command-") || strings.HasPrefix(body.text, "<local-command"):
		case body.hasText:
			s.Asked = false
			if kind := from.str("kind"); kind != "" && kind != "human" { // not typed by you
				s.Set(model.StateWorking, model.BasisInferred, "Awaiting model response")
				break
			}
			s.Pending = nil
			s.Turns++
			s.Errors = model.Errors{}
			deriveGoal(s, unwrap(body.text))
			s.Push(t, "user", "You sent a message")
			s.Set(model.StateWorking, model.BasisInferred, "Awaiting model response")
		}
	case "assistant":
		seen(s, t)
		msg := r.nested("message")
		if r.bool("isApiErrorMessage") {
			reason := strings.ReplaceAll(r.str("error"), "_", " ")
			if reason == "" {
				reason = "unknown"
			}
			s.Push(t, "error", "API error: "+reason)
			s.Set(model.StateFailed, model.BasisExplicit, "API error: "+reason)
			return
		}
		if m := msg.str("model"); m != "" && m != "<synthetic>" {
			s.SetModel(t, m)
		}
		addClaudeUsage(s, msg)
		body := contentOf(msg)
		switch {
		case body.tool != "":
			started(s, t, body.calls)
			useTool(s, t, body.tool)
		case body.hasText && msg.str("stop_reason") != "tool_use":
			replied(s, t, body.last)
		default:
			s.Set(model.StateWorking, model.BasisInferred, "Thinking")
		}
	case "attachment":
		a := r.nested("attachment")
		switch a.str("type") {
		case "queued_command":
		case "prompt_snapshot":
			noteProjectName(s, a["systemPrompt"])
			return
		default:
			return
		}
		body := contentOf(rawLine{"content": a["prompt"]})
		backgroundEnded(s, body.text)
		// What you send while it works is logged only here.
		if a.nested("origin").str("kind") == "human" && body.hasText {
			s.Turns++
			s.MidTurn++
			deriveGoal(s, unwrap(body.text))
			s.Push(t, "user", "You sent a message while it was working")
		}
	case "queue-operation":
		switch r.str("operation") {
		case "enqueue":
			s.Queued++
		case "dequeue", "remove":
			s.Queued = max(0, s.Queued-1)
		}
	case "system":
		if r.str("subtype") == "compact_boundary" {
			s.Push(t, "system", "Context compacted")
		}
	}
}

// addClaudeUsage counts each API message once: Claude logs one line per content
// block and repeats the whole message's usage on every one of them.
func addClaudeUsage(s *model.Session, msg rawLine) {
	id := msg.str("id")
	if id != "" && id == s.UsageID {
		s.InputTokens -= s.UsageCounts[0]
		s.OutputTokens -= s.UsageCounts[1]
		s.CacheTokens -= s.UsageCounts[2]
		s.Weight -= s.UsageWeight
	}
	u := msg.nested("usage")
	cached := u.int("cache_read_input_tokens") + u.int("cache_creation_input_tokens")
	s.UsageID = id
	// The other harnesses include cached tokens in their input count, so match them.
	s.UsageCounts = [3]int64{u.int("input_tokens") + cached, u.int("output_tokens"), cached}
	s.InputTokens += s.UsageCounts[0]
	s.OutputTokens += s.UsageCounts[1]
	s.CacheTokens += s.UsageCounts[2]
	// Anthropic's price ratios: output 5, new input 1, written to the cache 1.25, read from it 0.1.
	weight := 5*float64(s.UsageCounts[1]) + float64(u.int("input_tokens")) +
		1.25*float64(u.int("cache_creation_input_tokens")) + 0.1*float64(u.int("cache_read_input_tokens"))
	s.UsageWeight = weight
	s.Weight += weight
}

func inBackground(s *model.Session, t time.Time, id, call string) {
	for _, c := range s.Pending {
		if c.ID == call {
			c = Shown(c)
			s.Background = append(s.Background, model.Background{ID: id, What: c.What, Command: c.Command, At: c.At, Left: t})
			return
		}
	}
}

var taskID = regexp.MustCompile(`<task-id>([\w-]+)</task-id>`)

func backgroundEnded(s *model.Session, text string) {
	if !strings.Contains(text, "<task-notification>") || !strings.Contains(text, "<status>") {
		return
	}
	for _, m := range taskID.FindAllStringSubmatch(text, -1) {
		for i := range s.Background {
			s.Background[i].Ended = s.Background[i].Ended || s.Background[i].ID == m[1]
		}
	}
}
