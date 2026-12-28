package collect

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/adapters"
	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

const (
	commitLate = 10 * time.Minute // a commit in the background lands after its command answered
	gitFresh   = 5 * time.Minute
)

type gitRun struct {
	model.GitRun
	session  string // harness:id
	subagent string
}

// gitLog keeps what Git said, because asking takes about a second.
type gitLog struct {
	mu      sync.Mutex
	runs    int
	read    time.Time
	commits []model.Commit
}

// Results returns what every listed session left behind, by harness:id.
func (c *Collector) Results() map[string]*model.Result {
	out := map[string]*model.Result{}
	edited := map[string]map[string]bool{}
	dirs := map[string]bool{}
	var runs []gitRun

	c.mu.Lock()
	parents := c.parents()
	listed := map[string]string{}
	for _, s := range c.sessions(time.Now()) {
		listed[s.ID] = s.Harness + ":" + s.ID
	}
	for _, fs := range c.files {
		id, child := parents[fs]
		if !child {
			id = fs.session.ID
		}
		key, ok := listed[id]
		if !ok {
			continue
		}
		if out[key] == nil {
			out[key], edited[key] = &model.Result{Commits: []model.Commit{}, PRs: []string{}, Edited: []string{}}, map[string]bool{}
		}
		dirs[fs.session.CWD] = true
		for _, r := range fs.session.GitRuns {
			run := gitRun{GitRun: r, session: key}
			if fs.session.Parent != "" {
				run.subagent = fs.session.ID
			}
			runs = append(runs, run)
		}
		for _, pr := range fs.session.PRs {
			if !slices.Contains(out[key].PRs, pr) {
				out[key].PRs = append(out[key].PRs, pr)
			}
		}
		for path := range fs.session.Edited {
			edited[key][path] = true
		}
	}
	c.mu.Unlock()

	roots := map[string]string{} // by folder
	rootOf := func(dir string) string {
		root, ok := roots[dir]
		if !ok {
			root = adapters.RepoRoot(dir)
			roots[dir] = root
		}
		return root
	}
	repos := map[string]bool{}
	for dir := range dirs {
		if root := rootOf(dir); root != "" {
			repos[root] = true
		}
	}
	inRepo := map[string][]string{} // session: paths inside their repository
	for key, paths := range edited {
		for path := range paths {
			if root := rootOf(filepath.Dir(path)); root != "" {
				repos[root] = true
				rel, _ := filepath.Rel(root, path)
				inRepo[key] = append(inRepo[key], rel)
			}
		}
	}

	attribute(out, runs, c.git.since(repos, len(runs)))
	for key, r := range out {
		files := map[string]bool{}
		for _, commit := range r.Commits {
			for _, f := range commit.Files {
				files[f.Path] = true
				r.Added += f.Added
				r.Removed += f.Removed
			}
		}
		r.Files = len(files)
		for _, path := range inRepo[key] {
			if !files[path] && !slices.Contains(r.Edited, path) {
				r.Edited = append(r.Edited, path)
			}
		}
		slices.Sort(r.Edited)
		slices.SortFunc(r.Commits, func(a, b model.Commit) int { return b.At.Compare(a.At) })
		if len(r.Commits)+len(r.PRs)+len(r.Edited) == 0 {
			delete(out, key)
		}
	}
	return out
}

// attribute gives each commit to the session whose command names its title and
// ran at its time. A commit that was amended or rebased keeps only its last form.
func attribute(out map[string]*model.Result, runs []gitRun, commits []model.Commit) {
	for i := range runs {
		runs[i].Text = strings.ReplaceAll(runs[i].Text, `\`, "") // how a shell escapes quotes in a title
	}
	for _, commit := range commits {
		best := -1
		for i, r := range runs {
			if commit.At.Before(r.From.Truncate(time.Second)) || commit.At.After(r.To.Add(commitLate)) ||
				!strings.Contains(r.Text, strings.ReplaceAll(commit.Title, `\`, "")) {
				continue
			}
			if best < 0 || r.From.After(runs[best].From) {
				best = i
			}
		}
		if best < 0 || commit.Title == "" {
			continue
		}
		commit.By = runs[best].subagent
		r := out[runs[best].session]
		same := slices.IndexFunc(r.Commits, func(c model.Commit) bool { return c.Title == commit.Title && c.Repo == commit.Repo })
		switch {
		case same < 0:
			r.Commits = append(r.Commits, commit)
		case commit.At.After(r.Commits[same].At):
			r.Commits[same] = commit
		}
	}
}

func (g *gitLog) since(repos map[string]bool, runs int) []model.Commit {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.runs == runs && time.Since(g.read) < gitFresh {
		return g.commits
	}
	stores := map[string]bool{} // worktrees of one repository share a store
	for root := range repos {
		if dir := git(root, "rev-parse", "--path-format=absolute", "--git-common-dir"); dir != "" {
			stores[strings.TrimSpace(dir)] = true
		}
	}
	g.commits = nil
	for store := range stores {
		name := filepath.Base(filepath.Dir(store))
		log := git(filepath.Dir(store), "--git-dir", store, "log", "--all", "--reflog", "--no-merges", "--no-ext-diff", "--no-textconv",
			"--since="+time.Now().Add(-maxAge).Format(time.RFC3339), "--numstat", "--no-renames", "--format=%x01%h%x00%ct%x00%s")
		g.commits = append(g.commits, parseLog(name, log)...)
	}
	g.runs, g.read = runs, time.Now()
	return g.commits
}

func parseLog(repo, log string) []model.Commit {
	var out []model.Commit
	for _, entry := range strings.Split(log, "\x01") {
		lines := strings.Split(strings.TrimSpace(entry), "\n")
		head := strings.SplitN(lines[0], "\x00", 3)
		if len(head) != 3 {
			continue
		}
		at, _ := strconv.ParseInt(head[1], 10, 64)
		c := model.Commit{Hash: head[0], Title: head[2], Repo: repo, At: time.Unix(at, 0), Files: []model.FileChange{}}
		for _, line := range lines[1:] {
			if f := strings.SplitN(line, "\t", 3); len(f) == 3 {
				added, _ := strconv.Atoi(f[0]) // "-" for a binary file
				removed, _ := strconv.Atoi(f[1])
				c.Files = append(c.Files, model.FileChange{Path: f[2], Added: added, Removed: removed})
			}
		}
		out = append(out, c)
	}
	return out
}

// git only reads: it takes no locks and fetches nothing.
func git(dir string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotePath=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
	out, _ := cmd.Output()
	return string(out)
}
