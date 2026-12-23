package agentapi

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const PlaygroundMaxPrompt = 2000
const PlaygroundMaxTokens = 512

type PlaygroundUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type PlaygroundReply struct {
	Text  string           `json:"text"`
	Usage *PlaygroundUsage `json:"usage,omitempty"`
}

var playgroundNonTextMarkers = regexp.MustCompile(`(?:^|-)(?:embed(?:ding)?s?|bge|m3e|gte|e5|rerank(?:er)?|dall-?e|gpt-?image|flux|cogview|imagen?|image(?:gen)?|midjourney|sdxl|stable-?diffusion|seedream|kolors|wanx|t2i|i2i|tts|whisper|speech|voice|audio|music(?:gen)?|moderation|asr|stt|transcribe|sensevoice(?:small)?|fun-?asr|cosyvoice|suno|ace-?step|sora|veo|kling|seedance|hailuo|cogvideox?|t2v|i2v|v2v|video|joyai-?echo|vidu|runway|luma|img|ocr|yue|glm-\d+v)(?:\d|-|$)`)

func PlaygroundTextModel(id string) bool {
	name := strings.ToLower(id)
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	var b strings.Builder
	separated := true
	for _, r := range name {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			separated = false
		} else if !separated {
			b.WriteByte('-')
			separated = true
		}
	}
	trimmed := strings.TrimRight(b.String(), "-")
	return trimmed != "" && !playgroundNonTextMarkers.MatchString(trimmed)
}

func playgroundContextFailure(ctx context.Context) (int, string) {
	if ctx.Err() == nil {
		return 0, ""
	}
	if ctx.Err() == context.DeadlineExceeded {
		return http.StatusGatewayTimeout, "request_timeout"
	}
	return http.StatusServiceUnavailable, "gateway_unavailable"
}

