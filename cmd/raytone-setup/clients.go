package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/raytone-lab/raytone-edge-router/internal/modelinfo"
)

const host = "192.168.8.1:18885"
const rootURL = "http://" + host
const baseURL = rootURL + "/v1"

type system struct {
	details                                                  map[string]modelinfo.Capabilities
	home, platform, xdg, support, local, root, claude, codex string
	binaries                                                 map[string]bool
	extensions                                               map[string]bool
	targets                                                  map[string][]string
}

func exists(paths ...string) bool {
	for _, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			return true
		}
	}
	return false
}
func (s system) launcher(id string) string {
	name := "raytone-" + id
	if s.platform == "windows" {
		name += ".cmd"
	}
	return filepath.Join(s.root, "bin", name)
}
func (s system) allowed() map[string]bool {
	allowed := map[string]bool{}
	for _, paths := range s.targets {
		for _, p := range paths {
			allowed[p] = true
		}
	}
	for _, id := range []string{"codex", "claude", "aider", "qwen", "hermes", "goose"} {
		allowed[s.launcher(id)] = true
	}
	return allowed
}
func systemFor(home, platform string, env func(string) string) system {
	join := filepath.Join
	dir := func(name, defaultPath string) string {
		if value := env(name); filepath.IsAbs(value) {
			return filepath.Clean(value)
		}
		return defaultPath
	}
	xdg := dir("XDG_CONFIG_HOME", join(home, ".config"))
	s := system{home: home, platform: platform, xdg: xdg, root: join(xdg, "raytone-edge"), support: xdg, local: xdg, claude: dir("CLAUDE_CONFIG_DIR", join(home, ".claude")), codex: dir("CODEX_HOME", join(home, ".codex")), binaries: map[string]bool{}, extensions: map[string]bool{}}
	switch platform {
	case "darwin":
		s.support = join(home, "Library", "Application Support")
		s.local = s.support
	case "windows":
		s.support = dir("APPDATA", join(home, "AppData", "Roaming"))
		s.local = dir("LOCALAPPDATA", join(home, "AppData", "Local"))
	}
	s.targets = map[string][]string{
		"key":           {join(s.root, "api-key")},
		"opencode":      {join(xdg, "opencode", "opencode.json")},
		"openclaw":      {join(home, ".openclaw", "openclaw.json")},
		"pi":            {join(home, ".pi", "agent", "models.json"), join(home, ".pi", "models.json")},
		"omp":           {join(home, ".omp", "agent", "models.json"), join(home, ".omp", "models.json")},
		"crush":         {join(xdg, "crush", "crush.json"), join(home, ".config", "crush", "crush.json"), join(s.support, "crush", "crush.json")},
		"continue":      {join(home, ".continue", "config.yaml"), join(home, ".continue", "config.json")},
		"codex":         {join(s.codex, "raytone-edge.config.toml")},
		"codexCatalog":  {join(s.codex, "raytone-edge.models.json")},
		"codexBase":     {join(s.codex, "config.toml")},
		"codexOriginal": {join(s.codex, "original.config.toml")},
		"codexSnapshot": {join(s.codex, "raytone-original.models.json")},
		"claude":        {join(s.claude, "raytone-edge", "settings.json")},
	}
	return s
}

func (s system) detect(path string) {
	join := filepath.Join
	suffixes := []string{""}
	if s.platform == "windows" {
		suffixes = append(suffixes, ".exe", ".cmd", ".bat", ".com")
	}
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, id := range []string{"opencode", "openclaw", "pi", "omp", "codex", "claude", "crush", "continue", "aider", "hermes", "qwen", "goose", "cursor", "cursor-agent", "windsurf"} {
			if s.binaries[id] {
				continue
			}
			for _, suffix := range suffixes {
				if st, err := os.Stat(join(dir, id+suffix)); err == nil && st.Mode().IsRegular() {
					s.binaries[id] = true
					break
				}
			}
		}
	}
	for _, editor := range []string{".vscode", ".vscode-insiders", ".vscode-server", ".vscodium", ".cursor", ".windsurf"} {
		entries, _ := os.ReadDir(join(s.home, editor, "extensions"))
		for _, e := range entries {
			s.extensions[strings.ToLower(e.Name())] = true
		}
	}
}
func (s system) extension(id string) bool {
	for ext := range s.extensions {
		if ext == id || strings.HasPrefix(ext, id+"-") {
			return true
		}
	}
	for _, editor := range []string{"Code", "Code - Insiders", "VSCodium", "Cursor", "Windsurf"} {
		if exists(filepath.Join(s.support, editor, "User", "globalStorage", id)) {
			return true
		}
	}
	return false
}

