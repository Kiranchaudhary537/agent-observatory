package adapters

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

var planRank = map[string]int{"go": 1, "goat": 2, "pro": 3, "max": 4}

// planName strips the catalog's account-type prefix: "individual-goat" is "goat".
func planName(p string) string {
	return strings.TrimPrefix(strings.ToLower(p), "individual-")
}

// planOK treats a plan it does not know (such as "provider") as locked.
func planOK(minPlan, userPlan string) bool {
	if minPlan == "" {
		return true
	}
	need, known := planRank[planName(minPlan)]
	return known && planRank[planName(userPlan)] >= need
}

// LoadModels reads the newest catalog Command Code has cached. It returns an
// empty list when there is none, because prices and plans go stale quickly.
func LoadModels(ccRoot, userPlan string) []model.ModelInfo {
	out := []model.ModelInfo{}

	var cfg struct {
		Starred []string `json:"starredModels"`
	}
	if b, err := os.ReadFile(filepath.Join(ccRoot, "config.json")); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	starred := map[string]bool{}
	for _, id := range cfg.Starred {
		starred[id] = true
	}

	var newest string
	var newestMod int64
	paths, _ := filepath.Glob(filepath.Join(ccRoot, "cache", "model-catalog", "v1", "catalog-*.json"))
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && info.ModTime().UnixNano() > newestMod {
			newest, newestMod = p, info.ModTime().UnixNano()
		}
	}
	b, err := os.ReadFile(newest)
	if err != nil {
		return out
	}
	var catalog struct {
		Body struct {
			Data []struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Context int64  `json:"context_length"`
				MinPlan string `json:"minimumPlan"`
				Display struct {
					Group string `json:"group"`
				} `json:"display"`
				Pricing *struct {
					Input  *float64 `json:"inputCost"`
					Output *float64 `json:"outputCost"`
				} `json:"pricing"`
			} `json:"data"`
		} `json:"body"`
	}
	if json.Unmarshal(b, &catalog) != nil {
		return out
	}
	for _, d := range catalog.Body.Data {
		m := model.ModelInfo{
			ID: d.ID, Name: d.Name, Group: d.Display.Group, Context: d.Context,
			MinPlan: planName(d.MinPlan), Accessible: planOK(d.MinPlan, userPlan),
			OpenWeight: strings.EqualFold(d.Display.Group, "Open Source"),
			Starred:    starred[d.ID],
			Free:       strings.HasSuffix(d.ID, ":free"),
		}
		if d.Pricing != nil {
			m.InputCost, m.OutputCost = d.Pricing.Input, d.Pricing.Output
			if m.InputCost != nil && m.OutputCost != nil && *m.InputCost == 0 && *m.OutputCost == 0 {
				m.Free = true
			}
		}
		if m.Name == "" {
			m.Name = d.ID
		}
		out = append(out, m)
	}
	rank := func(m model.ModelInfo) int {
		switch {
		case !m.Accessible:
			return 3
		case m.Starred:
			return 0
		case m.Free:
			return 1
		}
		return 2
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := rank(out[i]), rank(out[j]); a != b {
			return a < b
		}
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		return out[i].ID < out[j].ID
	})
	return out
}
