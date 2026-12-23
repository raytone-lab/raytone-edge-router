package main

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func headerConfig(id, headerName, headerValue string) string {
	switch id {
	case "opencode":
		return headerObject(id, headerName, headerValue)
	case "pi", "omp":
		return `{"providers":{"personal":{"apiKey":"keep"},"raytone":{"baseUrl":"` + baseURL + `"` + headerField(headerName, headerValue) + `}}}`
	case "openclaw":
		return `{"agents":{"defaults":{"models":["keep"]}},"models":{"providers":{"personal":{"apiKey":"keep"},"raytone":{"baseUrl":"` + baseURL + `"` + headerField(headerName, headerValue) + `}}}}`
	}
	return ""
}

func headerField(name, value string) string {
	if name == "" {
		return ""
	}
	return `,"headers":{"` + name + `":"` + value + `","X-Other":"keep"}`
}

func headerObject(id, name, value string) string {
	if id != "opencode" {
		return ""
	}
	headers := `{}`
	if name != "" {
		headers = `{"` + name + `":"` + value + `","X-Other":"keep"}`
	}
	return `{"theme":"keep","provider":{"personal":{"limit":922337203685477580795},"raytone":{"baseUrl":"` + baseURL + `","options":{"baseURL":"` + baseURL + `","headers":` + headers + `}}}}`
}

func clientHeaderSpecs() map[string]string {
	return map[string]string{"opencode": "opencode", "pi": "pi", "omp": "omp", "openclaw": "openclaw"}
}

func TestClientHeaderInjectedAndIdempotent(t *testing.T) {
	for id, want := range clientHeaderSpecs() {
		t.Run(id, func(t *testing.T) {
			s := fixtureSystem(t, "linux")
			putFile(t, s.targets[id][0], headerConfig(id, "", ""))
			p, err := s.client(id, id, []string{"demo"}, "secret")
			if err != nil || len(p.edits) != 1 {
				t.Fatal(err, len(p.edits))
			}
			data := p.edits[0].data
			var root object
			if err := jsonUnmarshalObject(data, &root); err != nil {
				t.Fatal(err)
			}
			headers := findRaytoneHeaders(t, id, root)
			if headers["X-Raytone-Client"] != want {
				t.Fatal(headers, want)
			}
			if headers["X-Other"] != nil {
				t.Fatal("unexpected existing header", headers)
			}
			if id == "opencode" && !strings.Contains(string(data), "922337203685477580795") {
				t.Fatal("large integer changed")
			}
			putFile(t, s.targets[id][0], string(data))
			again, err := s.client(id, id, []string{"demo"}, "secret")
			if err != nil || again.edits[0].changed() {
				t.Fatal("not idempotent", err)
			}
		})
	}
}

func jsonUnmarshalObject(data []byte, dst *object) error {
	var err error
	*dst, err = parseObject(data)
	return err
}

func findRaytoneHeaders(t *testing.T, id string, root object) object {
	t.Helper()
	var provider object
	switch id {
	case "opencode":
		all := root["provider"].(object)
		provider = all["raytone"].(object)
		options := provider["options"].(object)
		return options["headers"].(object)
	case "pi", "omp":
		provider = root["providers"].(object)["raytone"].(object)
	case "openclaw":
		provider = root["models"].(object)["providers"].(object)["raytone"].(object)
	default:
		t.Fatal(id)
	}
	return provider["headers"].(object)
}

func TestClientHeaderNeverOverwritesUserCaseInsensitiveConflict(t *testing.T) {
	for id, want := range clientHeaderSpecs() {
		for _, name := range []string{"X-Raytone-Client", "x-raytone-client", "X-RAYTONE-CLIENT", "x-Raytone-Client"} {
			for _, value := range []string{"custom", want} {
				t.Run(id+"/"+name+"/"+value, func(t *testing.T) {
					s := fixtureSystem(t, "linux")
					old := headerConfig(id, name, value)
					putFile(t, s.targets[id][0], old)
					p, err := s.client(id, id, []string{"demo"}, "secret")
					if err != nil || len(p.edits) != 1 {
						t.Fatal(err)
					}
					root, err := parseObject(p.edits[0].data)
					if err != nil {
						t.Fatal(err)
					}
					headers := findRaytoneHeaders(t, id, root)
					count := 0
					for key, got := range headers {
						if strings.EqualFold(key, "X-Raytone-Client") {
							count++
							if key != name || got != value {
								t.Fatal("overwrote conflict", key, got)
							}
						}
					}
					if count != 1 || headers["X-Other"] != "keep" {
						t.Fatal("conflict header not preserved", headers)
					}
				})
			}
		}
	}
}

