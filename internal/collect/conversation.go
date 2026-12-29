package collect

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/adapters"
	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

const (
	pageSize   = 120
	maxMatches = 100
	searchers  = 3
)

var ErrNoLog = errors.New("no log for this session")

// addPrompt starts a new entry when you sent a message, and credits the work since to the latest one.
func (fs *fileState) addPrompt(before model.Usage, steps int, offset int64) {
	s := &fs.session
	if s.Turns > before.Turns {
		at := s.LastEvent
		if n := len(s.Events); n > 0 {
			at = s.Events[n-1].Time
		}
		fs.prompts = append(fs.prompts, model.Prompt{At: at, Offset: offset})
	}
	n := len(fs.prompts) - 1
	if n < 0 {
		return
	}
	p := &fs.prompts[n]
	if p.Text == "" {
		p.Text = s.Prompt
	}
	added := usageOf(s)
	added.Add(before, -1)
	p.Usage.Add(added, 1)
	p.Steps += s.Steps - steps
}

// Prompts returns your messages with what each one used, subagents included.
func (c *Collector) Prompts() []model.Prompt {
	c.mu.Lock()
	defer c.mu.Unlock()
	parents := c.parents()
	listed := map[string]string{}
	for _, s := range c.sessions(time.Now()) {
		listed[s.ID] = s.Harness + ":" + s.ID
	}
	chats := map[string][]model.Prompt{}
	cost := map[string]model.Usage{} // each Claude session's whole use
	for _, fs := range c.files {
		if _, child := parents[fs]; !child && listed[fs.session.ID] != "" {
			chats[fs.session.ID] = append([]model.Prompt(nil), fs.prompts...)
		}
	}
	for _, fs := range c.files {
		s := &fs.session
		id, child := parents[fs]
		if !child {
			id = s.ID
		}
		if s.Harness == "claude-code" {
			total := cost[id]
			total.Add(usageOf(s), 1)
			cost[id] = total
		}
		list := chats[id]
		if !child || len(list) == 0 {
			continue
		}
		// A subagent belongs to the message before it started.
		i := max(0, sort.Search(len(list), func(i int) bool { return list[i].At.After(s.Started) })-1)
		used := usageOf(s)
		used.Turns = 0
		list[i].Usage.Add(used, 1)
		if s.Parent != "" {
			list[i].Agents++
		}
	}
	out := []model.Prompt{}
	for id, list := range chats {
		for _, p := range list {
			if all := cost[id]; strings.HasPrefix(listed[id], "claude-code:") && all.Weight > 0 {
				p.CostUSD = all.CostUSD * p.Weight / all.Weight
			}
			p.Session = listed[id]
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// Risks returns the risky actions of the listed sessions and their subagents, latest first.
func (c *Collector) Risks() []model.Risk {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []model.Risk{}
	c.each(func(fs *fileState, session string) {
		for _, r := range fs.session.Risks {
			r.Session = session
			if fs.session.Parent != "" {
				r.Subagent = fs.session.ID
			}
			out = append(out, r)
		}
	})
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// each calls do for every log of a listed session, its subagents' included. Callers hold mu.
func (c *Collector) each(do func(fs *fileState, session string)) {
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
		if session := listed[id]; session != "" {
			do(fs, session)
		}
	}
}

func (c *Collector) logOf(harness, id string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for path, fs := range c.files {
		if fs.session.Harness == harness && fs.session.ID == id && len(fs.session.Events) > 0 {
			return path
		}
	}
	return ""
}

// Conversation reads part of a session's log: the messages from an offset on,
// or, when before is not negative, those that end there. Nothing is kept.
func (c *Collector) Conversation(harness, id string, from, before int64) (model.Page, error) {
	path := c.logOf(harness, id)
	if path == "" {
		return model.Page{}, ErrNoLog
	}
	f, err := os.Open(path)
	if err != nil {
		return model.Page{}, ErrNoLog
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return model.Page{}, err
	}
	if before >= 0 {
		return pageBefore(f, harness, min(before, info.Size()), info.Size())
	}
	return pageFrom(f, harness, max(0, min(from, info.Size())))
}

func pageFrom(f io.ReaderAt, harness string, from int64) (model.Page, error) {
	page := model.Page{Messages: []model.Message{}, From: from, To: from}
	err := eachLine(f, from, func(line []byte, offset int64) bool {
		if len(page.Messages) >= pageSize {
			return false
		}
		page.Messages = append(page.Messages, adapters.Messages(harness, line)...)
		page.To = offset + int64(len(line))
		return true
	})
	page.End = len(page.Messages) < pageSize
	return page, err
}

// pageBefore reads backwards in growing steps until it has a page.
func pageBefore(f io.ReaderAt, harness string, to, size int64) (model.Page, error) {
	for step := int64(1 << 20); ; step *= 4 {
		start := max(0, to-step)
		buf := make([]byte, to-start)
		if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
			return model.Page{}, err
		}
		end := bytes.LastIndexByte(buf, '\n') + 1 // a line still being written waits
		page := model.Page{To: start + int64(end), From: start + int64(end)}
		var parts [][]model.Message
		n := 0
		for end > 0 && n < pageSize {
			begin := bytes.LastIndexByte(buf[:end-1], '\n') + 1
			if begin == 0 && start > 0 {
				break // this line began before the buffer
			}
			got := adapters.Messages(harness, buf[begin:end])
			parts, n = append(parts, got), n+len(got)
			end, page.From = begin, start+int64(begin)
		}
		if n < pageSize && start > 0 {
			continue
		}
		page.Messages = make([]model.Message, 0, n)
		for i := len(parts) - 1; i >= 0; i-- {
			page.Messages = append(page.Messages, parts[i]...)
		}
		page.End = to == size
		return page, nil
	}
}

// eachLine calls do for every complete line from an offset on, until it returns false.
func eachLine(f io.ReaderAt, from int64, do func(line []byte, offset int64) bool) error {
	buf := make([]byte, 0, 1<<20)
	for {
		n, err := f.ReadAt(buf[len(buf):cap(buf)], from+int64(len(buf)))
		buf = buf[:len(buf)+n]
		used := 0
		for {
			i := bytes.IndexByte(buf[used:], '\n')
			if i < 0 {
				break
			}
			if !do(buf[used:used+i+1], from+int64(used)) {
				return nil
			}
			used += i + 1
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if used == 0 && len(buf) == cap(buf) {
			bigger := make([]byte, len(buf), 2*cap(buf))
			copy(bigger, buf)
			buf = bigger
			continue
		}
		from += int64(used)
		buf = buf[:copy(buf, buf[used:])]
	}
}

// Search returns the latest messages that hold every word of query. stopped is closed when nobody waits any more.
func (c *Collector) Search(query string, stopped <-chan struct{}) []model.Match {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return []model.Match{}
	}
	type job struct {
		path, harness, session, subagent string
		at                               time.Time
	}
	var jobs []job
	c.mu.Lock()
	c.each(func(fs *fileState, session string) {
		j := job{fs.path, fs.session.Harness, session, "", fs.session.LastEvent}
		if fs.session.Parent != "" {
			j.subagent = fs.session.ID
		}
		jobs = append(jobs, j)
	})
	c.mu.Unlock()

	var mu sync.Mutex
	var wg sync.WaitGroup
	out := []model.Match{}
	next := make(chan job)
	for range searchers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range next {
				found := searchLog(j.path, j.harness, words)
				mu.Lock()
				for _, m := range found {
					m.Session, m.Subagent = j.session, j.subagent
					out = append(out, m)
				}
				mu.Unlock()
			}
		}()
	}
send:
	for _, j := range jobs {
		select {
		case next <- j:
		case <-stopped:
			break send
		}
	}
	close(next)
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out[:min(len(out), maxMatches)]
}

