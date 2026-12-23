package main

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"

	"github.com/raytone-lab/raytone-edge-router/internal/modelinfo"
)

const wifiProvider = "raytone-wifi"

type codexChoice struct {
	Required, Keep                  bool
	KeepLabel, EnglishKeepLabel     string
	Placeholder, EnglishPlaceholder string
	Provider                        string
}

type codexSettings struct {
	Model     string            `toml:"model"`
	Provider  string            `toml:"model_provider"`
	Catalog   string            `toml:"model_catalog_json"`
	Providers map[string]object `toml:"model_providers"`
}

func tomlString(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func (c codexSettings) header() string {
	return "model = " + tomlString(c.Model) + "\nmodel_provider = " + tomlString(c.Provider) + "\nmodel_catalog_json = " + tomlString(c.Catalog) + "\n"
}

func (s system) wifiTable() string {
	command, args := "/bin/cat", []string{"api-key"}
	if s.platform == "windows" {
		command = filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
		args = []string{"/d", "/c", "type", "api-key"}
	}
	argv, _ := json.Marshal(args)
	return fmt.Sprintf(`
[model_providers.%s]
name = "Raytone Wi-Fi"
base_url = "%s"
wire_api = "responses"
supports_websockets = false
%s
[model_providers.%s.auth]
command = %s
args = %s
cwd = %s
`, wifiProvider, baseURL, codexProviderHeader, wifiProvider, tomlString(command), argv, tomlString(s.root))
}

func updateCodexBase(old []byte, goal codexSettings, table string) ([]byte, error) {
	values := map[string]string{"model": goal.Model, "model_provider": goal.Provider, "model_catalog_json": goal.Catalog}
	var p unstable.Parser
	p.Reset(old)
	var out bytes.Buffer
	start := 0
	for p.NextExpression() {
		e := p.Expression()
		if e.Kind != unstable.KeyValue {
			break
		}
		k := e.Key()
		if !k.Next() || !k.IsLast() {
			continue
		}
		key := string(k.Node().Data)
		value, ok := values[key]
		if !ok {
			continue
		}
		if e.Value().Kind != unstable.String {
			return nil, conflict
		}
		r := e.Value().Raw
		out.Write(old[start:r.Offset])
		out.WriteString(tomlString(value))
		start = int(r.Offset + r.Length)
		delete(values, key)
	}
	if p.Error() != nil {
		return nil, conflict
	}
	out.Write(old[start:])
	var prefix strings.Builder
	for _, key := range []string{"model", "model_provider", "model_catalog_json"} {
		if value, ok := values[key]; ok {
			fmt.Fprintf(&prefix, "%s = %s\n", key, tomlString(value))
		}
	}
	result := []byte(prefix.String() + out.String() + table)
	var check codexSettings
	if toml.Unmarshal(result, &check) != nil || check.Model != goal.Model || check.Provider != goal.Provider || check.Catalog != goal.Catalog {
		return nil, conflict
	}
	return result, nil
}

type catalogModel struct {
	modelinfo.Fields
	Slug       string `json:"slug"`
	Name       string `json:"display_name"`
	Visibility string `json:"visibility"`
	Priority   int    `json:"priority"`
}

func readOriginal(data []byte) ([]catalogModel, error) {
	var catalog struct {
		Models []catalogModel `json:"models"`
	}
	if json.Unmarshal(data, &catalog) != nil || len(catalog.Models) == 0 {
		return nil, issue("原模型目录无效，保留 Codex 配置", "The original model catalog is invalid. Codex settings were left unchanged.")
	}
	var visible []catalogModel
	for _, m := range catalog.Models {
		if m.Visibility == "list" && modelID.MatchString(m.Slug) {
			visible = append(visible, m)
		}
	}
	slices.SortStableFunc(visible, func(a, b catalogModel) int {
		return cmp.Compare(a.Priority, b.Priority)
	})
	return visible, nil
}

func pickerEntry(id, name, description string, priority int, caps modelinfo.Capabilities) object {
	levels := make([]object, 0, len(caps.Levels))
	for _, level := range caps.Levels {
		levels = append(levels, object{"effort": level.Effort, "description": level.Effort})
	}
	entry := object{
		"slug": id, "display_name": name, "description": description, "priority": priority,
		"base_instructions": "You are Codex, a coding agent. Follow the user's request and applicable project instructions. Verify changes before reporting results.",
		"shell_type":        "unified_exec", "visibility": "list", "supported_in_api": true,
		"supported_reasoning_levels": levels, "default_reasoning_summary": "none", "support_verbosity": false,
		"apply_patch_tool_type": "freeform", "truncation_policy": object{"mode": "tokens", "limit": 10000},
		"input_modalities": []string{"text"}, "experimental_supported_tools": []string{}, "supports_search_tool": false,
		"use_responses_lite": false,
	}
	if caps.ContextWindow > 0 {
		entry["context_window"] = caps.ContextWindow
		entry["description"] = fmt.Sprintf("%s | %d tokens", description, caps.ContextWindow)
	}
	if caps.MaxContextWindow > 0 {
		entry["max_context_window"] = caps.MaxContextWindow
	}
	if caps.DefaultLevel != "" {
		entry["default_reasoning_level"] = caps.DefaultLevel
	}
	return entry
}

func (s system) mergedCatalog(models []string, original []catalogModel) ([]byte, error) {
	entries := []object{}
	seen := map[string]bool{}
	for _, id := range models {
		if !modelID.MatchString(id) {
			return nil, conflict
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		entries = append(entries, pickerEntry(id, id, "Raytone Wi-Fi", len(entries)+1, s.details[id]))
	}
	for _, m := range original {
		if seen[m.Slug] {
			continue
		}
		seen[m.Slug] = true
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = m.Slug
		}
		entries = append(entries, pickerEntry(m.Slug, name, "Original | codex -p original", len(entries)+1, m.Capabilities()))
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return nil, err
	}
	return json.Marshal(object{"models": json.RawMessage(data), "raytone_edge": checksum(data)})
}

func ownedCatalog(data []byte) bool {
	var catalog struct {
		Models json.RawMessage `json:"models"`
		Digest string          `json:"raytone_edge"`
	}
	return json.Unmarshal(data, &catalog) == nil && len(catalog.Models) > 0 && catalog.Digest == checksum(catalog.Models)
}

func (s system) codexEdit(key string) (edit, error) {
	path := s.targets[key][0]
	old, err := inspect(path)
	return edit{path: path, old: old, mode: 0600}, err
}

func (s system) originalProfile(cfg *codexSettings, managed bool) ([]edit, []catalogModel, error) {
	profile, err := s.codexEdit("codexOriginal")
	if err != nil {
		return nil, nil, err
	}
	saved, err := s.codexEdit("codexSnapshot")
	if err != nil {
		return nil, nil, err
	}
	if managed {
		var original codexSettings
		if !profile.old.exists || !saved.old.exists || toml.Unmarshal(profile.old.data, &original) != nil || original.Catalog != saved.path || original.Provider == wifiProvider || original.Provider == "" {
			return nil, nil, conflict
		}
		items, err := readOriginal(saved.old.data)
		return nil, items, err
	}
	if profile.old.exists || saved.old.exists {
		return nil, nil, conflict
	}
	path := cfg.Catalog
	if path == "" {
		path = filepath.Join(s.codex, "models_cache.json")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.codex, path)
	}
	original, err := inspect(path)
	if err != nil {
		return nil, nil, err
	}
	if !original.exists {
		return nil, nil, issue("缺少原模型目录，请先运行一次普通 codex 并打开 /model", "The original model catalog is missing. Run codex without a profile and open /model first.")
	}
	items, err := readOriginal(original.data)
	if err != nil {
		return nil, nil, err
	}
	if cfg.Model == "" {
		if len(items) == 0 {
			return nil, nil, issue("无法识别原默认模型", "Unable to identify the original default model")
		}
		cfg.Model = items[0].Slug
	}
	if cfg.Provider == "" {
		cfg.Provider = "openai"
	}
	cfg.Catalog = saved.path
	saved.data = original.data
	profile.data = []byte(cfg.header())
	return []edit{saved, profile}, items, nil
}

