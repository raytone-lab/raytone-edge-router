package main

import "strings"

const raytoneClientHeader = "X-Raytone-Client"

var clientIdentifiers = map[string]string{
	"opencode": "opencode",
	"codex":    "codex",
	"claude":   "claude-code",
	"pi":       "pi",
	"omp":      "omp",
	"openclaw": "openclaw",
}

func ensureClientHeaders(target object, id string) error {
	value, ok := clientIdentifiers[id]
	if !ok {
		return conflict
	}
	raw, exists := target["headers"]
	if !exists {
		target["headers"] = object{raytoneClientHeader: value}
		return nil
	}
	headers, ok := raw.(object)
	if !ok || headers == nil {
		return conflict
	}
	for name := range headers {
		if strings.EqualFold(name, raytoneClientHeader) {
			return nil
		}
	}
	headers[raytoneClientHeader] = value
	return nil
}

func ensureClaudeClientHeader(env object) {
	if existing, exists := env["ANTHROPIC_CUSTOM_HEADERS"]; exists {
		if text, ok := existing.(string); !ok || strings.TrimSpace(text) != "" {
			return
		}
	}
	env["ANTHROPIC_CUSTOM_HEADERS"] = raytoneClientHeader + ": " + clientIdentifiers["claude"]
}