func (h *Handler) Playground(ctx context.Context, st Station, model, prompt string) (PlaygroundReply, int, string) {
	st.Client, st.ClientVersion, st.Endpoint = ClientPlayground, "", EndpointPlayground
	if strings.TrimSpace(model) == "" || len(model) > 256 || strings.TrimSpace(prompt) == "" || !utf8.ValidString(prompt) || utf8.RuneCountInString(prompt) > PlaygroundMaxPrompt {
		return PlaygroundReply{}, http.StatusBadRequest, "invalid_request"
	}
	if status, code := playgroundContextFailure(ctx); status != 0 {
		return PlaygroundReply{}, status, code
	}
	address := st.Identity.Address.Unmap()
	if !st.Active || st.Account == "" || st.CredentialVersion == "" || st.Device == "" || st.Identity.Session == "" || !address.IsPrivate() {
		return PlaygroundReply{}, http.StatusForbidden, "wifi_binding_required"
	}
	if !st.Enabled || st.GatewayKey == "" || len(st.Models) == 0 {
		return PlaygroundReply{}, http.StatusForbidden, "model_forbidden"
	}
	if h.Reserve == nil {
		return PlaygroundReply{}, http.StatusServiceUnavailable, "ledger_unavailable"
	}
	slot := h.trySlot()
	if slot == nil {
		return PlaygroundReply{}, http.StatusTooManyRequests, "edge_busy"
	}
	defer slot.release()
	if !slot.bind(st.Binding) {
		return PlaygroundReply{}, http.StatusTooManyRequests, "device_busy"
	}
	raw, err := json.Marshal(map[string]any{
		"model":      model,
		"messages":   []map[string]string{{"role": "user", "content": prompt}},
		"max_tokens": PlaygroundMaxTokens,
		"stream":     false,
	})
	if err != nil {
		return PlaygroundReply{}, http.StatusBadRequest, "invalid_request"
	}
	chat := payload(raw)
	if chat == nil || chat.stream || chat.output != PlaygroundMaxTokens {
		return PlaygroundReply{}, http.StatusBadRequest, "invalid_request"
	}
	timeout := max(streamIdle, 30*time.Minute*time.Duration(chat.output)/maxOutputTokens)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	route := Routes(st.Models)[chat.model]
	if route == "" {
		return PlaygroundReply{}, http.StatusForbidden, "model_forbidden"
	}
	if !PlaygroundTextModel(chat.model) {
		return PlaygroundReply{}, http.StatusForbidden, "model_forbidden"
	}
	if strings.HasPrefix(route, "auto/") {
		catalog, err := h.list(ctx, st.GatewayKey, st.Identity)
		if err != nil {
			return PlaygroundReply{}, http.StatusServiceUnavailable, "gateway_unavailable"
		}
		if catalog.StatusCode != http.StatusOK {
			catalog.Body.Close()
			return PlaygroundReply{}, http.StatusServiceUnavailable, "gateway_unavailable"
		}
		ids := readModels(catalog.Body)
		catalog.Body.Close()
		if ids == nil {
			return PlaygroundReply{}, http.StatusBadGateway, "upstream_error"
		}
		if _, allowed := ids[route]; !allowed {
			return PlaygroundReply{}, http.StatusForbidden, "model_forbidden"
		}
	}
	chat.fields["model"], _ = json.Marshal(route)
	body, err := json.Marshal(chat.fields)
	if err != nil {
		return PlaygroundReply{}, http.StatusBadRequest, "invalid_request"
	}
	if status, code := playgroundContextFailure(ctx); status != 0 {
		return PlaygroundReply{}, status, code
	}
	id, status := h.Reserve(ctx, st, route, body)
	if status != 0 {
		reason := map[int]string{403: "policy_changed", 429: "daily_budget", 503: "ledger_unavailable"}[status]
		if reason == "" {
			reason = "gateway_unavailable"
		}
		return PlaygroundReply{}, status, reason
	}
	if strings.TrimSpace(id) == "" {
		return PlaygroundReply{}, http.StatusServiceUnavailable, "ledger_unavailable"
	}
	st.Identity.Session = id
	if status, code := playgroundContextFailure(ctx); status != 0 {
		if h.PlaygroundRelease != nil {
			h.PlaygroundRelease(id)
		}
		return PlaygroundReply{}, status, code
	}
	resp, err := h.chat(ctx, st.GatewayKey, st.Identity, body)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return PlaygroundReply{}, http.StatusGatewayTimeout, "request_timeout"
		}
		return PlaygroundReply{}, http.StatusServiceUnavailable, "gateway_unavailable"
	}
	defer resp.Body.Close()
	if h.RateLimited != nil && resp.StatusCode == http.StatusTooManyRequests {
		h.RateLimited(st.Identity.Session)
	}
	if resp.StatusCode != http.StatusOK {
		switch {
		case resp.StatusCode == http.StatusTooManyRequests:
			return PlaygroundReply{}, http.StatusTooManyRequests, "rate_limited"
		case resp.StatusCode >= 500:
			return PlaygroundReply{}, http.StatusServiceUnavailable, "upstream_unavailable"
		default:
			return PlaygroundReply{}, http.StatusBadGateway, "upstream_error"
		}
	}
	reply, _, err := readChatResponse(resp.Body, slot.chargeConversion)
	if err == errBodyCapacity {
		return PlaygroundReply{}, http.StatusServiceUnavailable, "gateway_unavailable"
	}
	if err != nil {
		return PlaygroundReply{}, http.StatusBadGateway, "upstream_error"
	}
	_, text, _, ok := firstChoice(reply)
	if !ok || strings.TrimSpace(text) == "" {
		return PlaygroundReply{}, http.StatusBadGateway, "upstream_error"
	}
	result := PlaygroundReply{Text: text}
	if reply.Usage != nil {
		promptTokens := max(0, reply.Usage.PromptTokens)
		completionTokens := max(0, reply.Usage.CompletionTokens)
		total := max(0, reply.Usage.TotalTokens)
		if total == 0 && (promptTokens > 0 || completionTokens > 0) {
			const maxInt = int(^uint(0) >> 1)
			if promptTokens > maxInt-completionTokens {
				total = maxInt
			} else {
				total = promptTokens + completionTokens
			}
		}
		result.Usage = &PlaygroundUsage{PromptTokens: promptTokens, CompletionTokens: completionTokens, TotalTokens: total}
	}
	return result, http.StatusOK, ""
}
