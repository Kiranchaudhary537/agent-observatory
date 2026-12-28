package adapters

import (
	"encoding/json"
	"io/fs"
	"os"
	"strings"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

const noCredits = "Insufficient credits"

type CommandCode struct{ Root string }

func (c CommandCode) Name() string { return "command-code" }

func (c CommandCode) Files() []string {
	return jsonlFiles(c.Root, func(p string, _ fs.DirEntry) bool {
		return strings.HasSuffix(p, ".checkpoints.jsonl") || strings.HasSuffix(p, ".prompts.jsonl")
	})
}

func (c CommandCode) Parse(s *model.Session, line []byte) {
	r := decodeLine(line)
	t := r.time("timestamp")
	switch r.str("type") {
	case "session":
		setCWD(s, r.str("cwd"))
	case "session_info":
		if name := r.str("name"); name != "" {
			s.Title, s.GoalDerived = clampGoal(name), false
		}
	case "message":
		msg := r.nested("message")
		body := contentOf(msg)
		if m := r.str("model"); m != "" {
			s.SetModel(t, m)
		}
		usage := r.nested("usage")
		s.InputTokens += usage.int("inputTokens")
		s.OutputTokens += usage.int("outputTokens")
		s.CacheTokens += usage.int("cacheReadTokens") + usage.int("cacheWriteTokens")
		s.CostUSD += usage.float("costUsd")

		switch msg.str("role") {
		case "user":
			switch {
			case body.toolResult:
				ended(s, t, body.answers)
				s.Set(model.StateWorking, model.BasisInferred, "Tool finished, model working")
			// Command Code logs this billing error as a user message.
			case strings.TrimSpace(body.text) == noCredits:
				s.NoCreditsAt = t
				s.Push(t, "error", noCredits)
				s.Set(model.StateFailed, model.BasisExplicit, noCredits)
			case body.hasText:
				s.Pending = nil
				s.Turns++
				s.Asked = false
				deriveGoal(s, body.text)
				s.Push(t, "user", "You sent a message")
				s.Set(model.StateWorking, model.BasisInferred, "Awaiting model response")
			}
		case "assistant":
			// "agent:*" replies are billed to the other harness, not to Command Code.
			if !strings.HasPrefix(s.Model, "agent:") {
				s.RepliedAt = t
			}
			if body.tool != "" {
				started(s, t, body.calls)
				useTool(s, t, body.tool)
			} else if body.hasText {
				replied(s, t, body.last)
			}
		}
	}
	seen(s, t)
}

// ReadTitle returns the title from the session's sidecar file, if it has one.
func (c CommandCode) ReadTitle(sessionFile string) string {
	b, err := os.ReadFile(strings.TrimSuffix(sessionFile, ".jsonl") + ".meta.json")
	if err != nil {
		return ""
	}
	var m struct {
		Title string `json:"title"`
	}
	_ = json.Unmarshal(b, &m)
	return clampGoal(m.Title)
}
