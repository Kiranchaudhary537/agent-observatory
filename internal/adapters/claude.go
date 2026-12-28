package adapters

import (
	"io/fs"
	"strings"

	"agent-observatory/internal/model"
)

type Claude struct{ Root string }

func (c Claude) Name() string { return "claude-code" }

func (c Claude) Files() []string {
	return jsonlFiles(c.Root, func(_ string, d fs.DirEntry) bool {
		return d.IsDir() && d.Name() == "subagents"
	})
}

func (c Claude) Parse(s *model.Session, line []byte) {
	r := decodeLine(line)
	t := r.time("timestamp")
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
		seen(s, t)
		body := contentOf(r.nested("message"))
		switch {
		case r.bool("isMeta"):
		case strings.HasPrefix(body.text, "[Request interrupted"):
			s.Push(t, "user", "You interrupted")
			s.Set(model.StateIdle, model.BasisExplicit, "Interrupted, your turn")
		case body.toolResult:
			s.Set(model.StateWorking, model.BasisInferred, "Tool finished, model working")
		// Local slash commands and their output never reach the model.
		case strings.HasPrefix(body.text, "<command-") || strings.HasPrefix(body.text, "<local-command"):
		case body.hasText:
			s.Turns++
			deriveGoal(s, body.text)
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
			useTool(s, t, body.tool)
		case body.hasText && msg.str("stop_reason") != "tool_use":
			s.Push(t, "assistant", "Agent replied")
			s.Set(model.StateIdle, model.BasisInferred, "Replied, your turn")
		default:
			s.Set(model.StateWorking, model.BasisInferred, "Thinking")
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
	}
	u := msg.nested("usage")
	cached := u.int("cache_read_input_tokens") + u.int("cache_creation_input_tokens")
	s.UsageID = id
	// The other harnesses include cached tokens in their input count, so match them.
	s.UsageCounts = [3]int64{u.int("input_tokens") + cached, u.int("output_tokens"), cached}
	s.InputTokens += s.UsageCounts[0]
	s.OutputTokens += s.UsageCounts[1]
	s.CacheTokens += s.UsageCounts[2]
}
