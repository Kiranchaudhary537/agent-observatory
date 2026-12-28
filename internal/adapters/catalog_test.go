package adapters

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadModels(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "cache/model-catalog/v1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	catalog := `{"body":{"data":[
		{"id":"a","minimumPlan":"individual-go","pricing":{"inputCost":0,"outputCost":0}},
		{"id":"b","minimumPlan":"individual-pro","pricing":{"inputCost":1,"outputCost":2}},
		{"id":"c","minimumPlan":"individual-provider"},
		{"id":"d","minimumPlan":"individual-goat"}]}}`
	if err := os.WriteFile(filepath.Join(dir, "catalog-1.json"), []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}
	want := map[string]struct{ open, free bool }{"a": {true, true}, "b": {false, false}, "c": {false, false}, "d": {true, false}}
	got := LoadModels(root, "goat")
	if len(got) != len(want) {
		t.Fatalf("got %d models", len(got))
	}
	for _, m := range got {
		if w := want[m.ID]; m.Accessible != w.open || m.Free != w.free {
			t.Errorf("%s: accessible %v free %v, want %+v", m.ID, m.Accessible, m.Free, w)
		}
	}
}
