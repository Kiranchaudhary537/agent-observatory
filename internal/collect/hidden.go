package collect

import (
	"os"
	"os/exec"
	"os/user"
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
	hiddenFor    = 10 * time.Second // asking the system is slow, so answers are shared
	leftoverFrom = 10 * time.Minute // a younger program may just be starting
	startSlack   = 5 * time.Second
)

type hiddenCache struct {
	mu  sync.Mutex
	at  time.Time
	val model.Hidden
}

// Hidden returns work that no window shows. It only looks.
func (c *Collector) Hidden() model.Hidden {
	c.hidden.mu.Lock()
	defer c.hidden.mu.Unlock()
	if time.Since(c.hidden.at) < hiddenFor {
		return c.hidden.val
	}
	out := model.Hidden{Background: []model.Background{}, Queued: []model.Queue{}, Programs: []model.Leftover{}, Worktrees: []model.Worktree{}}
	type task struct {
		model.Background
		pid int
	}
	var tasks []task
	repos := map[string]bool{}
	c.mu.Lock()
	c.each(func(fs *fileState, session string) {
		p, open := c.running[strings.TrimPrefix(session, "claude-code:")]
		for _, b := range fs.session.Background {
			if !b.Ended {
				b.Session = session
				tasks = append(tasks, task{b, p.PID})
			}
		}
		if open && fs.session.Queued > 0 && fs.session.Parent == "" {
			out.Queued = append(out.Queued, model.Queue{Session: session, Count: fs.session.Queued})
		}
		if root := adapters.RepoRoot(fs.session.CWD); root != "" {
			repos[root] = true
		}
	})
	c.mu.Unlock()

	now := time.Now()
	tree := parsePS(run("/bin/ps", "-axo", "pid=,ppid=,rss=,%cpu=,etime=,comm="))
	for _, t := range tasks {
		if t.pid > 0 && tree.startedBetween(t.pid, now.Sub(t.Left)-startSlack, now.Sub(t.At)+startSlack) {
			out.Background = append(out.Background, t.Background)
		} else {
			out.NoEnd++
		}
	}
	slices.SortFunc(out.Background, func(a, b model.Background) int { return b.At.Compare(a.At) })
	out.Worktrees = worktrees(repos)
	out.Programs = leftovers(tree, repos, out.Worktrees)
	c.hidden.at, c.hidden.val = time.Now(), out
	return out
}

func run(name string, args ...string) string {
	out, _ := exec.Command(name, args...).Output() // lsof fails when any one program is gone, but still prints the rest
	return string(out)
}

// startedBetween reports whether a program under pid has run for between low and high.
func (t psTree) startedBetween(pid int, low, high time.Duration) bool {
	seen := map[int]bool{}
	for todo := slices.Clone(t.children[pid]); len(todo) > 0; todo = todo[1:] {
		if seen[todo[0]] {
			continue
		}
		seen[todo[0]] = true
		if age := elapsed(t.rows[todo[0]].For); age >= low && age <= high {
			return true
		}
		todo = append(todo, t.children[todo[0]]...)
	}
	return false
}

// elapsed reads ps's [[days-]hours:]minutes:seconds.
func elapsed(s string) time.Duration {
	days, rest, ok := strings.Cut(s, "-")
	if !ok {
		days, rest = "0", s
	}
	d, _ := strconv.Atoi(days)
	total := 0
	for _, part := range strings.Split(rest, ":") {
		n, _ := strconv.Atoi(part)
		total = total*60 + n
	}
	return time.Duration(d)*24*time.Hour + time.Duration(total)*time.Second
}