func (s system) installed(id string) bool {
	if s.binaries[id] {
		return true
	}
	h := func(name string) string { return filepath.Join(s.home, name) }
	switch id {
	case "aider":
		return exists(h(".aider.conf.yml"), h(".aider.model.settings.yml"))
	case "qwen":
		return exists(h(".qwen"), h(".qwen-code/settings.json"))
	case "goose":
		return exists(filepath.Join(s.xdg, "goose"), h(".config/goose/config.yaml"), filepath.Join(s.support, "Block", "goose"))
	case "claude":
		return exists(s.claude)
	case "codex":
		return exists(s.codex)
	case "continue":
		return exists(h(".continue")) || s.extension("continue.continue")
	case "opencode", "crush":
		for _, target := range s.targets[id] {
			if exists(filepath.Dir(target)) {
				return true
			}
		}
		return false
	default:
		return exists(h("." + id))
	}
}
func (s system) manual() []plan {
	var out []plan
	add := func(name string, cloud bool) {
		hint := "在本机选择 OpenAI Compatible，地址填 " + baseURL + "，密钥填个人 Wi-Fi 密码，模型选上方授权 ID"
		en := "On this computer, choose OpenAI Compatible. Enter " + baseURL + " as the base URL, use your personal Wi-Fi password as the API key and select an authorized model ID."
		if cloud {
			en = "Cloud services cannot reach this local network. Never submit your Wi-Fi password to a cloud service."
			hint = "云端无法直连局域网，请勿向云端提交 Wi-Fi 密码"
		}
		out = append(out, plan{name: name, hint: "手动配置 · " + hint, englishHint: "Manual setup · " + en})
	}
	for _, ext := range []struct{ name, id string }{
		{"Cline", "saoudrizwan.claude-dev"}, {"Roo Code", "rooveterinaryinc.roo-cline"}, {"Kilo Code", "kilocode.kilo-code"}, {"GitHub Copilot", "github.copilot"},
	} {
		if s.extension(ext.id) || ext.id == "github.copilot" && s.extension("github.copilot-chat") {
			add(ext.name, ext.id == "github.copilot")
		}
	}
	for _, gui := range []struct {
		name, dir string
		other     []string
		cloud     bool
	}{
		{"Cursor", "cursor", []string{"Cursor"}, true}, {"Windsurf", "windsurf", []string{"Windsurf"}, true},
		{"Jan", "jan", []string{"Jan", "jan"}, false}, {"Cherry Studio", "cherrystudio", []string{"CherryStudio", "cherry-studio"}, false}, {"Chatbox", "chatbox", []string{"Chatbox", "chatbox", "xyz.chatboxapp.app"}, false},
	} {
		paths := []string{filepath.Join(s.home, "."+gui.dir), filepath.Join(s.home, "Applications", gui.name+".app"), filepath.Join(s.local, "Programs", gui.name)}
		if s.platform == "darwin" {
			paths = append(paths, filepath.Join("/Applications", gui.name+".app"))
		}
		for _, dir := range gui.other {
			paths = append(paths, filepath.Join(s.xdg, dir), filepath.Join(s.support, dir))
		}
		if exists(paths...) || s.binaries[gui.dir] || gui.dir == "cursor" && s.binaries["cursor-agent"] {
			add(gui.name, gui.cloud)
		}
	}
	return out
}

type object = map[string]any

func uniqueJSON(dec *json.Decoder) bool {
	tok, err := dec.Token()
	if err != nil {
		return false
	}
	if _, ok := tok.(json.Delim); !ok {
		return true
	}
	var seen map[string]bool
	if tok == json.Delim('{') {
		seen = make(map[string]bool)
	}
	for dec.More() {
		if seen != nil {
			key, err := dec.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[name] {
				return false
			}
			seen[name] = true
		}
		if !uniqueJSON(dec) {
			return false
		}
	}
	_, err = dec.Token()
	return err == nil
}

