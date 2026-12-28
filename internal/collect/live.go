package collect

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/adapters"
	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

const maxProcs = 6

// Live returns what each open session is running and using, by harness:id.
func (c *Collector) Live() map[string]*model.Live {
	now := time.Now()
	out := map[string]*model.Live{}
	pids := map[string]int{}
	c.mu.Lock()
	parents := c.parents()
	active := map[string]string{}
	for _, s := range c.sessions(now) {
		key := s.Harness + ":" + s.ID
		p, open := c.running[s.ID]
		if open {
			pids[key] = p.PID
		}
		if isActive(&s) || s.State == model.StateWaiting {
			active[s.ID] = key
		} else if !open {
			continue
		}
		out[key] = &model.Live{Calls: []model.Call{}, Procs: []model.Program{}}
	}
	for _, fs := range c.files {
		id, child := parents[fs]
		if !child {
			id = fs.session.ID
		}
		key, ok := active[id]
		if !ok || child && (fs.task.Finished || now.Sub(fs.grewAt) > subagentFor) {
			continue
		}
		for _, call := range fs.session.Pending {
			call = adapters.Shown(call)
			if fs.session.Parent != "" {
				call.Agent = fs.session.ID
			}
			out[key].Calls = append(out[key].Calls, call)
		}
	}
	c.mu.Unlock()

	if len(pids) == 0 {
		return out
	}
	procs, err := exec.Command("/bin/ps", "-axo", "pid=,ppid=,rss=,%cpu=,etime=,comm=").Output()
	if err != nil {
		return out
	}
	tree := parsePS(string(procs))
	for key, pid := range pids {
		tree.add(out[key], pid)
	}
	return out
}

type psRow struct {
	pid, parent int
	path        string
	model.Program
}

type psTree struct {
	rows     map[int]psRow
	children map[int][]int
}

func parsePS(text string) psTree {
	t := psTree{map[int]psRow{}, map[int][]int{}}
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		parent, _ := strconv.Atoi(f[1])
		kb, _ := strconv.ParseInt(f[2], 10, 64)
		cpu, _ := strconv.ParseFloat(f[3], 64)
		t.rows[pid] = psRow{pid, parent, strings.Join(f[5:], " "), model.Program{Name: filepath.Base(strings.Join(f[5:], " ")), CPU: cpu, Memory: kb << 10, For: f[4]}}
		t.children[parent] = append(t.children[parent], pid)
	}
	return t
}

// add fills live with the process and everything it started.
func (t psTree) add(live *model.Live, pid int) {
	if _, ok := t.rows[pid]; !ok {
		return
	}
	live.Open = true
	seen := map[int]bool{}
	for todo := []int{pid}; len(todo) > 0; todo = todo[1:] {
		if seen[todo[0]] {
			continue
		}
		seen[todo[0]] = true
		row := t.rows[todo[0]]
		live.CPU += row.CPU
		live.Memory += row.Memory
		if todo[0] != pid {
			live.Procs = append(live.Procs, row.Program)
		}
		todo = append(todo, t.children[todo[0]]...)
	}
	slices.SortFunc(live.Procs, func(a, b model.Program) int {
		if a.CPU != b.CPU {
			return int((b.CPU - a.CPU) * 10)
		}
		return int(b.Memory - a.Memory)
	})
	live.Procs = live.Procs[:min(len(live.Procs), maxProcs)]
}
