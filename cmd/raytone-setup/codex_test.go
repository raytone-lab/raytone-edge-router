package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestCodexProfileListsEveryAuthorizedModel(t *testing.T) {
	for _, platform := range []string{"windows", "darwin", "linux"} {
		s := fixtureSystem(t, platform)
		for n := 1; n <= 32; n *= 2 {
			ids := []string{}
			for i := 0; i < n; i++ {
				ids = append(ids, fmt.Sprintf("org/m-%d", i))
			}
			p, err := s.client("codex", "Codex", ids, "private")
			if err != nil {
				t.Fatal(err)
			}
			files := map[string][]byte{}
			for _, e := range p.edits {
				files[e.path] = e.data
			}
			var cfg map[string]any
			if err := toml.Unmarshal(files[s.targets["codex"][0]], &cfg); err != nil {
				t.Fatal(err)
			}
			path, _ := cfg["model_catalog_json"].(string)
			var cat struct {
				Models []struct{ Slug, Visibility string }
			}
			if path == "" || json.Unmarshal(files[path], &cat) != nil || len(cat.Models) != n {
				t.Fatalf("%s profile lost models for n=%d", platform, n)
			}
			for i, m := range cat.Models {
				if m.Slug != ids[i] || m.Visibility != "list" {
					t.Fatal("authorized model missing")
				}
			}
		}
	}
}

func TestCodexUnionOriginalProviderAndReversibleDefault(t *testing.T) {
	for _, platform := range []string{"windows", "darwin", "linux"} {
		for _, explicit := range []bool{false, true} {
			s := fixtureSystem(t, platform)
			root := s.targets["codexBase"][0]
			cache := filepath.Join(s.codex, "models_cache.json")
			source := `{"models":[{"slug":"old","display_name":"Favorite","priority":2,"visibility":"list","base_instructions":"private instructions"},{"slug":"both","visibility":"list","priority":1},{"slug":"secret","visibility":"hide"}]}`
			base := "notify = ['keep']\n[model_providers.custom]\nname = 'private provider'\nbase_url = 'http://localhost:1234/v1'\n[settings]\nmodel = 'unrelated'\n"
			provider, model := "openai", "both"
			if explicit {
				cache = filepath.Join(s.codex, "private source.json")
				base = "model = 'old'\r\nmodel_provider = 'custom'\r\nmodel_catalog_json = 'private source.json'\r\n" + base
				provider, model = "custom", "old"
			}
			legacy := "model = \"both\"\n" + legacyCodex
			putFile(t, s.targets["codex"][0], legacy)
			putFile(t, root, base)
			putFile(t, cache, source)
			b := batch{root: filepath.Join(s.root, "backups")}
			ids := []string{"new", "both"}
			p, err := s.codexPlan(ids, true, "")
			if err != nil {
				t.Fatal(platform, err)
			}
			plans := []plan{{providesKey: true}, p}
			for _, answer := range []string{"n\n", "y\n"} {
				var out bytes.Buffer
				if err := chinese.configure(&b, plans, bufio.NewReader(strings.NewReader(answer)), &out); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(out.String(), "private provider") || strings.Contains(out.String(), "private instructions") {
					t.Fatal("leaked user configuration")
				}
				if answer == "n\n" && (b.dir != "" || readFile(t, root) != base) {
					t.Fatal("unconfirmed mutation")
				}
			}
			config := func(id string) codexSettings {
				var cfg codexSettings
				if toml.Unmarshal([]byte(readFile(t, s.targets[id][0])), &cfg) != nil {
					t.Fatal("invalid TOML")
				}
				return cfg
			}
			orig := config("codexOriginal")
			def := config("codexBase")
			if orig.Provider != provider || orig.Model != model || readFile(t, orig.Catalog) != source || readFile(t, cache) != source {
				t.Fatal("original changed")
			}
			if def.Model != "new" || def.Provider != wifiProvider || !strings.Contains(readFile(t, root), base[strings.Index(base, "notify"):]) || config("codex").Model != "both" || config("codex").Catalog != def.Catalog {
				t.Fatal("incorrect profile")
			}
			if !reflect.DeepEqual(def.Providers["custom"], object{"name": "private provider", "base_url": "http://localhost:1234/v1"}) {
				t.Fatal("provider changed")
			}
			check := func(want []string) {
				raw := readFile(t, def.Catalog)
				var got struct {
					Models []struct{ Slug, Description string }
				}
				if json.Unmarshal([]byte(raw), &got) != nil || len(got.Models) != len(want) || strings.Contains(raw, "private instructions") {
					t.Fatal("invalid merged catalog")
				}
				for i, m := range got.Models {
					if m.Slug != want[i] || ((i < len(ids)) != (m.Description == "Raytone Wi-Fi")) || i >= len(ids) && !strings.Contains(m.Description, "codex -p original") {
						t.Fatal("source or order", m)
					}
				}
			}
			check([]string{"new", "both", "old"})
			putFile(t, cache, `{"models":[]}`)
			for _, force := range []bool{true, false} {
				again, err := s.codexPlan(ids, force, "")
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range again.edits {
					if e.changed() {
						t.Fatal("not idempotent", e.path)
					}
				}
			}
			priorCatalog := readFile(t, def.Catalog)
			for _, order := range [][]string{{"both", "new"}, {"new", "both"}} {
				kept, err := s.codexPlan(order, false, "")
				if err != nil || !kept.codex.Keep || kept.codex.Required || !strings.Contains(kept.codex.EnglishKeepLabel, "new") {
					t.Fatal("authorized default must survive model reordering", err)
				}
				for _, e := range kept.edits {
					if e.changed() {
						t.Fatal("reordering changed the two-model configuration", e.path)
					}
				}
			}
			ids = []string{"next"}
			refresh, err := s.codexPlan(ids, false, "")
			if err != nil {
				t.Fatal(err)
			}
			b2 := batch{root: b.root}
			blocked := []plan{{providesKey: true}, refresh}
			if refresh.codex == nil || !refresh.codex.Required || refresh.codex.Keep || chinese.configure(&b2, blocked, bufio.NewReader(strings.NewReader("y\n")), io.Discard) == nil || applyPlans(&b2, blocked) == nil || b2.dir != "" || config("codexBase").Model != "new" {
				t.Fatal("missing replacement must block the entire batch")
			}
			if readFile(t, def.Catalog) != priorCatalog {
				t.Fatal("catalog changed without consent")
			}
			s.offerCodexDefault(english, blocked, ids, bufio.NewReader(strings.NewReader("next\n")), io.Discard)
			refresh = blocked[1]
			if err = chinese.configure(&b2, []plan{{providesKey: true}, refresh}, bufio.NewReader(strings.NewReader("y\n")), io.Discard); err != nil {
				t.Fatal(err)
			}
			check([]string{"next", "both", "old"})
			for _, run := range []*batch{&b2, &b} {
				count, err := restore(run.root, run.dir, s.allowed())
				if err != nil || count != len(run.index.Entries) {
					t.Fatal("restore", err, count)
				}
			}
			if readFile(t, root) != base || readFile(t, s.targets["codex"][0]) != legacy || exists(orig.Catalog, def.Catalog, s.targets["codexOriginal"][0]) {
				t.Fatal("restore changed original files")
			}
		}
	}
}

