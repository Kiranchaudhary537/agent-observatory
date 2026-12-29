package adapters

import (
	"testing"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

func TestSessionsFromAClaudeProject(t *testing.T) {
	const relay = `{"type":"user","isMeta":true,"message":{"content":"<relay from=\"coordinator\" session=\"session_1\" reason=\"spawn\">\n  The note below was written by a session.\n  <note>\n      Measure the checkout &amp; report.\n  </note>\n</relay>"}}`
	const wake = `{"type":"user","origin":{"kind":"human"},"message":{"content":"<wake reason=\"mention\">\n  <project id=\"chan_01abc\" type=\"project\">\n    <message trigger=\"true\" from=\"human\">Is it &lt; 10 ms?</message>\n  </project>\n</wake>"}}`
	const prompt = "{\"type\":\"attachment\",\"attachment\":{\"type\":\"prompt_snapshot\",\"systemPrompt\":[\"Intro\",\"Project: \\\"Faster shop\\\" (id: `chan_01abc`)\\nmore [thread](https://claude.ai/code/project/chan_01abc?thread=cmsg_01xyz)\"]}}"
	s := &model.Session{Harness: "claude-code", ID: "s"}
	for _, line := range []string{relay, wake, prompt} {
		Claude{}.Parse(s, []byte(line))
	}
	if want := (model.ClaudeProject{ID: "chan_01abc", Name: "Faster shop", Thread: "cmsg_01xyz"}); s.ClaudeProject == nil || *s.ClaudeProject != want {
		t.Errorf("project %+v, want %+v", s.ClaudeProject, want)
	}
	if s.Title != "Measure the checkout & report." || s.Prompt != "Is it < 10 ms?" || s.Turns != 1 {
		t.Errorf("title %q, prompt %q, turns %d", s.Title, s.Prompt, s.Turns)
	}
	if got := said(relay); got != "auto=Measure the checkout & report." {
		t.Errorf("task shows as %q", got)
	}
	if got := said(wake); got != "prompt=Is it < 10 ms?" {
		t.Errorf("message shows as %q", got)
	}

	// The same words in an ordinary message mean nothing.
	plain := &model.Session{Harness: "claude-code", ID: "p"}
	Claude{}.Parse(plain, []byte(`{"type":"user","message":{"content":"Why does <project id=\"chan_01abc\"> appear?"}}`))
	if plain.ClaudeProject != nil {
		t.Errorf("an ordinary chat was given project %+v", plain.ClaudeProject)
	}
}

func said(line string) string {
	m := Messages("claude-code", []byte(line))
	if len(m) != 1 {
		return ""
	}
	return m[0].Kind + "=" + m[0].Text
}
