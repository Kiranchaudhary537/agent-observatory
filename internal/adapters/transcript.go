package adapters

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

const (
	maxText   = 20000
	maxOutput = 6000 // of a tool
)

// Hide blanks out anything in text that looks like a secret.
func Hide(text string) string {
	text = wholeSecrets.ReplaceAllString(text, "•••")
	text = seedWords.ReplaceAllString(text, "$1•••")
	text = envSecrets.ReplaceAllString(text, "$1•••")
	return secrets.ReplaceAllString(text, "$1$2$3•••")
}

// Conversations hold whole files, so these cover more shapes than a command needs.
var (
	wholeSecrets = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)|\b(?:sk|rk|pk)_(?:live|test)_\w{8,}|\bAIza[\w-]{20,}|\bglpat-[\w-]{8,}|\bnpm_\w{20,}`)
	seedWords    = regexp.MustCompile(`(?i)((?:mnemonic|seed[ _-]?phrase|recovery[ _-]?phrase)\w*["']?\s*[=:]\s*["']?)[a-z]+(?: +[a-z]+){11,23}`)
	envSecrets   = regexp.MustCompile(`(?i)\b(\w*(?:secret|token|passw(?:or)?d|passwd|api_?key|private_?key|access_?key|credentials?)\w*["']?\s*[=:]\s*["']?)[^\s"'$,;{}()<>\[\]]{8,}`)
)

func say(kind, from, text string) model.Message {
	limit := maxText
	if kind == "result" {
		limit = maxOutput
	}
	m := model.Message{Kind: kind, From: from}
	// Hide before cutting, so a cut cannot leave half a secret unrecognized.
	r := []rune(strings.TrimSpace(Hide(text)))
	if len(r) > limit {
		m.Cut = len(r) - limit
		r = r[:limit]
	}
	m.Text = string(r)
	return m
}

type block struct {
	Type, Text, Thinking, Name, ID string
	Input                          json.RawMessage
	Content                        json.RawMessage
	Of                             string `json:"tool_use_id"`
	Bad                            bool   `json:"is_error"`
}

func blocksOf(raw json.RawMessage) []block {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []block{{Type: "text", Text: s}}
	}
	var out []block
	_ = json.Unmarshal(raw, &out)
	return out
}