func keepCodexLabel(managed bool, provider, model string) (string, string) {
	if managed {
		return fmt.Sprintf("保留当前默认（供应商 %s，模型 %s）", provider, model), fmt.Sprintf("Keep current default (provider %s, model %s)", provider, model)
	}
	zh, en := "保留原默认，仅使用专用启动器", "Keep original default; use dedicated launcher only"
	if provider != "" && model != "" {
		zh += fmt.Sprintf("（供应商 %s，模型 %s）", provider, model)
		en += fmt.Sprintf(" (provider %s, model %s)", provider, model)
	}
	return zh, en
}

func (s system) codexPlan(models []string, switchDefault bool, preferred string) (plan, error) {
	if len(models) == 0 || preferred != "" && !slices.Contains(models, preferred) {
		return plan{}, issue("请选择当前账号已授权的模型 ID", "Please choose a model ID authorized for this account")
	}
	p := plan{name: "Codex", needsKey: true}
	catalog, err := s.codexEdit("codexCatalog")
	if err != nil {
		return p, err
	}
	if catalog.old.exists && !ownedCatalog(catalog.old.data) {
		return p, conflict
	}
	profile, err := s.codexEdit("codex")
	if err != nil {
		return p, err
	}
	base, err := s.codexEdit("codexBase")
	if err != nil {
		return p, err
	}
	var cfg codexSettings
	if toml.Unmarshal(base.old.data, &cfg) != nil {
		return p, issue("无法安全解析 Codex 配置，已保留", "Could not safely parse the Codex settings. They were left unchanged.")
	}
	launch, err := s.prepareLauncher("codex", models[0], nil)
	if err != nil {
		return p, err
	}
	table := s.wifiTable()
	managed := cfg.Provider == wifiProvider && cfg.Catalog == catalog.path
	if managed {
		var expected codexSettings
		if !catalog.old.exists || toml.Unmarshal([]byte(table), &expected) != nil {
			return p, conflict
		}
		table = ""
		provider := expected.Providers[wifiProvider]
		if !reflect.DeepEqual(cfg.Providers[wifiProvider], provider) {
			delete(provider, "http_headers")
			if !reflect.DeepEqual(cfg.Providers[wifiProvider], provider) {
				return p, conflict
			}
			table = "\n[model_providers." + wifiProvider + ".http_headers]\n" + codexClientField + "\n"
		}
	} else if cfg.Provider == wifiProvider || cfg.Providers[wifiProvider] != nil || cfg.Catalog == catalog.path || exists(s.targets["codexSnapshot"][0]) {
		return p, conflict
	}
	var original []catalogModel
	choice := &codexChoice{Provider: wifiProvider}
	keepValid := managed && slices.Contains(models, cfg.Model)
	required := managed && preferred == "" && !keepValid
	if switchDefault || managed {
		before := cfg
		p.edits, original, err = s.originalProfile(&before, managed)
		if err != nil {
			return p, err
		}
		if required {
			choice.Required = true
			choice.Placeholder = "原默认模型已不可用，请选择替代模型"
			choice.EnglishPlaceholder = "The original default model is unavailable. Choose a replacement model"
			p.hint = fmt.Sprintf("原默认模型 %s 已不可用。变更前：供应商 %s、模型 %s；变更后：供应商 %s、模型 <所选模型>。请在上方选择替代模型。使用原供应商请另开 codex -p original。", cfg.Model, wifiProvider, cfg.Model, wifiProvider)
			p.englishHint = fmt.Sprintf("The original default model %s is unavailable. Before: provider %s, model %s. After: provider %s, model <chosen model>. Choose a replacement model above. Run codex -p original to use the original provider.", cfg.Model, wifiProvider, cfg.Model, wifiProvider)
		} else {
			goal := codexSettings{Model: models[0], Provider: wifiProvider, Catalog: catalog.path}
			if preferred != "" {
				goal.Model = preferred
			} else if managed && keepValid {
				goal.Model = cfg.Model
			}
			base.data, err = updateCodexBase(base.old.data, goal, table)
			if err != nil {
				return p, err
			}
			if keepValid || !managed {
				choice.Keep = true
				choice.KeepLabel, choice.EnglishKeepLabel = keepCodexLabel(managed, before.Provider, before.Model)
			}
			if before.Provider == goal.Provider && before.Model == goal.Model {
				p.hint = fmt.Sprintf("普通 codex 默认保持 供应商 %s、模型 %s。使用原供应商请另开 codex -p original，/model 仅切换模型。", goal.Provider, goal.Model)
				p.englishHint = fmt.Sprintf("Codex keeps default provider %s and model %s. Run codex -p original to use your original provider. /model only switches models.", goal.Provider, goal.Model)
			} else {
				p.hint = fmt.Sprintf("普通 codex 默认配置将从 供应商 %s、模型 %s 改为 供应商 %s、模型 %s。使用原供应商请另开 codex -p original，/model 仅切换模型。", before.Provider, before.Model, goal.Provider, goal.Model)
				p.englishHint = fmt.Sprintf("Codex default changes from provider %s, model %s to provider %s, model %s. Run codex -p original to use your original provider. /model only switches models.", before.Provider, before.Model, goal.Provider, goal.Model)
			}
			models = append([]string{goal.Model}, slices.DeleteFunc(slices.Clone(models), func(id string) bool { return id == goal.Model })...)
		}
	} else {
		choice.Keep = true
		choice.KeepLabel, choice.EnglishKeepLabel = keepCodexLabel(false, cfg.Provider, cfg.Model)
		p.hint = "专用启动器 " + launch.path + "；普通 codex 保留原默认配置"
		p.englishHint = "Dedicated launcher " + launch.path + "; the default codex configuration is left unchanged"
	}
	p.codex = choice
	catalog.data, err = s.mergedCatalog(models, original)
	if err != nil {
		return p, err
	}
	makeProfile := func(id string) string {
		return "model = " + tomlString(id) + "\nmodel_catalog_json = " + tomlString(catalog.path) + "\n" + legacyCodex
	}
	chosen := models[0]
	if profile.old.exists {
		var before codexSettings
		prior := strings.ReplaceAll(string(profile.old.data), "\r\n", "\n")
		if toml.Unmarshal(profile.old.data, &before) != nil || !modelID.MatchString(before.Model) {
			return p, conflict
		}
		modelLine := "model = " + tomlString(before.Model) + "\n"
		catalogLine := "model_catalog_json = " + tomlString(catalog.path) + "\n"
		validPrior := prior == modelLine+legacyCodex || prior == modelLine+legacyCodexBase || prior == modelLine+catalogLine+legacyCodex || prior == modelLine+catalogLine+legacyCodexBase
		if !validPrior {
			return p, conflict
		}
		if preferred == "" && slices.Contains(models, before.Model) {
			chosen = before.Model
		}
	}
	profile.data = []byte(makeProfile(chosen))
	p.edits = append(p.edits, catalog, profile, launch)
	if base.data != nil {
		p.edits = append(p.edits, base)
	}
	return p, nil
}

