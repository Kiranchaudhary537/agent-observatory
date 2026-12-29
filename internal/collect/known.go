package collect

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/adapters"
	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

// Projects the tools list themselves, with or without recent work.

var codexFolder = regexp.MustCompile(`(?m)^\[projects\."((?:[^"\\]|\\.)*)"\]`)

// knownFolders returns the folders each tool lists as a project.
func (c *Collector) knownFolders() map[string][]model.Known {
	out := map[string][]model.Known{}
	add := func(tool, dir, name string) {
		dir = filepath.Clean(dir)
		if st, err := os.Stat(dir); err != nil || !st.IsDir() || dir == c.home || strings.Contains(dir, "/Claude/scratch-workspaces/") ||
			temporary(dir) && !strings.HasPrefix(dir, c.home+"/") {
			return
		}
		root := cmp.Or(adapters.MainRepo(dir), dir)
		if name == filepath.Base(root) {
			name = ""
		}
		if k := (model.Known{Tool: tool, Name: name}); !slices.Contains(out[root], k) {
			out[root] = append(out[root], k)
		}
	}
	var claude struct {
		Projects map[string]struct{} `json:"projects"`
	}
	readJSON(filepath.Join(c.home, ".claude.json"), &claude)
	for dir := range claude.Projects {
		add("claude-code", dir, "")
	}
	var command struct {
		Projects []struct{ Name, Root string } `json:"projects"`
	}
	readJSON(filepath.Join(c.home, "Library/Application Support/Command Code/snapshot.json"), &command)
	for _, p := range command.Projects {
		add("command-code", p.Root, p.Name)
	}
	config, _ := os.ReadFile(filepath.Join(c.home, ".codex/config.toml"))
	for _, m := range codexFolder.FindAllSubmatch(config, -1) {
		if dir, err := strconv.Unquote(`"` + string(m[1]) + `"`); err == nil {
			add("codex", dir, "")
		}
	}
	for _, p := range codexProjects(filepath.Join(c.home, ".codex")) {
		add("codex", p.Path, p.Name)
	}
	return out
}

type codexProject struct{ Name, Path string }

// codexProjects asks the sqlite3 program that comes with macOS, so that no
// database library is needed. Without it, only the folders in the config show.
func codexProjects(dir string) (out []codexProject) {
	var db string
	best := -1
	paths, _ := filepath.Glob(filepath.Join(dir, "state_*.sqlite"))
	for _, p := range paths {
		var n int
		if _, err := fmt.Sscanf(filepath.Base(p), "state_%d.sqlite", &n); err == nil && n > best {
			best, db = n, p
		}
	}
	if db == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "sqlite3", "-readonly", "-json", db,
		"SELECT p.name AS name, r.path AS path FROM projects p JOIN project_roots r ON r.project_id = p.id ORDER BY p.position, r.position").Output()
	if err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

func readJSON(path string, into any) {
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, into)
	}
}

// appCache keeps what was read from the Claude app until its files change.
type appCache struct {
	mu    sync.Mutex
	print string
	list  []model.AppProject
}

// claudeApp returns the projects and threads opened in the Claude app. They
// mostly run in the cloud and leave no log, but the app remembers their names.
func (c *Collector) claudeApp() []model.AppProject {
	c.app.mu.Lock()
	defer c.app.mu.Unlock()
	dir := filepath.Join(c.home, "Library/Application Support/Claude/Local Storage/leveldb")
	files, _ := os.ReadDir(dir)
	print := ""
	for _, f := range files {
		if st, err := f.Info(); err == nil {
			print += fmt.Sprint(f.Name(), st.Size(), st.ModTime().UnixNano(), ";")
		}
	}
	if print != c.app.print || c.app.list == nil {
		c.app.print, c.app.list = print, openedProjects(levelDB(dir, "cmdk-navigation-history:"))
	}
	return c.app.list
}

var openedProject = regexp.MustCompile(`^epitaxy-(?:project:(chan_\w+)|thread:(chan_\w+)/(cmsg_\w+))$`)

func openedProjects(histories [][]byte) []model.AppProject {
	byID := map[string]*model.AppProject{}
	for _, h := range histories {
		var items []struct {
			Key, Title, Parent string
			At                 int64
		}
		if json.Unmarshal(h, &items) != nil {
			continue
		}
		slices.SortFunc(items, func(a, b struct {
			Key, Title, Parent string
			At                 int64
		}) int {
			return cmp.Compare(b.At, a.At)
		})
		for _, it := range items {
			m := openedProject.FindStringSubmatch(it.Key)
			if m == nil {
				continue
			}
			id, name, at := m[1]+m[2], it.Title, time.UnixMilli(it.At)
			if m[3] != "" {
				name = it.Parent
			}
			p := byID[id]
			if p == nil {
				p = &model.AppProject{ID: id, Threads: []model.AppThread{}}
				byID[id] = p
			}
			p.Name = cmp.Or(p.Name, name)
			if at.After(p.Opened) {
				p.Opened = at
			}
			if m[3] != "" && !slices.ContainsFunc(p.Threads, func(t model.AppThread) bool { return t.ID == m[3] }) {
				p.Threads = append(p.Threads, model.AppThread{ID: m[3], Title: it.Title, Opened: at})
			}
		}
	}
	out := []model.AppProject{}
	for _, p := range byID {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b model.AppProject) int { return b.Opened.Compare(a.Opened) })
	return out
}
