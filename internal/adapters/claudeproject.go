package adapters

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

// A project in the Claude app starts sessions by itself. It wraps its task in
// <relay> and your message in <wake>, and names itself in the system prompt.
var (
	projectID     = regexp.MustCompile(`<project id="(chan_\w+)"`)
	projectThread = regexp.MustCompile(`<thread ts="(cmsg_\w+)"`)
	projectName   = regexp.MustCompile("(?m)^Project: \"(.+)\" \\(id: `(chan_\\w+)`\\)$")
	threadLink    = regexp.MustCompile(`/code/project/chan_\w+\?thread=(cmsg_\w+)`)
	relayNote     = regexp.MustCompile(`(?s)<note>(.*?)</note>`)
	wakeMessage   = regexp.MustCompile(`(?s)<message trigger="true"[^>]*>(.*?)</message>`)
)

func isRelay(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), `<relay from="coordinator"`)
}

func isWake(text string) bool { return strings.HasPrefix(strings.TrimSpace(text), "<wake ") }

// unwrap returns the words inside a Claude project's wrapping, or text as it is.
func unwrap(text string) string {
	inner := relayNote
	switch {
	case isWake(text):
		inner = wakeMessage
	case !isRelay(text):
		return text
	}
	var said []string
	for _, m := range inner.FindAllStringSubmatch(text, -1) {
		said = append(said, html.UnescapeString(strings.TrimSpace(m[1])))
	}
	if len(said) == 0 {
		return text
	}
	return strings.Join(said, "\n\n")
}

func claudeProject(s *model.Session) *model.ClaudeProject {
	if s.ClaudeProject == nil {
		s.ClaudeProject = &model.ClaudeProject{}
	}
	return s.ClaudeProject
}

// noteProject reads the Claude project from a message it sent.
func noteProject(s *model.Session, text string) {
	if isRelay(text) && s.Title == "" {
		if task := unwrap(text); isGoalText(task) {
			s.Title, s.GoalDerived = clampGoal(Hide(task)), true
		}
	}
	if !isWake(text) {
		return
	}
	if m := projectID.FindStringSubmatch(text); m != nil {
		claudeProject(s).ID = m[1]
		if m := projectThread.FindStringSubmatch(text); m != nil && s.ClaudeProject.Thread == "" {
			s.ClaudeProject.Thread = m[1]
		}
	}
}

// noteProjectName reads the project's name and thread from the system prompt.
func noteProjectName(s *model.Session, prompt json.RawMessage) {
	var parts []string
	if json.Unmarshal(prompt, &parts) != nil {
		return
	}
	for _, part := range parts {
		if m := projectName.FindStringSubmatch(part); m != nil {
			p := claudeProject(s)
			p.Name, p.ID = m[1], m[2]
			if m := threadLink.FindStringSubmatch(part); m != nil {
				p.Thread = m[1]
			}
			return
		}
	}
}
