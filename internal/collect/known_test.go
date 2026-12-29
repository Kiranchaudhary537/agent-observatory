package collect

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

const historyKey = "_https://claude.ai\x00\x01cmdk-navigation-history:a:b"

func varint(n int) string   { return string(binary.AppendUvarint(nil, uint64(n))) }
func sized(s string) string { return varint(len(s)) + s }

// logOf writes one LevelDB log record that sets a key, split over blocks where needed.
func levelLog(seq uint64, key, val string) string {
	batch := string(binary.LittleEndian.AppendUint64(nil, seq)) + "\x01\x00\x00\x00" + "\x01" + sized(key) + sized(val)
	out := ""
	for first := true; first || batch != ""; first = false {
		n := min(len(batch), logBlock-7)
		kind := map[[2]bool]string{{true, true}: "\x01", {true, false}: "\x02", {false, false}: "\x03", {false, true}: "\x04"}[[2]bool{first, n == len(batch)}]
		out += "crc_" + string(binary.LittleEndian.AppendUint16(nil, uint16(n))) + kind + batch[:n]
		batch = batch[n:]
	}
	return out
}

// levelTable writes a one-entry table whose block is packed with Snappy.
func levelTable(seq uint64, key, val string) string {
	entry := func(k, v string) string {
		return "\x00" + varint(len(k)) + varint(len(v)) + k + v + "\x00\x00\x00\x00\x01\x00\x00\x00"
	}
	k := key + string(binary.LittleEndian.AppendUint64(nil, seq<<8|1))
	raw := entry(k, val)
	i := strings.Index(raw, "abababab") // packed as "ab" and a copy that overlaps itself
	literal := func(s string) string {
		return "\xf4" + string(binary.LittleEndian.AppendUint16(nil, uint16(len(s)-1))) + s
	}
	packed := varint(len(raw)) + literal(raw[:i+2]) + string([]byte{5<<2 | 2, 2, 0}) + literal(raw[i+8:])
	block := packed + "\x01crc_"
	index := entry(k, varint(0)+varint(len(packed)))
	foot := varint(0) + varint(0) + varint(len(block)) + varint(len(index))
	return block + index + "\x00crc_" + foot + strings.Repeat("\x00", 48-len(foot))
}

func TestClaudeAppProjects(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "Library/Application Support/Claude/Local Storage/leveldb")
	project := func(id, title string, at string) string {
		return `{"key":"epitaxy-project:` + id + `","title":"` + title + `","at":` + at + `}`
	}
	long := strings.Repeat("x", 2*logBlock)
	write(t, filepath.Join(dir, "1.ldb"), levelTable(5, historyKey+"2", "\x01["+project("chan_old", "abababab", "1000")+"]"))
	// The long record comes first, so that it starts at the edge of a block.
	write(t, filepath.Join(dir, "2.log"), levelLog(10, historyKey, "\x01["+project("chan_new", "Caf\xe9", "3000")+`,{"key":"code:local_1","title":"`+long+`","at":1},{"key":"epitaxy-thread:chan_new/cmsg_1","title":"Pick a design","parent":"Caf`+"\xe9"+`","at":2500}]`)+
		levelLog(9, historyKey, "\x01["+project("chan_new", "Old name", "2000")+"]"))
	c := New(home, "")
	got := c.Projects().Claude
	if len(got) != 2 || got[0].Name != "Café" || got[1].Name != "abababab" || len(got[0].Threads) != 1 || got[0].Threads[0].Title != "Pick a design" {
		t.Fatalf("got %+v", got)
	}

	// A file cut anywhere is read as far as it goes, and never crashes.
	for _, f := range []string{"1.ldb", "2.log"} {
		data, _ := os.ReadFile(filepath.Join(dir, f))
		for i := 0; i < len(data); i += 1 + len(data)/300 {
			readTable(data[i:], func([]byte, uint64, []byte) {})
			readLog(data[i:], func([]byte, uint64, []byte) {})
			unsnappy(data[i:])
		}
	}
}

func TestFoldersTheToolsList(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	for _, d := range []string{"quiet", "app", "cdx"} {
		write(t, filepath.Join(home, d, "f"), "")
	}
	write(t, filepath.Join(home, ".claude.json"), `{"projects":{"`+home+`":{},"`+home+`/quiet":{},"`+home+`/deleted":{}}}`)
	write(t, filepath.Join(home, "Library/Application Support/Command Code/snapshot.json"), `{"projects":[{"name":"My app","root":"`+home+`/app"}]}`)
	write(t, filepath.Join(home, ".codex/config.toml"), "[projects.\""+home+"/quiet\"]\ntrust_level = \"trusted\"\n")
	if _, err := exec.LookPath("sqlite3"); err == nil {
		sql := `CREATE TABLE projects(id,name,position);CREATE TABLE project_roots(project_id,position,path);INSERT INTO projects VALUES(1,'Tax work',0);INSERT INTO project_roots VALUES(1,0,'` + home + `/cdx');`
		if out, err := exec.Command("sqlite3", filepath.Join(home, ".codex/state_5.sqlite"), sql).CombinedOutput(); err != nil {
			t.Fatalf("%s", out)
		}
	} else {
		t.Log("no sqlite3, so Codex app projects are not tested")
	}
	got := map[string][]model.Known{}
	for _, p := range New(home, "").Projects().Folders {
		got[p.Name] = p.Known
	}
	if len(got["quiet"]) != 2 || len(got["app"]) != 1 || got["app"][0].Name != "My app" || got["deleted"] != nil || got[filepath.Base(home)] != nil {
		t.Errorf("got %+v", got)
	}
	if _, err := exec.LookPath("sqlite3"); err == nil && (len(got["cdx"]) != 1 || got["cdx"][0].Name != "Tax work") {
		t.Errorf("Codex project: %+v", got["cdx"])
	}
}