// pretty shows a tool's input: the command itself, or else its fields.
func pretty(input json.RawMessage) string {
	var fields map[string]any
	if json.Unmarshal(input, &fields) != nil {
		var s string
		if json.Unmarshal(input, &s) == nil {
			return s
		}
		return string(input)
	}
	if command, ok := fields["command"].(string); ok {
		return command
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(fields)
	return b.String()
}

func messagesIn(raw json.RawMessage, textKind, from string) []model.Message {
	var out []model.Message
	for _, b := range blocksOf(raw) {
		switch b.Type {
		case "text", "input_text", "output_text":
			if strings.TrimSpace(b.Text) != "" {
				from := from
				if isRelay(b.Text) {
					from = "Task from the Claude project"
				}
				out = append(out, say(textKind, from, unwrap(b.Text)))
			}
		case "thinking":
			if strings.TrimSpace(b.Thinking) != "" {
				out = append(out, say("thinking", "", b.Thinking))
			}
		case "tool_use":
			m := say("tool", b.Name, pretty(b.Input))
			m.What = Shown(callOf(b.ID, b.Name, b.Input)).What
			m.Call = b.ID
			out = append(out, m)
		case "tool_result":
			m := say("result", "", plain(string(b.Content)))
			m.Call, m.Bad = b.Of, b.Bad
			out = append(out, m)
		case "image", "document":
			out = append(out, say(textKind, from, "["+b.Type+" attached]"))
		}
	}
	return out
}

// Messages returns what one log line adds to the conversation.
func Messages(harness string, line []byte) []model.Message {
	r := decodeLine(line)
	var out []model.Message
	switch harness {
	case "claude-code":
		out = claudeMessages(r)
	case "command-code":
		if msg := r.nested("message"); r.str("type") == "message" {
			kind := "reply"
			if msg.str("role") == "user" {
				kind = "prompt"
			}
			out = messagesIn(msg["content"], kind, "")
		}
	case "codex":
		if r.str("type") == "response_item" {
			out = codexMessages(r.nested("payload"))
		}
	}
	for i := range out {
		out[i].At = r.time("timestamp")
	}
	return out
}

func claudeMessages(r rawLine) []model.Message {
	msg := r.nested("message")
	switch r.str("type") {
	case "assistant":
		if r.bool("isApiErrorMessage") {
			return []model.Message{say("note", "", "API error: "+strings.ReplaceAll(r.str("error"), "_", " "))}
		}
		return messagesIn(msg["content"], "reply", "")
	case "user":
		kind, from := "prompt", ""
		switch origin := r.nested("origin").str("kind"); {
		case r.bool("isCompactSummary"):
			kind, from = "auto", "Summary of the earlier conversation"
		case r.bool("isMeta"):
			kind, from = "auto", "Claude Code"
		case origin != "" && origin != "human":
			kind, from = "auto", sender(origin)
		}
		return messagesIn(msg["content"], kind, from)
	case "attachment":
		a := r.nested("attachment")
		switch a.str("type") {
		case "queued_command": // typed or sent while the agent was working
			switch origin := a.nested("origin").str("kind"); origin {
			case "human":
				return messagesIn(a["prompt"], "prompt", "while it was working")
			case "unclassified": // a copy of a message that is logged anyway
			default:
				return messagesIn(a["prompt"], "auto", sender(origin))
			}
		case "prompt_snapshot":
			var parts []string
			_ = json.Unmarshal(a["systemPrompt"], &parts)
			if len(parts) > 0 {
				return []model.Message{say("system", "System prompt", strings.Join(parts, "\n\n"))}
			}
		}
	case "system":
		if r.str("subtype") == "compact_boundary" {
			return []model.Message{say("note", "", "Context compacted")}
		}
	}
	return nil
}

func sender(origin string) string {
	switch origin {
	case "task-notification":
		return "Background work reported back"
	case "peer":
		return "Another session"
	}
	return "Sent automatically"
}

func codexMessages(p rawLine) []model.Message {
	switch p.str("type") {
	case "message":
		switch p.str("role") {
		case "assistant":
			return messagesIn(p["content"], "reply", "")
		case "developer":
			return messagesIn(p["content"], "system", "Instructions from Codex")
		case "user":
			out := messagesIn(p["content"], "prompt", "")
			for i := range out {
				if !isGoalText(out[i].Text) {
					out[i].Kind, out[i].From = "auto", "Codex"
				}
			}
			return out
		}
	case "agent_message":
		return messagesIn(p["content"], "auto", "Another agent")
	case "reasoning":
		var parts []struct{ Text string }
		_ = json.Unmarshal(p["summary"], &parts)
		var out []model.Message
		for _, part := range parts {
			out = append(out, say("thinking", "", part.Text))
		}
		return out
	case "function_call", "custom_tool_call", "local_shell_call":
		input := p["input"]
		if input == nil {
			input = p["arguments"]
		}
		if input == nil {
			input = p["action"]
		}
		m := say("tool", p.str("name"), pretty(input))
		m.Call = p.str("call_id")
		return []model.Message{m}
	case "function_call_output", "custom_tool_call_output":
		text := p.str("output")
		if text == "" {
			text = plain(string(p["output"]))
		}
		m := say("result", "", text)
		m.Call = p.str("call_id")
		return []model.Message{m}
	}
	return nil
}

var codexCmd = regexp.MustCompile(`"?\b(?:cmd|command)"?\s*:\s*("(?:[^"\\]|\\.)*")`)

// codexCommands finds the shell commands inside a Codex tool call.
func codexCommands(p rawLine) []string {
	text := p.str("input")
	if text == "" {
		text = p.str("arguments")
	}
	var out []string
	for _, m := range codexCmd.FindAllStringSubmatch(text, -1) {
		var command string
		if json.Unmarshal([]byte(m[1]), &command) == nil {
			out = append(out, command)
		}
	}
	return out
}
