package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

func mergeClaude(cfg object, models []string) error {
	env, err := section(cfg, "env")
	if err != nil {
		return err
	}
	if v := env["ANTHROPIC_BASE_URL"]; v != nil && v != "" && !sameURL(v, rootURL) {
		return conflict
	}
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"} {
		switch env[k] {
		case nil, "", false, "0", "false":
		default:
			return conflict
		}
	}
	for _, k := range []string{"apiKeyHelper", "awsAuthRefresh", "awsCredentialExport"} {
		if cfg[k] != nil && cfg[k] != "" {
			return conflict
		}
	}
	env["ANTHROPIC_BASE_URL"] = rootURL
	ensureClaudeClientHeader(env)
	chosen := models[0]
	for _, k := range []string{"ANTHROPIC_MODEL", "ANTHROPIC_SMALL_FAST_MODEL"} {
		if v, ok := env[k].(string); ok && slices.Contains(models, strings.TrimSpace(v)) {
			chosen = strings.TrimSpace(v)
		}
		env[k] = chosen
	}
	return nil
}

const codexClientField = "\"X-Raytone-Client\" = \"codex\""
const codexProviderHeader = "http_headers = { " + codexClientField + " }\n"

const legacyCodexBase = `model_provider = "raytone-edge"

[model_providers.raytone-edge]
name = "Raytone Edge Router"
base_url = "` + baseURL + `"
wire_api = "responses"
env_key = "RAYTONE_API_KEY"
supports_websockets = false
`

const legacyCodex = legacyCodexBase + codexProviderHeader

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }

func (s system) prepareLauncher(id, model string, values object) (edit, error) {
	path := s.launcher(id)
	old, err := inspect(path)
	if err != nil {
		return edit{}, err
	}
	if old.exists && (!strings.Contains(string(old.data), "RAYTONE_KEY") || !strings.Contains(string(old.data), "api-key")) {
		return edit{}, conflict
	}

	env := [][2]string{{"OPENAI_BASE_URL", baseURL}, {"OPENAI_API_BASE", baseURL}}
	token := "OPENAI_API_KEY"
	command := []string{id}
	switch id {
	case "codex":
		env = [][2]string{{"CODEX_HOME", s.codex}}
		token = "RAYTONE_API_KEY"
		command = append(command, "--profile", "raytone-edge")
	case "claude":
		env = [][2]string{{"CLAUDE_CONFIG_DIR", filepath.Dir(s.targets["claude"][0])}, {"ANTHROPIC_API_KEY", ""}, {"CLAUDE_CODE_USE_BEDROCK", ""}, {"CLAUDE_CODE_USE_VERTEX", ""}, {"CLAUDE_CODE_USE_FOUNDRY", ""}, {"ANTHROPIC_BASE_URL", rootURL}, {"ANTHROPIC_MODEL", values["ANTHROPIC_MODEL"].(string)}, {"ANTHROPIC_SMALL_FAST_MODEL", values["ANTHROPIC_SMALL_FAST_MODEL"].(string)}}
		token = "ANTHROPIC_AUTH_TOKEN"
	case "aider":
		command = append(command, "--model", "openai/"+model, "--openai-api-base", baseURL)
	case "goose":
		env = append(env, [2]string{"GOOSE_PROVIDER", "openai"}, [2]string{"OPENAI_HOST", rootURL}, [2]string{"GOOSE_MODEL", model})
	case "qwen", "hermes":
		env = append(env, [2]string{"OPENAI_MODEL", model})
		if id == "hermes" {
			env = append(env, [2]string{"CUSTOM_BASE_URL", baseURL}, [2]string{"HERMES_MODEL", model})
			command = append(command, "--provider", "custom", "--model", model)
		}
	default:
		return edit{}, issue("不支持的启动器", "Unsupported launcher")
	}
	var b strings.Builder
	if s.platform == "windows" {
		b.WriteString("@echo off\r\nsetlocal DisableDelayedExpansion\r\nset \"RAYTONE_KEY=\"\r\nset /p \"RAYTONE_KEY=\" < \"%~dp0..\\api-key\"\r\nif not defined RAYTONE_KEY exit /b 1\r\n")
		for _, pair := range env {
			if strings.ContainsAny(pair[1], "\"\r\n") {
				return edit{}, issue("路径含无效字符", "Path contains invalid characters")
			}
			fmt.Fprintf(&b, "set \"%s=%s\"\r\n", pair[0], strings.ReplaceAll(pair[1], "%", "%%"))
		}
		fmt.Fprintf(&b, "setlocal EnableDelayedExpansion\r\nset \"%s=!RAYTONE_KEY!\"\r\nsetlocal DisableDelayedExpansion\r\n%s %%*\r\n", token, strings.Join(command, " "))
	} else {
		fmt.Fprintf(&b, "#!/bin/sh\nset -eu\nRAYTONE_KEY=\"$(cat %s)\"\n", shellQuote(s.targets["key"][0]))
		for _, pair := range env {
			if pair[1] == "" {
				fmt.Fprintln(&b, "unset "+pair[0])
			} else {
				fmt.Fprintf(&b, "export %s=%s\n", pair[0], shellQuote(pair[1]))
			}
		}
		fmt.Fprintf(&b, "export %s=\"$RAYTONE_KEY\"\nexec", token)
		for _, arg := range command {
			b.WriteString(" " + shellQuote(arg))
		}
		b.WriteString(" \"$@\"\n")
	}
	return edit{path, old, []byte(b.String()), 0700}, nil
}