func parseObject(data []byte) (object, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return object{}, nil
	}
	var obj object
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	check := json.NewDecoder(bytes.NewReader(data))
	check.UseNumber()
	if !utf8.Valid(data) || !json.Valid(data) || !uniqueJSON(check) || dec.Decode(&obj) != nil || obj == nil {
		return nil, issue("原有 JSON 格式不支持，已保留", "The existing JSON format is unsupported. The file was left unchanged.")
	}
	return obj, nil
}
func section(obj object, path ...string) (object, error) {
	for _, name := range path {
		if _, present := obj[name]; !present {
			obj[name] = object{}
		}
		next, ok := obj[name].(object)
		if !ok {
			return nil, issue(fmt.Sprintf("原有 %s 格式不支持，已保留", name), fmt.Sprintf("The existing %s format is unsupported. The file was left unchanged.", name))
		}
		obj = next
	}
	return obj, nil
}
func sameURL(value any, want string) bool {
	v, ok := value.(string)
	return ok && strings.TrimRight(strings.TrimSpace(v), "/") == want
}
func whitelist(data object, models []string) error {
	d := data
	for _, k := range []string{"agents", "defaults"} {
		if _, ok := d[k]; !ok {
			return nil
		}
		var err error
		d, err = section(d, k)
		if err != nil {
			return err
		}
	}
	switch list := d["models"].(type) {
	case nil:
	case object:
		for _, id := range models {
			key := "raytone/" + id
			if _, ok := list[key]; !ok {
				list[key] = object{}
			}
		}
	case []any:
		for _, id := range models {
			key := "raytone/" + id
			if !slices.ContainsFunc(list, func(v any) bool { return v == key }) {
				list = append(list, key)
			}
		}
		d["models"] = list
	default:
		return issue("原有模型白名单格式不支持，已保留", "The model allowlist format is unsupported. The file was left unchanged.")
	}
	return nil
}

var conflict = issue("已有不同的同名配置，已保留", "A different configuration already uses this name. It was left unchanged.")

func mergeProvider(id string, data object, models []string, key string) error {
	group := []string{"providers"}
	if id == "opencode" {
		group = []string{"provider"}
	}
	if id == "openclaw" {
		group = []string{"models", "providers"}
	}
	providers, err := section(data, group...)
	if err != nil {
		return err
	}
	_, present := providers["raytone"]
	p, err := section(providers, "raytone")
	if err != nil {
		return err
	}
	if id == "opencode" {
		options, err := section(p, "options")
		if err != nil {
			return err
		}
		if present && !sameURL(options["baseURL"], baseURL) {
			return conflict
		}
		if p["npm"] == nil {
			p["npm"] = "@ai-sdk/openai-compatible"
		}
		if p["name"] == nil {
			p["name"] = "Raytone Edge"
		}
		options["baseURL"], options["apiKey"] = baseURL, key
		if err := ensureClientHeaders(options, id); err != nil {
			return err
		}
		mapping := object{}
		for _, m := range models {
			mapping[m] = object{"name": m}
		}
		p["models"] = mapping
		return nil
	}
	if id == "crush" {
		if present && !sameURL(p["base_url"], baseURL) {
			return conflict
		}
		p["type"], p["base_url"], p["api_key"] = "openai", baseURL, key
	} else {
		if present && !sameURL(p["baseUrl"], baseURL) {
			return conflict
		}
		p["baseUrl"], p["apiKey"] = baseURL, key
		if p["api"] == nil {
			p["api"] = "openai-completions"
		}
		if id == "pi" || id == "omp" || id == "openclaw" {
			if err := ensureClientHeaders(p, id); err != nil {
				return err
			}
		}
	}
	var list []object
	for _, m := range models {
		item := object{"id": m, "name": m}
		switch id {
		case "crush":
			item["context_window"], item["default_max_tokens"] = 128000, 4096
		case "openclaw":
			item["contextWindow"], item["maxTokens"] = 128000, 8192
		default:
			item["reasoning"], item["input"] = false, []string{"text"}
			item["cost"] = object{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0}
			item["contextWindow"], item["maxTokens"] = 128000, 4096
		}
		list = append(list, item)
	}
	p["models"] = list
	if id == "openclaw" {
		return whitelist(data, models)
	}
	return nil
}