// leftovers finds programs that work inside a known project and either lost
// the app that started them or listen on a port.
func leftovers(tree psTree, repos map[string]bool, trees []model.Worktree) []model.Leftover {
	out := []model.Leftover{}
	me, err := user.Current()
	if err != nil {
		return out
	}
	roots := map[string]bool{}
	for r := range repos {
		roots[r] = true
	}
	for _, w := range trees {
		roots[w.Path] = true
	}
	ports := map[int][]int{}
	for pid, names := range lsof("-u", me.Uid, "-iTCP", "-sTCP:LISTEN") {
		for _, name := range names {
			if n, err := strconv.Atoi(name[strings.LastIndexByte(name, ':')+1:]); err == nil && !slices.Contains(ports[pid], n) {
				ports[pid] = append(ports[pid], n)
			}
		}
	}
	var pids []string
	for pid, row := range tree.rows {
		if pid == os.Getpid() {
			continue
		}
		if row.parent == 1 && !strings.Contains(row.path, ".app/") && elapsed(row.For) > leftoverFrom || len(ports[pid]) > 0 {
			pids = append(pids, strconv.Itoa(pid))
		}
	}
	if len(pids) == 0 {
		return out
	}
	folders := lsof("-u", me.Uid, "-d", "cwd", "-p", strings.Join(pids, ","))
	orphan := func(pid int) (int, bool) { // the topmost program of its group, if nothing owns that
		for tree.rows[pid].parent > 1 {
			pid = tree.rows[pid].parent
		}
		return pid, tree.rows[pid].parent == 1 && !strings.Contains(tree.rows[pid].path, ".app/")
	}
	found := map[int]*model.Leftover{}
	for pid, folder := range folders {
		if len(folder) == 0 || !within(roots, folder[0]) {
			continue
		}
		top, alone := orphan(pid)
		if !alone {
			top = pid
			if name := tree.rows[pid].Name; strings.Contains(tree.rows[pid].path, ".app/") || name == "claude" || name == "codex" || name == "command-code" {
				continue // an app, or an agent that is listed as a session
			}
		}
		l := found[top]
		if l == nil {
			l = &model.Leftover{PID: top, Folder: folder[0], Project: filepath.Base(adapters.ProjectRoot(folder[0])), Orphan: alone, Ports: []int{}}
			l.Program = tree.total(top)
			l.Command = adapters.Shown(model.Call{Command: strings.TrimSpace(run("/bin/ps", "-o", "command=", "-p", strconv.Itoa(top)))}).Command
			found[top] = l
		}
		for _, p := range ports[pid] {
			if !slices.Contains(l.Ports, p) {
				l.Ports = append(l.Ports, p)
			}
		}
	}
	for _, l := range found {
		slices.Sort(l.Ports)
		out = append(out, *l)
	}
	slices.SortFunc(out, func(a, b model.Leftover) int { return int(elapsed(b.For).Seconds() - elapsed(a.For).Seconds()) })
	return out
}

func within(roots map[string]bool, dir string) bool {
	for d := dir; d != filepath.Dir(d); d = filepath.Dir(d) {
		if roots[d] {
			return true
		}
	}
	return false
}

// total adds up a program and everything it started.
func (t psTree) total(pid int) model.Program {
	sum := t.rows[pid].Program
	seen := map[int]bool{pid: true}
	for todo := slices.Clone(t.children[pid]); len(todo) > 0; todo = todo[1:] {
		if seen[todo[0]] {
			continue
		}
		seen[todo[0]] = true
		sum.CPU += t.rows[todo[0]].CPU
		sum.Memory += t.rows[todo[0]].Memory
		todo = append(todo, t.children[todo[0]]...)
	}
	return sum
}

// lsof returns the names lsof prints for each program.
func lsof(args ...string) map[int][]string {
	out := map[int][]string{}
	pid := 0
	for _, line := range strings.Split(run("lsof", append([]string{"-nP", "-a", "-Fpn"}, args...)...), "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
		case 'n':
			out[pid] = append(out[pid], line[1:])
		}
	}
	return out
}

// worktrees lists the extra Git folders of each repository.
func worktrees(repos map[string]bool) []model.Worktree {
	out := []model.Worktree{}
	done := map[string]bool{}
	for root := range repos {
		if done[root] {
			continue
		}
		main := ""
		for _, part := range strings.Split(run("git", "-C", root, "worktree", "list", "--porcelain"), "\n\n") {
			var w model.Worktree
			for _, line := range strings.Split(part, "\n") {
				key, value, _ := strings.Cut(line, " ")
				switch key {
				case "worktree":
					w.Path = value
				case "branch":
					w.Branch = strings.TrimPrefix(value, "refs/heads/")
				case "prunable":
					w.Gone = true
				}
			}
			if w.Path == "" {
				continue
			}
			done[w.Path] = true
			if main == "" { // Git lists the main folder first
				main = w.Path
				continue
			}
			w.Repo = filepath.Base(main)
			out = append(out, w)
		}
	}
	slices.SortFunc(out, func(a, b model.Worktree) int { return strings.Compare(a.Repo+"\n"+a.Path, b.Repo+"\n"+b.Path) })
	return slices.Compact(out)
}