func TestClientHeaderRejectsNonObjectHeaders(t *testing.T) {
	for id := range clientHeaderSpecs() {
		for _, bad := range []string{`"value"`, `[]`, `7`, `null`} {
			t.Run(id+"/"+bad, func(t *testing.T) {
				s := fixtureSystem(t, "linux")
				var old string
				switch id {
				case "opencode":
					old = `{"provider":{"raytone":{"options":{"baseURL":"` + baseURL + `","headers":` + bad + `}}}}`
				case "pi", "omp":
					old = `{"providers":{"raytone":{"baseUrl":"` + baseURL + `","headers":` + bad + `}}}`
				case "openclaw":
					old = `{"models":{"providers":{"raytone":{"baseUrl":"` + baseURL + `","headers":` + bad + `}}}}`
				}
				putFile(t, s.targets[id][0], old)
				p, err := s.client(id, id, []string{"demo"}, "secret")
				if err == nil || len(p.edits) != 0 || readFile(t, s.targets[id][0]) != old {
					t.Fatal("accepted invalid headers", err, len(p.edits))
				}
			})
		}
	}
}

func TestClaudeHeaderOnlyInIsolatedConfigAndPreservesExisting(t *testing.T) {
	for _, existing := range []string{"", "X-Custom: keep", "x-raytone-client: custom"} {
		t.Run(existing, func(t *testing.T) {
			s := fixtureSystem(t, "linux")
			global := filepath.Join(s.claude, "settings.json")
			putFile(t, global, `{"env":{"KEEP":"1"}}`)
			isolated := s.targets["claude"][0]
			if existing != "" {
				putFile(t, isolated, `{"env":{"ANTHROPIC_CUSTOM_HEADERS":"`+existing+`"}}`)
			}
			p, err := s.client("claude", "Claude Code", []string{"demo"}, "secret")
			if err != nil {
				t.Fatal(err)
			}
			var settings object
			for _, e := range p.edits {
				if e.path == isolated {
					settings, err = parseObject(e.data)
					if err != nil {
						t.Fatal(err)
					}
				}
				if e.path == global {
					t.Fatal("modified global Claude settings")
				}
			}
			if settings == nil {
				t.Fatal("missing isolated settings")
			}
			env := settings["env"].(object)
			got, _ := env["ANTHROPIC_CUSTOM_HEADERS"].(string)
			if existing == "" {
				if got != "X-Raytone-Client: claude-code" {
					t.Fatal(got)
				}
			} else if got != existing {
				t.Fatal("overwrote custom headers", got)
			}
			if readFile(t, global) != `{"env":{"KEEP":"1"}}` {
				t.Fatal("global settings changed")
			}
			if err := writeAtomic(isolated, p.edits[0].data, 0600); err == nil {
				again, err := s.client("claude", "Claude Code", []string{"demo"}, "secret")
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range again.edits {
					if e.path == isolated && e.changed() {
						t.Fatal("not idempotent")
					}
				}
			}
		})
	}
}

const oldLegacyCodexTemplate = `model_provider = "raytone-edge"

[model_providers.raytone-edge]
name = "Raytone Edge Router"
base_url = "http://192.168.8.1:18885/v1"
wire_api = "responses"
env_key = "RAYTONE_API_KEY"
supports_websockets = false
`