type plan struct {
	name, hint, englishHint string
	edits                   []edit
	err                     error
	needsKey, providesKey   bool
	codex                   *codexChoice
}

func (p plan) label(lang language) string {
	if p.providesKey {
		return lang.text(p.name, "Launcher credentials")
	}
	return p.name
}

func (p plan) failure(err error) error {
	return wrapIssue(p.name+" ", p.label(english)+" ", err)
}

func (s system) client(id, name string, models []string, key string) (plan, error) {
	if id == "codex" {
		return s.codexPlan(models, false, "")
	}
	p := plan{name: name}
	target := ""
	var claudeEnv object
	for _, path := range s.targets[id] {
		if target == "" {
			target = path
		}
		if exists(path) {
			target = path
			break
		}
	}
	if id == "opencode" && exists(target+"c") {
		return p, issue("已有 OpenCode JSONC 文件，请手动合并", "An OpenCode JSONC file already exists. Merge the changes manually.")
	}
	if target != "" {
		old, err := inspect(target)
		if err != nil {
			return p, err
		}
		var data []byte
		switch id {
		case "continue":
			data, err = mergeContinue(old.data, filepath.Ext(target) == ".json", models, key)
		default:
			var cfg object
			cfg, err = parseObject(old.data)
			if err != nil {
				return p, err
			}
			if id == "claude" {
				err = mergeClaude(cfg, models)
				claudeEnv, _ = cfg["env"].(object)
			} else {
				err = mergeProvider(id, cfg, models, key)
			}
			if err != nil {
				return p, err
			}
			data, err = json.MarshalIndent(cfg, "", "  ")
			data = append(data, '\n')
		}
		if err != nil {
			return p, err
		}
		p.edits = append(p.edits, edit{target, old, data, 0600})
	}
	switch id {
	case "claude", "aider", "goose", "hermes", "qwen":
		launch, err := s.prepareLauncher(id, models[0], claudeEnv)
		if err != nil {
			return p, err
		}
		p.edits = append(p.edits, launch)
		p.needsKey = true
		p.hint = "专用启动器 " + launch.path
		p.englishHint = "Dedicated launcher " + launch.path
	case "continue":
		p.hint = "选择 Raytone - " + models[0]
		p.englishHint = "Select Raytone - " + models[0]
	default:
		p.hint = "选择 raytone/" + models[0]
		p.englishHint = "Select raytone/" + models[0]
	}
	return p, nil
}
func (s system) plans(models []string, key string) []plan {
	var out []plan
	needsKey := false
	for _, pair := range [][2]string{{"opencode", "OpenCode"}, {"openclaw", "OpenClaw"}, {"pi", "Pi"}, {"omp", "OMP"}, {"continue", "Continue"}, {"crush", "Crush"}, {"codex", "Codex"}, {"claude", "Claude Code"}, {"aider", "Aider"}, {"goose", "Goose"}, {"hermes", "Hermes Agent"}, {"qwen", "Qwen Code"}} {
		if !s.installed(pair[0]) {
			continue
		}
		p, err := s.client(pair[0], pair[1], models, key)
		if err != nil {
			p = plan{name: pair[1], err: err}
		}
		needsKey = needsKey || p.needsKey
		out = append(out, p)
	}
	if needsKey {
		target := s.targets["key"][0]
		old, err := inspect(target)
		p := plan{name: "启动器共享凭据", err: err, providesKey: true}
		if err == nil {
			p.edits = []edit{{target, old, []byte(key), 0600}}
		} else {
			for i := range out {
				if out[i].needsKey {
					out[i] = plan{name: out[i].name, err: issue("无法安全保存启动器凭据", "Unable to safely save launcher credentials")}
				}
			}
		}
		out = append([]plan{p}, out...)
	}
	return append(out, s.manual()...)
}
