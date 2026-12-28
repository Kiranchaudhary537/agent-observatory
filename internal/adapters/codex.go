package adapters

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

type Codex struct{ Root string }

func (c Codex) Name() string { return "codex" }

func (c Codex) Files() []string {
	return jsonlFiles(filepath.Join(c.Root, "sessions"), nil)
}

func (c Codex) Parse(s *model.Session, line []byte) {
	r := decodeLine(line)
	t := r.time("timestamp")
	p := r.nested("payload")
	seen(s, t)

	switch r.str("type") {
	case "session_meta":
		s.ID = p.str("id")
		setCWD(s, p.str("cwd"))
		s.Entrypoint = p.str("originator")
		s.Parent = p.nested("source").nested("subagent").nested("thread_spawn").str("parent_thread_id")
	case "turn_context":
		if m := p.str("model"); m != "" {
			s.SetModel(t, m)
		}
	case "event_msg":
		switch p.str("type") {
		case "task_started":
			s.Turns++
			s.Prompt = "" // its message comes on a later line
			s.Push(t, "user", "Task started")
			s.Set(model.StateWorking, model.BasisInferred, "Task started")
		case "task_complete":
			s.Push(t, "task", "Task complete")
			s.Set(model.StateFinished, model.BasisExplicit, "Task complete")
		case "turn_aborted":
			s.Push(t, "task", "Turn aborted")
			s.Set(model.StateIdle, model.BasisExplicit, "Interrupted, your turn")
		case "error":
			s.Push(t, "error", "Codex reported an error")
			s.Set(model.StateFailed, model.BasisExplicit, "Codex reported an error")
		case "token_count":
			// Codex reports running totals, so replace instead of adding.
			if total := p.nested("info").nested("total_token_usage"); total != nil {
				s.InputTokens = total.int("input_tokens")
				s.OutputTokens = total.int("output_tokens")
				s.CacheTokens = total.int("cached_input_tokens")
			}
		}
	case "response_item":
		switch kind := p.str("type"); kind {
		case "message":
			switch p.str("role") {
			case "user":
				deriveGoal(s, contentOf(p).text)
			case "assistant":
				// Codex also writes messages mid-task; only task_complete ends a turn.
				s.Push(t, "assistant", "Agent replied")
				if s.State != model.StateFinished {
					s.Set(model.StateWorking, model.BasisInferred, "Writing a response")
				}
			}
		case "function_call", "custom_tool_call", "local_shell_call":
			name := p.str("name")
			if name == "" {
				name = kind
			}
			for _, command := range codexCommands(p) {
				noteRisks(s, t, model.Call{ID: p.str("call_id"), Command: command})
			}
			useTool(s, t, name)
		case "function_call_output", "custom_tool_call_output":
			s.Set(model.StateWorking, model.BasisInferred, "Tool finished, model working")
		}
	}
}

func ReadCodexTitles(indexPath string) map[string]string {
	titles := map[string]string{}
	b, err := os.ReadFile(indexPath)
	if err != nil {
		return titles
	}
	for _, line := range bytes.Split(b, []byte("\n")) {
		var e struct {
			ID   string `json:"id"`
			Name string `json:"thread_name"`
		}
		if json.Unmarshal(line, &e) == nil && e.Name != "" {
			titles[e.ID] = clampGoal(e.Name)
		}
	}
	return titles
}