func TestCodexHeaderInProfileAndDefaultProvider(t *testing.T) {
	s := fixtureSystem(t, "linux")
	putFile(t, filepath.Join(s.codex, "models_cache.json"), `{"models":[{"slug":"old","visibility":"list"}]}`)
	p, err := s.codexPlan([]string{"new"}, true, "")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, e := range p.edits {
		files[e.path] = e.data
	}
	var profile codexSettings
	if err := toml.Unmarshal(files[s.targets["codex"][0]], &profile); err != nil {
		t.Fatal(err)
	}
	if got := profile.Providers["raytone-edge"]["http_headers"]; !reflect.DeepEqual(got, map[string]any{"X-Raytone-Client": "codex"}) {
		t.Fatal("profile header", got)
	}
	var base codexSettings
	if err := toml.Unmarshal(files[s.targets["codexBase"][0]], &base); err != nil {
		t.Fatal(err)
	}
	if got := base.Providers[wifiProvider]["http_headers"]; !reflect.DeepEqual(got, map[string]any{"X-Raytone-Client": "codex"}) {
		t.Fatal("base header", got)
	}
	b := batch{root: filepath.Join(s.root, "backups")}
	for _, e := range p.edits {
		if err := b.apply(e); err != nil {
			t.Fatal(err)
		}
	}
	again, err := s.codexPlan([]string{"new"}, true, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range again.edits {
		if e.changed() {
			t.Fatal("codex header not idempotent", e.path)
		}
	}
}

func TestCodexLegacyProfileAndProviderMigrateToHeader(t *testing.T) {
	s := fixtureSystem(t, "linux")
	putFile(t, filepath.Join(s.codex, "models_cache.json"), `{"models":[{"slug":"old","visibility":"list"}]}`)
	putFile(t, s.targets["codex"][0], "model = \"old\"\n"+oldLegacyCodexTemplate)
	p, err := s.codexPlan([]string{"old"}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	var compat codexSettings
	for _, e := range p.edits {
		if e.path == s.targets["codex"][0] {
			if err := toml.Unmarshal(e.data, &compat); err != nil {
				t.Fatal(err)
			}
			if got := compat.Providers["raytone-edge"]["http_headers"]; !reflect.DeepEqual(got, map[string]any{"X-Raytone-Client": "codex"}) {
				t.Fatal("legacy profile not migrated", got)
			}
		}
	}
	if compat.Providers["raytone-edge"] == nil {
		t.Fatal("profile not rewritten")
	}
	b := batch{root: filepath.Join(s.root, "backups")}
	for _, e := range p.edits {
		if err := b.apply(e); err != nil {
			t.Fatal(err)
		}
	}
	again, err := s.codexPlan([]string{"old"}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range again.edits {
		if e.changed() {
			t.Fatal("migrated profile not idempotent", e.path)
		}
	}
	first, err := s.codexPlan([]string{"new"}, true, "")
	if err != nil {
		t.Fatal(err)
	}
	b2 := batch{root: filepath.Join(s.root, "backups")}
	for _, e := range first.edits {
		if err := b2.apply(e); err != nil {
			t.Fatal(err)
		}
	}
	basePath := s.targets["codexBase"][0]
	baseText := strings.Replace(readFile(t, basePath), "http_headers = { \"X-Raytone-Client\" = \"codex\" }\n", "", 1)
	prefix := "notify = ['keep']\nnotes = '''\n[model_providers.raytone-wifi]\n'''\n"
	baseText = prefix + baseText
	putFile(t, basePath, baseText)
	upgrade, err := s.codexPlan([]string{"new"}, true, "")
	if err != nil {
		t.Fatal(err)
	}
	var changedBase []byte
	for _, e := range upgrade.edits {
		if e.path == basePath {
			changedBase = e.data
		}
	}
	if changedBase == nil {
		t.Fatal("missing base migration")
	}
	var upgraded codexSettings
	if err := toml.Unmarshal(changedBase, &upgraded); err != nil {
		t.Fatal(err)
	}
	if got := upgraded.Providers[wifiProvider]["http_headers"]; !reflect.DeepEqual(got, map[string]any{"X-Raytone-Client": "codex"}) {
		t.Fatal("legacy provider not migrated", got)
	}
	if !strings.HasPrefix(string(changedBase), prefix) {
		t.Fatal("lost user configuration during migration")
	}
	if err := writeAtomic(basePath, changedBase, 0600); err != nil {
		t.Fatal(err)
	}
	stable, err := s.codexPlan([]string{"new"}, true, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range stable.edits {
		if e.changed() {
			t.Fatal("provider migration not idempotent", e.path)
		}
	}
}

func TestCodexCustomProviderHeaderIsRejectedNotOverwritten(t *testing.T) {
	s := fixtureSystem(t, "linux")
	putFile(t, filepath.Join(s.codex, "models_cache.json"), `{"models":[{"slug":"old","visibility":"list"}]}`)
	first, err := s.codexPlan([]string{"new"}, true, "")
	if err != nil {
		t.Fatal(err)
	}
	b := batch{root: filepath.Join(s.root, "backups")}
	for _, e := range first.edits {
		if err := b.apply(e); err != nil {
			t.Fatal(err)
		}
	}
	basePath := s.targets["codexBase"][0]
	baseText := strings.Replace(readFile(t, basePath), `"X-Raytone-Client" = "codex"`, `"x-raytone-client" = "mine"`, 1)
	putFile(t, basePath, baseText)
	if p, err := s.codexPlan([]string{"new"}, true, ""); err == nil || len(p.edits) != 0 || readFile(t, basePath) != baseText {
		t.Fatal("overwrote custom Codex header", err)
	}
}