func searchLog(path, harness string, words []string) []model.Match {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	// Decoding every line is slow, so first drop lines without the longest plain word.
	plain := ""
	for _, w := range words {
		if len(w) > len(plain) && strings.Trim(w, "abcdefghijklmnopqrstuvwxyz0123456789-_.") == "" {
			plain = w
		}
	}
	var out []model.Match
	_ = eachLine(f, 0, func(line []byte, offset int64) bool {
		if plain != "" && !bytes.Contains(bytes.ToLower(line), []byte(plain)) {
			return true
		}
		for _, m := range adapters.Messages(harness, line) {
			if m.Kind == "system" {
				continue // the same long instructions in every session
			}
			if text, ok := excerpt(m.What+"\n"+m.Text, words); ok {
				out = append(out, model.Match{At: m.At, Kind: m.Kind, Text: text, Offset: offset})
			}
		}
		return true
	})
	return out[max(0, len(out)-maxMatches):]
}

// excerpt returns the text around the first match, if every word is there.
func excerpt(text string, words []string) (string, bool) {
	text = strings.Join(strings.Fields(text), " ")
	low := strings.ToLower(text)
	first := len(low)
	for _, w := range words {
		i := strings.Index(low, w)
		if i < 0 {
			return "", false
		}
		first = min(first, i)
	}
	r := []rune(text)
	at := len([]rune(low[:first]))
	from, to := max(0, min(at, len(r))-60), min(len(r), at+180)
	cut := string(r[from:to])
	if from > 0 {
		cut = "…" + cut
	}
	if to < len(r) {
		cut += "…"
	}
	return cut, true
}

// Resumable returns where a session can be continued from, if no program has it open.
func (c *Collector) Resumable(harness, id string) (dir string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if harness != "claude-code" {
		return "", errors.New("only Claude Code sessions can be answered from here")
	}
	c.refreshRunning()
	if c.running == nil {
		return "", errors.New("this version of Claude Code does not say which sessions are open")
	}
	for _, s := range c.sessions(time.Now()) {
		if s.Harness != harness || s.ID != id {
			continue
		}
		if _, open := c.running[id]; open {
			return "", errors.New("this session is open in its own app, so answer it there")
		}
		if s.State == model.StateRunning {
			return "", errors.New("this session is still working")
		}
		dir := resumeFrom(&s)
		if info, err := os.Stat(dir); dir == "" || err != nil || !info.IsDir() {
			return "", errors.New("the folder this session worked in is gone")
		}
		return filepath.Clean(dir), nil
	}
	return "", errors.New("this session is not listed")
}
