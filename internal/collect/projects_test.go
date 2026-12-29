package collect

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

func TestProjectsShowWhoWorkedWhere(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	code := filepath.Join(home, "code")
	shop, api := filepath.Join(code, "shop"), filepath.Join(code, "api")
	for _, f := range []string{"shop/package.json", "shop/apps/web/package.json", "shop/apps/web/node_modules/x/package.json", "shop/packages/ui/package.json", "api/main.go"} {
		write(t, filepath.Join(code, f), "{}")
	}
	for _, dir := range []string{shop, api} {
		run(dir, "init", "-q")
		run(dir, "add", "-A", "-f")
		run(dir, "commit", "-qm", "start")
	}
	tree := filepath.Join(code, "shop-fix")
	run(shop, "worktree", "add", "-q", tree)

	in := func(line, dir string) string { return strings.Replace(line, "/w/shop", dir, 1) }
	edit := func(path string) string {
		return claudeReply(0, "m"+path, `{"type":"tool_use","id":"`+path+`","name":"Edit","input":{"file_path":"`+path+`"}}`)
	}
	done := func(path, dir string) string {
		return in(`{"type":"user","cwd":"/w/shop","timestamp":"2026-12-28T10:00:00Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"`+path+`","content":"ok"}]}}`+"\n", dir)
	}
	log := func(folder, id string) string {
		return filepath.Join(home, ".claude/projects", logFolder(folder), id+".jsonl")
	}
	web, ui, main := tree+"/apps/web/src/a.ts", shop+"/packages/ui/b.ts", api+"/main.go"
	// Works in a worktree of shop, and also edits api.
	write(t, log(tree, "s1"), in(claudeUser(0, "fix"), tree), edit(web), done(web, tree), edit(main), done(main, tree))
	// Starts in the folder above, then goes into a repository.
	write(t, log(code, "s2"), in(claudeUser(0, "look"), code), in(claudeUser(0, "go"), shop+"/packages/ui"), edit(ui), done(ui, shop))
	// Only starts in the folder above.
	write(t, log(code, "s3"), in(claudeUser(0, "plan"), code))

	c := New(home, "goat")
	c.discover()
	for _, s := range c.Snapshot().Sessions {
		if want := map[string]string{"s1": "shop", "s2": "shop", "s3": "code"}[s.ID]; s.Project != want {
			t.Errorf("%s is in %q, want %q", s.ID, s.Project, want)
		}
	}
	got := map[string]model.Project{}
	for _, p := range c.Projects().Folders {
		got[p.Name] = p
	}
	if len(got) != 3 || got["shop"].Paths[0] != "~/code/shop" || !got["shop"].Repo || got["code"].Repo {
		t.Fatalf("got %+v", got)
	}
	if v := got["api"].Visits; len(v) != 1 || v[0].Session != "claude-code:s1" || v[0].Files != 1 {
		t.Errorf("api was visited by %+v", v)
	}
	if v := got["shop"].Visits; len(v) != 0 {
		t.Errorf("shop's own sessions count as visitors: %+v", v)
	}
	parts := map[string]string{}
	for _, p := range got["shop"].Parts {
		for _, v := range p.Visits {
			parts[p.Path] += v.Session
		}
		if !p.Package {
			t.Errorf("%q is not marked as a package", p.Path)
		}
	}
	if len(got["shop"].Parts) != 2 || parts["apps/web"] != "claude-code:s1" || parts["packages/ui"] != "claude-code:s2" {
		t.Errorf("shop's parts: %+v", got["shop"].Parts)
	}

	// A chat resumes only from the folder it was started in.
	s, _ := c.Session("claude-code", "s2")
	if !strings.HasPrefix(s.Open.Command, "cd '"+code+"' &&") {
		t.Errorf("resume with %q", s.Open.Command)
	}
}