func TestCodexForeignFilesNeverReplaced(t *testing.T) {
	for _, id := range []string{"codexOriginal", "codexSnapshot", "codexCatalog", "codexBase", "codex"} {
		s := fixtureSystem(t, "windows")
		path := s.targets[id][0]
		putFile(t, filepath.Join(s.codex, "models_cache.json"), `{"models":[{"slug":"old","visibility":"list"}]}`)
		putFile(t, path, "[model_providers.raytone-wifi]\nname = 'mine'\n")
		if _, err := s.codexPlan([]string{"new"}, true, ""); err == nil {
			t.Fatal("accepted foreign file", id)
		}
	}
}

func TestCodexMergedCatalogMembership(t *testing.T) {
	for router := 1; router < 16; router++ {
		for prior := 0; prior < 16; prior++ {
			var ids []string
			var orig []catalogModel
			want := map[string]bool{}
			for i, id := range []string{"d", "a", "org/p", "e"} {
				if router&(1<<i) != 0 {
					ids = append(ids, id, id)
					want[id] = true
				}
				if prior&(1<<i) != 0 {
					orig = append(orig, catalogModel{Slug: id})
					want[id] = true
				}
			}
			data, err := (system{}).mergedCatalog(ids, orig)
			if err != nil || !ownedCatalog(data) {
				t.Fatal("invalid catalog", err)
			}
			visible, err := readOriginal(data)
			if err != nil || len(visible) != len(want) {
				t.Fatal("incorrect union", err)
			}
			for _, m := range visible {
				if !want[m.Slug] {
					t.Fatal("duplicate or unexpected model")
				}
				delete(want, m.Slug)
			}
		}
	}
}

func TestCodexWindowsDefaultRequiresAuthorizedChoiceAndConsent(t *testing.T) {
	for _, lang := range []language{chinese, english} {
		t.Run(string(lang), func(t *testing.T) {
			checkCodexConsent(t, lang)
		})
	}
}

