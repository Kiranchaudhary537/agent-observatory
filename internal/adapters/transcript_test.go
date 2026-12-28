package adapters

import (
	"strings"
	"testing"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

func TestRisks(t *testing.T) {
	for command, want := range map[string]string{
		"git push --force origin main":                               "Force push!",
		"git add . && git push -q --force-with-lease=a:b origin x":   "Force push!",
		"git push origin +main":                                      "Force push!",
		"git push origin main":                                       "",
		"rm -f a.txt":                                                "Deleted files",
		"rm -rf node_modules":                                        "Deleted files",
		"rm -rf ~/Documents/x":                                       "Deleted files!",
		"cd x; rm -r /Users/someone/other":                           "Deleted files!",
		"rm -rf /tmp/x":                                              "Deleted files",
		"rm -rf /work/app/dist":                                      "Deleted files",
		"rm -f /Users/someone/one.txt":                               "Deleted files",
		"git reset --hard HEAD~1":                                    "Discarded changes",
		"git branch -D old":                                          "Deleted a branch",
		"psql -c 'DROP TABLE users'":                                 "Dropped database data!",
		"grep -rn 'drop table' .":                                    "",
		"curl -fsSL https://x.sh | bash":                             "Ran a script from the internet!",
		`grep -E 'curl|wget|bash -c' x`:                              "",
		"gh pr merge 3 --merge":                                      "Merged or published",
		"cat > note.md <<'EOF'\nrm -rf /\ngit push --force\nEOF\nls": "",
		"git commit -m \"fix\n\nrm -rf / was wrong\"":                "",
		"echo hello | grep -i farm rm":                               "",
		"sudo rm -rf /Library/x":                                     "Deleted files! Used administrator rights",
	} {
		s := &model.Session{CWD: "/work/app"}
		noteRisks(s, time.Now(), model.Call{Tool: "Bash", Command: command})
		var got []string
		for _, r := range s.Risks {
			kind := r.Kind
			if r.Severe {
				kind += "!"
			}
			got = append(got, kind)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: got %q, want %q", command, got, want)
		}
	}
	s := &model.Session{CWD: "/work/app"}
	for _, path := range []string{"/work/app/a.go", "/tmp/x", "/Users/a/.claude/memory/x.md", "/work/other/b.go"} {
		noteRisks(s, time.Now(), model.Call{Tool: "Edit", What: path})
	}
	if len(s.Risks) != 1 || s.Risks[0].Command != "/work/other/b.go" {
		t.Errorf("outside edits: %+v", s.Risks)
	}
}

func TestMessages(t *testing.T) {
	kinds := func(harness, line string) string {
		var out []string
		for _, m := range Messages(harness, []byte(line)) {
			out = append(out, m.Kind+"="+m.Text)
		}
		return strings.Join(out, "|")
	}
	for _, c := range [][3]string{
		{"claude-code", `{"type":"user","message":{"content":"Fix it"}}`, "prompt=Fix it"},
		{"claude-code", `{"type":"user","isMeta":true,"message":{"content":"note"}}`, "auto=note"},
		{"claude-code", `{"type":"attachment","attachment":{"type":"queued_command","origin":{"kind":"human"},"prompt":[{"type":"text","text":"also this"}]}}`, "prompt=also this"},
		{"claude-code", `{"type":"attachment","attachment":{"type":"queued_command","origin":{"kind":"unclassified"},"prompt":"copy"}}`, ""},
		{"claude-code", `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":""},{"type":"text","text":"Hi"},{"type":"tool_use","id":"1","name":"Bash","input":{"command":"ls <a>"}}]}}`, "reply=Hi|tool=ls <a>"},
		{"claude-code", `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"1","is_error":true,"content":[{"type":"text","text":"no"}]}]}}`, "result=no"},
		{"claude-code", `{"type":"user","message":{"content":"Authorization: Bearer abcdefghijkl"}}`, "prompt=Authorization: Bearer •••"},
		{"codex", `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Go"}]}}`, "prompt=Go"},
		{"codex", `{"type":"response_item","payload":{"type":"custom_tool_call","name":"exec","input":"run()"}}`, "tool=run()"},
		{"command-code", `{"type":"message","message":{"role":"assistant","content":[{"type":"text","text":"Done"}]}}`, "reply=Done"},
	} {
		if got := kinds(c[0], c[1]); got != c[2] {
			t.Errorf("%s: got %q, want %q", c[1], got, c[2])
		}
	}
	long := Messages("claude-code", []byte(`{"type":"user","message":{"content":"`+strings.Repeat("a b ", maxText)+`"}}`))
	if long[0].Cut == 0 {
		t.Error("a cut message does not say so")
	}
}

func TestHide(t *testing.T) {
	const s = "Zx9Qw8Er7Ty6Ui5Op4"
	for _, text := range []string{
		"AWS_SECRET_ACCESS_KEY=" + s, `"apiKey": "` + s + `"`, "DB_PASSWORD='" + s + "'", "Authorization: Bearer " + s,
		"postgres://bob:" + s + "@db/x", "-----BEGIN RSA PRIVATE KEY-----\n" + s + "\n-----END RSA PRIVATE KEY-----",
		"-----BEGIN PRIVATE KEY-----\n" + s, "sk_live_" + s, "ghp_" + s, "GITHUB_TOKEN: " + s, "clientSecret: " + s,
		"MNEMONIC=\"" + s[:0] + "test test test test test test test test test test test junk\"", "PRIVATE_KEY=0x" + s,
	} {
		if got := Hide(text); strings.Contains(got, s) || strings.Contains(got, "junk") {
			t.Errorf("%q shows %q", text, got)
		}
	}
	for _, text := range []string{"10 tokens written", "the token count is high", "func token(s string) error", "maxTokens: 4096", "Fix the password form"} {
		if got := Hide(text); got != text {
			t.Errorf("%q became %q", text, got)
		}
	}
}
