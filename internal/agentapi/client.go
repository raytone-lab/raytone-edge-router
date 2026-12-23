package agentapi

import (
	"net/http"
	"regexp"
	"strings"
)

const (
	ClientCodex        = "codex"
	ClientClaudeCode   = "claude-code"
	ClientOpencode     = "opencode"
	ClientOMP          = "omp"
	ClientPi           = "pi"
	ClientOpenClaw     = "openclaw"
	ClientMagpie       = "magpie"
	ClientCursor       = "cursor"
	ClientCrush        = "crush"
	ClientContinue     = "continue"
	ClientAider        = "aider"
	ClientGoose        = "goose"
	ClientQwen         = "qwen"
	ClientHermes       = "hermes"
	ClientPlayground   = "playground"
	EndpointChat       = "/v1/chat/completions"
	EndpointResponses  = "/v1/responses"
	EndpointMessages   = "/v1/messages"
	EndpointPlayground = "/playground"
)

var clientIDs = map[string]bool{
	ClientCodex: true, ClientClaudeCode: true, ClientOpencode: true, ClientOMP: true,
	ClientPi: true, ClientOpenClaw: true, ClientMagpie: true, ClientCursor: true,
	ClientCrush: true, ClientContinue: true, ClientAider: true, ClientGoose: true,
	ClientQwen: true, ClientHermes: true, ClientPlayground: true,
}

var uaProducts = map[string]string{
	"codex_exec": ClientCodex, "codex_cli_rs": ClientCodex, "codex_vscode": ClientCodex, "codex-tui": ClientCodex, "codex": ClientCodex,
	"claude-cli": ClientClaudeCode, "claude-code": ClientClaudeCode,
	"opencode": ClientOpencode, "omp": ClientOMP, "pi": ClientPi,
	"openclaw": ClientOpenClaw, "magpie": ClientMagpie,
	"cursor-agent": ClientCursor, "cursor": ClientCursor,
	"crush": ClientCrush, "continue-cli": ClientContinue, "continue": ClientContinue,
	"aider": ClientAider, "goose": ClientGoose,
	"qwen-code": ClientQwen, "qwen": ClientQwen,
	"hermes-agent": ClientHermes, "hermes": ClientHermes,
}

var uaProductPattern = regexp.MustCompile(`(?:^|[\s(,;])([a-zA-Z0-9_-]+)/`)
var clientVersionPattern = regexp.MustCompile(`^[0-9]{1,4}(?:\.[0-9]{1,4}){0,3}(?:-(?:alpha|beta|rc|dev|preview)(?:\.?[0-9]{1,4})?)?(?:\+(?:build\.)?[0-9]{1,6})?$`)

func NormalizeClient(id string) string {
	id = strings.ToLower(id)
	if clientIDs[id] {
		return id
	}
	return ""
}

func NormalizeClientVersion(version string) string {
	if len(version) <= 32 && clientVersionPattern.MatchString(version) {
		return version
	}
	return ""
}

func NormalizeEndpoint(endpoint string) string {
	switch endpoint {
	case EndpointChat, EndpointResponses, EndpointMessages, EndpointPlayground:
		return endpoint
	}
	return ""
}

func CanonicalClientInfo(client, version, endpoint string) (string, string, string) {
	endpoint = NormalizeEndpoint(endpoint)
	if endpoint == EndpointPlayground {
		return ClientPlayground, "", EndpointPlayground
	}
	client = NormalizeClient(client)
	if client == ClientPlayground || client == "" {
		return "", "", endpoint
	}
	return client, NormalizeClientVersion(version), endpoint
}

func identifyUserAgent(values []string) (string, string) {
	if len(values) != 1 || len(values[0]) > 1024 {
		return "", ""
	}
	ua := strings.TrimSpace(values[0])
	product, rest, ok := strings.Cut(ua, "/")
	client := uaProducts[strings.ToLower(product)]
	if !ok || client == "" {
		return "", ""
	}
	for _, match := range uaProductPattern.FindAllStringSubmatch(ua, -1) {
		if match[0] != product+"/" && uaProducts[strings.ToLower(match[1])] != "" {
			return "", ""
		}
	}
	if end := strings.IndexAny(rest, " \t()"); end >= 0 {
		rest = rest[:end]
	}
	return client, NormalizeClientVersion(rest)
}

func IdentifyClient(r *http.Request) (string, string) {
	client, version := identifyUserAgent(r.Header.Values("User-Agent"))
	values := r.Header.Values("X-Raytone-Client")
	if len(values) == 0 {
		return client, version
	}
	if len(values) != 1 || values[0] == ClientPlayground || !clientIDs[values[0]] {
		return "", ""
	}
	if values[0] != client {
		return values[0], ""
	}
	return client, version
}
