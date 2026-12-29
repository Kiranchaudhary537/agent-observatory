package collect

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/adapters"
	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

const packagesFor = 10 * time.Minute

// packageCache keeps the packages of each repository, because Git is asked for them.
type packageCache struct {
	mu   sync.Mutex
	at   time.Time
	list map[string][]string
}

// place is a folder inside a project: rel is its path from the project's folder.
type place struct{ root, rel string }

// work is what one agent did, copied so that no lock is held while looking at files.
type work struct {
	session, subagent string
	home              string // root of its session's project
	edited, visited   []string
}

// Projects returns every project, and who worked where.
func (c *Collector) Projects() model.ProjectList {
	return model.ProjectList{Folders: c.folders(), Claude: c.claudeApp()}
}

// folders returns every project agents worked in or a tool lists.
// shortcut: folders with the same name count as one project, because sessions
// and filters know a project by its name. Use the path if that ever confuses.
func (c *Collector) folders() []model.Project {
	var jobs []work
	homes := map[string]bool{}
	c.mu.Lock()
	rootOf := map[string]string{}
	for _, s := range c.sessions(time.Now()) {
		rootOf[s.Harness+":"+s.ID] = s.Root
		if s.Root != "" {
			homes[s.Root] = true
		}
	}
	c.each(func(fs *fileState, session string) {
		w := work{session: session, home: rootOf[session]}
		if fs.session.Parent != "" {
			w.subagent = fs.session.ID
		}
		for path := range fs.session.Edited {
			w.edited = append(w.edited, path)
		}
		for dir := range fs.session.Visited {
			w.visited = append(w.visited, dir)
		}
		jobs = append(jobs, w)
	})
	c.mu.Unlock()

	places := map[string]place{}
	locate := func(dir string) place {
		p, ok := places[dir]
		if !ok {
			p = placeOf(dir, c.home, homes)
			places[dir] = p
		}
		return p
	}
	type spot struct{ root, part, session, subagent string }
	files := map[spot]int{}
	roots := map[string]bool{}
	for r := range homes {
		roots[r] = true
	}
	for i := range jobs {
		for _, path := range jobs[i].edited {
			if r := locate(filepath.Dir(path)).root; r != "" {
				roots[r] = true
			}
		}
		for _, dir := range jobs[i].visited {
			if r := locate(dir).root; r != "" {
				roots[r] = true
			}
		}
	}
	known := c.knownFolders()
	for r := range known {
		roots[r] = true
	}
	packages := c.packages.of(roots)
	for _, w := range jobs {
		note := func(dir string, n int) {
			if p := locate(dir); p.root != "" {
				files[spot{p.root, partOf(p.rel, packages[p.root]), w.session, w.subagent}] += n
			}
		}
		for _, path := range w.edited {
			note(filepath.Dir(path), 1)
		}
		for _, dir := range w.visited {
			note(dir, 0)
		}
	}

	byName := map[string]*model.Project{}
	parts := map[[2]string]*model.Part{}
	part := func(p *model.Project, path string, pkg bool) *model.Part {
		k := [2]string{p.Name, path}
		if parts[k] == nil {
			parts[k] = &model.Part{Path: path, Package: pkg, Visits: []model.Visit{}}
		}
		return parts[k]
	}
	for root := range roots {
		name := filepath.Base(root)
		p := byName[name]
		if p == nil {
			p = &model.Project{Name: name, Parts: []model.Part{}, Visits: []model.Visit{}}
			byName[name] = p
		}
		_, err := os.Stat(root)
		p.Gone = p.Gone || err != nil
		p.Repo = p.Repo || adapters.RepoRoot(root) == root
		p.Paths = append(p.Paths, c.short(root))
		for _, k := range known[root] {
			if !slices.Contains(p.Known, k) {
				p.Known = append(p.Known, k)
			}
		}
		for _, path := range packages[root] {
			part(p, path, true)
		}
	}
	guests := map[[3]string]int{}
	homeName := map[string]string{}
	for s, root := range rootOf {
		if root != "" {
			homeName[s] = filepath.Base(root)
		}
	}
	for at, n := range files {
		p := byName[filepath.Base(at.root)]
		if homeName[at.session] != p.Name {
			guests[[3]string{p.Name, at.session, at.subagent}] += n
		}
		if at.part == "" && n == 0 {
			continue // every session is in the project's own folder
		}
		q := part(p, at.part, slices.Contains(packages[at.root], at.part))
		q.Visits = append(q.Visits, model.Visit{Session: at.session, Subagent: at.subagent, Files: n})
	}
	for g, n := range guests {
		byName[g[0]].Visits = append(byName[g[0]].Visits, model.Visit{Session: g[1], Subagent: g[2], Files: n})
	}
	most := func(a, b model.Visit) int {
		return cmp.Or(cmp.Compare(b.Files, a.Files), cmp.Compare(a.Session+a.Subagent, b.Session+b.Subagent))
	}
	for k, q := range parts {
		slices.SortFunc(q.Visits, most)
		byName[k[0]].Parts = append(byName[k[0]].Parts, *q)
	}
	out := []model.Project{}
	for _, p := range byName {
		slices.Sort(p.Paths)
		slices.SortFunc(p.Visits, most)
		slices.SortFunc(p.Known, func(a, b model.Known) int { return cmp.Compare(a.Tool+a.Name, b.Tool+b.Name) })
		slices.SortFunc(p.Parts, func(a, b model.Part) int { return cmp.Compare(a.Path, b.Path) })
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b model.Project) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// placeOf finds the project dir is in: a repository, or a plain folder where a session was started.
func placeOf(dir, home string, homes map[string]bool) place {
	dir = filepath.Clean(dir)
	for _, skip := range []string{"/node_modules/", "/.git/"} {
		if strings.Contains(dir+"/", skip) {
			return place{} // installed code, not the project's own
		}
	}
	root := adapters.MainRepo(dir)
	if root == "" {
		if homes[dir] {
			return place{root: dir}
		}
		return place{}
	}
	if !homes[root] && temporary(root) && !strings.HasPrefix(root, home+"/") {
		return place{}
	}
	rel, err := filepath.Rel(adapters.RepoRoot(dir), dir) // inside a worktree, from the worktree's folder
	if err != nil || rel == "." {
		rel = ""
	}
	return place{root, filepath.ToSlash(rel)}
}

func temporary(dir string) bool {
	for _, t := range []string{"/tmp/", "/private/tmp/", "/var/folders/", "/private/var/folders/"} {
		if strings.HasPrefix(dir, t) {
			return true
		}
	}
	return false
}

// partOf returns the innermost package that holds rel. A project without
// packages is divided by its first two folder levels instead.
func partOf(rel string, packages []string) string {
	if len(packages) == 0 {
		if s := strings.SplitN(rel, "/", 3); len(s) > 2 {
			return s[0] + "/" + s[1]
		}
		return rel
	}
	best := ""
	for _, p := range packages {
		if len(p) > len(best) && (rel == p || strings.HasPrefix(rel, p+"/")) {
			best = p
		}
	}
	return best
}

// of returns the folders in each repository that hold a package of their own.
func (pc *packageCache) of(roots map[string]bool) map[string][]string {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	if time.Since(pc.at) > packagesFor {
		pc.list, pc.at = map[string][]string{}, time.Now()
	}
	out := map[string][]string{}
	for root := range roots {
		list, ok := pc.list[root]
		if !ok {
			if adapters.RepoRoot(root) == root {
				list = packagesIn(git(root, "-c", "core.fsmonitor=false", "ls-files", "--", "*/package.json", "*/go.mod", "*/Cargo.toml", "*/pyproject.toml", "*/pom.xml", "*/build.gradle", "*/build.gradle.kts"))
			}
			pc.list[root] = list
		}
		out[root] = list
	}
	return out
}

func packagesIn(files string) []string {
	var out []string
	for _, f := range strings.Split(strings.TrimSpace(files), "\n") {
		dir, _ := filepath.Split(f)
		dir = strings.TrimSuffix(dir, "/")
		sample := false
		for _, part := range strings.Split(dir, "/") {
			switch part {
			case "node_modules", "vendor", "testdata", "fixtures", "__fixtures__":
				sample = true
			}
		}
		if dir != "" && !sample && !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	return out
}

// short writes a path the way a shell does, with ~ for the home folder.
func (c *Collector) short(path string) string {
	if path == c.home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, c.home+"/"); ok {
		return "~/" + rest
	}
	return path
}