func (s system) offerCodexDefault(lang language, plans []plan, models []string, in *bufio.Reader, out io.Writer) {
	for i, p := range plans {
		required := p.codex != nil && p.codex.Required
		if !required && s.platform != "windows" {
			continue
		}
		if p.name != "Codex" || p.err != nil || slices.ContainsFunc(p.edits, func(e edit) bool { return e.path == s.targets["codexBase"][0] }) {
			continue
		}
		if required {
			fmt.Fprint(out, lang.text("原默认模型已不可用，请输入已授权的替代模型 ID，直接回车取消配置。", "Default model unavailable. Enter an authorized replacement model ID or press Enter to cancel setup. "))
		} else {
			fmt.Fprintln(out, lang.text("如需让普通 codex 默认走路由器，请输入上方授权模型 ID。原模型将合并显示，用 codex -p original 切回原供应商。", "Enter an authorized model ID to use the router by default in Codex. Your original models will remain listed. Run codex -p original to use your original provider."))
			fmt.Fprint(out, lang.text("直接回车保留现有默认配置，仅添加专用启动器。模型 ID ", "Press Enter to keep your current default and add only the dedicated launcher. Model ID "))
		}
		line, err := in.ReadString('\n')
		id := strings.TrimSpace(line)
		if err != nil || id == "" {
			return
		}
		selected, err := s.codexPlan(models, true, id)
		if err != nil {
			fmt.Fprintln(out, lang.text("保留普通 codex 原配置。", "Codex settings were left unchanged."), lang.describe(err))
			return
		}
		plans[i] = selected
		return
	}
}

func (s system) setCodexDefault(lang language, b *batch, in *bufio.Reader, preferred string) error {
	key, err := s.codexEdit("key")
	if err != nil || !key.old.exists || len(key.old.data) == 0 || len(key.old.data) > 2048 {
		return issue("请先运行一键配置，保存个人凭据", "Run one-click setup first to save personal credentials")
	}
	key.data, key.mode = key.old.data, key.old.mode
	fmt.Printf(lang.text("使用本机已保存的个人 Wi-Fi 凭据向 %s 获取模型，只更新 Codex。\n", "Fetching models from %s with your saved Wi-Fi credentials. Only Codex will be updated.\n"), host)
	ids, err := s.fetchModels(string(key.data))
	if err != nil {
		return err
	}
	p, err := s.codexPlan(ids, true, preferred)
	if err != nil {
		return err
	}
	fmt.Println(lang.text("路由器模型", "Router models"), strings.Join(ids, lang.text("、", ", ")))
	return lang.configure(b, []plan{{name: "已保存的个人凭据", providesKey: true, edits: []edit{key}}, p}, in, os.Stdout)
}