func checkCodexConsent(t *testing.T, lang language) {
	t.Helper()
	for _, choice := range []string{"", "\n", "stale\n", "selected", "selected\r\n", "old\n"} {
		s := fixtureSystem(t, "windows")
		putFile(t, filepath.Join(s.codex, "models_cache.json"), `{"models":[{"slug":"old","visibility":"list"}]}`)
		ids := []string{"first", "selected", "last"}
		plans := s.plans(ids, "private")
		s.offerCodexDefault(lang, plans, ids, bufio.NewReader(strings.NewReader(choice)), io.Discard)
		b := batch{root: filepath.Join(s.root, "backups")}
		if err := lang.configure(&b, plans, bufio.NewReader(strings.NewReader("n\n")), io.Discard); err != nil || exists(s.root) {
			t.Fatal("wrote before consent")
		}
		if err := lang.configure(&b, plans, bufio.NewReader(strings.NewReader("y\n")), io.Discard); err != nil {
			t.Fatal(err)
		}
		path := s.targets["codexBase"][0]
		if choice != "selected\r\n" {
			if exists(path, s.targets["codexOriginal"][0]) {
				t.Fatal("implicitly switched provider")
			}
			continue
		}
		for _, file := range []string{path, s.targets["codex"][0]} {
			var provider codexSettings
			if toml.Unmarshal([]byte(readFile(t, file)), &provider) != nil || provider.Model != "selected" {
				t.Fatal("choice ignored")
			}
			items, err := readOriginal([]byte(readFile(t, provider.Catalog)))
			if err != nil || len(items) != 4 || items[0].Slug != "selected" {
				t.Fatal("wrong menu default")
			}
		}
		plans = s.plans(ids, "private")
		for _, p := range plans {
			if p.err != nil {
				t.Fatal(p.err)
			}
			for _, e := range p.edits {
				if e.changed() {
					t.Fatal("refresh replaced selected model")
				}
			}
		}
		putFile(t, path, readFile(t, path)+"\n[projects]\n")
		if _, err := restore(b.root, b.dir, s.allowed()); err == nil || !exists(s.targets["codexCatalog"][0]) || !exists(s.targets["codexSnapshot"][0]) || !exists(s.targets["key"][0]) {
			t.Fatal("restore broke dependencies of edited config")
		}
	}
}

func TestCodexRefreshKeepsCapabilitiesBoundToSourceAndDropsStaleValues(t *testing.T) {
	original, err := readOriginal([]byte(`{"models":[{"slug":"both","visibility":"list","context_window":456,"supported_reasoning_levels":["none"]},{"slug":"original","visibility":"list","context_window":123456,"max_context_window":345678,"supported_reasoning_levels":[{"effort":"max","description":"private"}],"default_reasoning_level":"max"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	s := system{}
	for i := 1; i <= 60; i++ {
		window := i * 1024
		given := fmt.Sprintf(`,"context_window":%d,"supported_reasoning_levels":["low",{"effort":"high"},"low","unsafe/name"],"default_reasoning_level":"low"`, window)
		if i%2 == 0 {
			given = ""
		}
		list, err := readModels(strings.NewReader(`{"data":[{"id":"other","reasoning":true,"context_window":"bad"},{"id":"both"` + given + `},{"id":"both","context_window":999}]}`))
		if err != nil {
			t.Fatal(err)
		}
		s.details = list.Details
		data, err := s.mergedCatalog([]string{"both", "other"}, original)
		if err != nil || !ownedCatalog(data) || strings.Contains(string(data), "private") {
			t.Fatal(err)
		}
		var catalog struct {
			Models []struct {
				Slug, Description string
				Window            int                                    `json:"context_window"`
				Max               int                                    `json:"max_context_window"`
				Levels            []struct{ Effort, Description string } `json:"supported_reasoning_levels"`
				Default           string                                 `json:"default_reasoning_level"`
			}
		}
		if json.Unmarshal(data, &catalog) != nil || len(catalog.Models) != 3 {
			t.Fatal(string(data))
		}
		both, other, orig := catalog.Models[0], catalog.Models[1], catalog.Models[2]
		if orig.Slug != "original" || orig.Window != 123456 || orig.Max != 345678 || len(orig.Levels) != 1 || orig.Levels[0].Effort != "max" || orig.Default != "max" || !strings.Contains(orig.Description, "codex -p original") {
			t.Fatalf("lost original metadata %+v", orig)
		}
		if other.Window != 0 || other.Levels == nil || len(other.Levels) > 0 || other.Default != "" {
			t.Fatal("inferred missing values", other)
		}
		if i%2 == 0 {
			if both.Window != 0 || len(both.Levels) > 0 || both.Default != "" {
				t.Fatal("leaked old or other source metadata", both)
			}
		} else if both.Window != window || !strings.Contains(both.Description, fmt.Sprint(window)) || len(both.Levels) != 2 || both.Levels[0].Effort != "low" || both.Levels[1].Effort != "high" || both.Levels[0].Description == "" || both.Default != "low" {
			t.Fatal("wrong metadata", both)
		}
	}
}
