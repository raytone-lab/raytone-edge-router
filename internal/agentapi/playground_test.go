package agentapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

func playgroundTestStation() Station {
	return Station{
		Binding:    Binding{Account: "W-test", CredentialVersion: "key-1", Device: "device-1"},
		Identity:   gateway.Identity{Address: netip.MustParseAddr("192.168.8.10"), Session: "session-1"},
		Active:     true,
		Enabled:    true,
		GatewayKey: "internal-key",
		Models:     map[string]bool{"p/model": true},
	}
}

func playgroundHandlerFor(st Station) *Handler {
	h := NewProbe(func(context.Context, netip.Addr, Digest) (Station, Grant) {
		return st, Grant{Binding: st.Binding, Expires: time.Now().Add(time.Hour)}
	})
	h.Reserve = func(context.Context, Station, string, json.RawMessage) (string, int) {
		return "rq-default", 0
	}
	return h
}

func TestPlaygroundSingleTurnUsesChatPipeline(t *testing.T) {
	st := playgroundTestStation()
	h := playgroundHandlerFor(st)
	var reservedModel, reservedBody string
	var forwarded map[string]any
	var chatKey string
	var chatIdentity gateway.Identity
	rateLimited := 0
	h.Reserve = func(_ context.Context, s Station, model string, body json.RawMessage) (string, int) {
		if s.Identity.Session != "session-1" {
			t.Fatal("reservation lost the station session")
		}
		reservedModel, reservedBody = model, string(body)
		return "reserved-1", 0
	}
	h.RateLimited = func(id string) {
		if id == "reserved-1" {
			rateLimited++
		}
	}
	h.chat = func(ctx context.Context, key string, who gateway.Identity, body json.RawMessage) (*http.Response, error) {
		chatKey, chatIdentity = key, who
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 2*time.Minute+time.Second || time.Until(deadline) <= 0 {
			t.Fatal("missing bounded generation deadline")
		}
		if json.Unmarshal(body, &forwarded) != nil {
			t.Fatal("invalid forwarded payload")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"upstream-secret-id","model":"p/model","created":1,"choices":[{"index":0,"message":{"role":"assistant","content":"天空散射蓝光"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":7,"total_tokens":19}}`))}, nil
	}
	reply, status, code := h.Playground(context.Background(), st, "model", "用一句话解释")
	if status != http.StatusOK || code != "" || reply.Text != "天空散射蓝光" {
		t.Fatalf("unexpected reply: %d %s %+v", status, code, reply)
	}
	if reply.Usage == nil || *reply.Usage != (PlaygroundUsage{PromptTokens: 12, CompletionTokens: 7, TotalTokens: 19}) {
		t.Fatalf("unexpected usage: %+v", reply.Usage)
	}
	if reservedModel != "p/model" || !strings.Contains(reservedBody, `"max_tokens":512`) || !strings.Contains(reservedBody, `"stream":false`) {
		t.Fatalf("reservation payload: %s %s", reservedModel, reservedBody)
	}
	if chatKey != "internal-key" || chatIdentity.Address.String() != "192.168.8.10" || chatIdentity.Session != "reserved-1" {
		t.Fatalf("gateway identity: %s %+v", chatKey, chatIdentity)
	}
	if len(forwarded) != 4 || forwarded["model"] != "p/model" || forwarded["max_tokens"] != float64(512) || forwarded["stream"] != false {
		t.Fatalf("forwarded fields: %v", forwarded)
	}
	messages, ok := forwarded["messages"].([]any)
	if !ok || len(messages) != 1 {
		t.Fatalf("messages: %v", forwarded["messages"])
	}
	message := messages[0].(map[string]any)
	if message["role"] != "user" || message["content"] != "用一句话解释" {
		t.Fatalf("message: %v", message)
	}
	encoded, _ := json.Marshal(reply)
	if strings.Contains(string(encoded), "upstream-secret-id") || strings.Contains(string(encoded), "p/model") {
		t.Fatal("upstream metadata leaked")
	}
	if rateLimited != 0 {
		t.Fatal("unexpected rate limit cleanup")
	}
}

func TestPlaygroundInputAndAuthorizationProperties(t *testing.T) {
	long := strings.Repeat("天", PlaygroundMaxPrompt)
	cases := []struct {
		name, model, prompt string
		mutate              func(*Station)
		status              int
		code                string
	}{
		{"empty-model", "", "问题", nil, 400, "invalid_request"},
		{"space-model", "  ", "问题", nil, 400, "invalid_request"},
		{"long-model", strings.Repeat("m", 257), "问题", nil, 400, "invalid_request"},
		{"empty-prompt", "model", "", nil, 400, "invalid_request"},
		{"space-prompt", "model", " \n\t", nil, 400, "invalid_request"},
		{"long-prompt", "model", long + "天", nil, 400, "invalid_request"},
		{"inactive", "model", "问题", func(st *Station) { st.Active = false }, 403, "wifi_binding_required"},
		{"no-account", "model", "问题", func(st *Station) { st.Account = "" }, 403, "wifi_binding_required"},
		{"no-credential", "model", "问题", func(st *Station) { st.CredentialVersion = "" }, 403, "wifi_binding_required"},
		{"no-device", "model", "问题", func(st *Station) { st.Device = "" }, 403, "wifi_binding_required"},
		{"no-session", "model", "问题", func(st *Station) { st.Identity.Session = "" }, 403, "wifi_binding_required"},
		{"invalid-address", "model", "问题", func(st *Station) { st.Identity.Address = netip.Addr{} }, 403, "wifi_binding_required"},
		{"public-address", "model", "问题", func(st *Station) { st.Identity.Address = netip.MustParseAddr("8.8.8.8") }, 403, "wifi_binding_required"},
		{"loopback-address", "model", "问题", func(st *Station) { st.Identity.Address = netip.MustParseAddr("127.0.0.1") }, 403, "wifi_binding_required"},
		{"disabled", "model", "问题", func(st *Station) { st.Enabled = false }, 403, "model_forbidden"},
		{"no-key", "model", "问题", func(st *Station) { st.GatewayKey = "" }, 403, "model_forbidden"},
		{"no-models", "model", "问题", func(st *Station) { st.Models = nil }, 403, "model_forbidden"},
		{"unknown-model", "other", "问题", nil, 403, "model_forbidden"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := playgroundTestStation()
			if tc.mutate != nil {
				tc.mutate(&st)
			}
			h := playgroundHandlerFor(st)
			used := false
			h.Reserve = func(context.Context, Station, string, json.RawMessage) (string, int) {
				used = true
				return "", 0
			}
			h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
				used = true
				return nil, nil
			}
			reply, status, code := h.Playground(context.Background(), st, tc.model, tc.prompt)
			if status != tc.status || code != tc.code || reply.Text != "" || reply.Usage != nil {
				t.Fatalf("got %d %s %+v", status, code, reply)
			}
			if used {
				t.Fatal("rejected request reached reservation or gateway")
			}
		})
	}
	st := playgroundTestStation()
	h := playgroundHandlerFor(st)
	h.chat = func(_ context.Context, _ string, _ gateway.Identity, body json.RawMessage) (*http.Response, error) {
		var request struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if json.Unmarshal(body, &request) != nil || len(request.Messages) != 1 || request.Messages[0].Content != long {
			t.Fatal("prompt was altered or truncated")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"}}]}`))}, nil
	}
	reply, status, code := h.Playground(context.Background(), st, "model", long)
	if status != http.StatusOK || code != "" || reply.Text != "ok" || reply.Usage != nil {
		t.Fatalf("boundary prompt rejected: %d %s %+v", status, code, reply)
	}
}

func TestPlaygroundRouteSelectionAndGatewayFailures(t *testing.T) {
	st := playgroundTestStation()
	st.Models = map[string]bool{"a/m": true, "b/m": true}
	h := playgroundHandlerFor(st)
	listCalls := 0
	listReply := func(status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	h.list = func(_ context.Context, key string, who gateway.Identity) (*http.Response, error) {
		listCalls++
		if key != "internal-key" || who.Session != "session-1" {
			t.Fatal("wrong catalog identity")
		}
		return listReply(http.StatusOK, `{"data":[{"id":"auto/m"}]}`)
	}
	var reserved, forwarded string
	h.Reserve = func(_ context.Context, _ Station, model string, _ json.RawMessage) (string, int) {
		reserved = model
		return "r1", 0
	}
	h.chat = func(_ context.Context, _ string, _ gateway.Identity, body json.RawMessage) (*http.Response, error) {
		var request struct {
			Model string `json:"model"`
		}
		if json.Unmarshal(body, &request) != nil {
			t.Fatal("invalid body")
		}
		forwarded = request.Model
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"}}]}`))}, nil
	}
	if reply, status, code := h.Playground(context.Background(), st, "m", "问题"); status != 200 || code != "" || reply.Text != "ok" || reserved != "auto/m" || forwarded != "auto/m" || listCalls != 1 {
		t.Fatalf("auto route failed: %d %s %+v %s %s %d", status, code, reply, reserved, forwarded, listCalls)
	}
	noReserve := func() {
		reserved, forwarded = "", ""
	}
	for _, tc := range []struct {
		name   string
		list   func(context.Context, string, gateway.Identity) (*http.Response, error)
		status int
		code   string
	}{
		{"missing-group", func(context.Context, string, gateway.Identity) (*http.Response, error) {
			return listReply(http.StatusOK, `{"data":[{"id":"other"}]}`)
		}, 403, "model_forbidden"},
		{"invalid-catalog", func(context.Context, string, gateway.Identity) (*http.Response, error) {
			return listReply(http.StatusOK, `not-json`)
		}, 502, "upstream_error"},
		{"catalog-error", func(context.Context, string, gateway.Identity) (*http.Response, error) {
			return listReply(http.StatusInternalServerError, `{"error":"secret"}`)
		}, 503, "gateway_unavailable"},
		{"catalog-transport", func(context.Context, string, gateway.Identity) (*http.Response, error) {
			return nil, io.ErrUnexpectedEOF
		}, 503, "gateway_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			noReserve()
			h.list = tc.list
			reply, status, code := h.Playground(context.Background(), st, "m", "问题")
			if status != tc.status || code != tc.code || reply.Text != "" || reserved != "" || forwarded != "" {
				t.Fatalf("got %d %s %+v %s", status, code, reply, reserved)
			}
		})
	}
	st2 := playgroundTestStation()
	h.list = func(context.Context, string, gateway.Identity) (*http.Response, error) {
		t.Fatal("single route should not list the catalog")
		return nil, nil
	}
	h2 := playgroundHandlerFor(st2)
	h2.Reserve = h.Reserve
	h2.chat = h.chat
	if _, status, _ := h2.Playground(context.Background(), st2, "model", "问题"); status != 200 {
		t.Fatal("single route should resolve directly")
	}
}

func TestPlaygroundReservationErrorsAndRateLimitCleanup(t *testing.T) {
	st := playgroundTestStation()
	for _, tc := range []struct {
		status int
		code   string
	}{
		{403, "policy_changed"},
		{429, "daily_budget"},
		{503, "ledger_unavailable"},
		{418, "gateway_unavailable"},
	} {
		h := playgroundHandlerFor(st)
		h.Reserve = func(context.Context, Station, string, json.RawMessage) (string, int) {
			return "", tc.status
		}
		h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
			t.Fatal("chat called after rejected reservation")
			return nil, nil
		}
		reply, status, code := h.Playground(context.Background(), st, "model", "问题")
		if status != tc.status || code != tc.code || reply.Text != "" {
			t.Fatalf("reservation %d: got %d %s %+v", tc.status, status, code, reply)
		}
	}
	h := playgroundHandlerFor(st)
	h.Reserve = func(context.Context, Station, string, json.RawMessage) (string, int) { return "rq-1", 0 }
	var limited []string
	h.RateLimited = func(id string) { limited = append(limited, id) }
	for _, tc := range []struct {
		name, body string
		upstream   int
		status     int
		code       string
		usage      bool
	}{
		{"rate-limited", `{"error":{"message":"secret upstream detail"}}`, 429, 429, "rate_limited", false},
		{"server-error", `secret upstream detail`, 503, 503, "upstream_unavailable", false},
		{"client-error", `secret upstream detail`, 401, 502, "upstream_error", false},
		{"invalid-body", `secret upstream detail`, 200, 502, "upstream_error", false},
		{"error-envelope", `{"error":{"message":"secret upstream detail"}}`, 200, 502, "upstream_error", false},
		{"no-choices", `{"choices":[]}`, 200, 502, "upstream_error", false},
		{"negative-usage", `{"choices":[{"index":0,"message":{"content":"ok"}}],"usage":{"prompt_tokens":-5,"completion_tokens":4,"total_tokens":0}}`, 200, 200, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			limited = nil
			h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
				return &http.Response{StatusCode: tc.upstream, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			}
			reply, status, code := h.Playground(context.Background(), st, "model", "问题")
			if status != tc.status || code != tc.code {
				t.Fatalf("got %d %s %+v", status, code, reply)
			}
			encoded, _ := json.Marshal(reply)
			if strings.Contains(string(encoded), "secret") || strings.Contains(code, "secret") {
				t.Fatal("upstream detail leaked")
			}
			if tc.usage {
				if reply.Usage == nil || *reply.Usage != (PlaygroundUsage{PromptTokens: 0, CompletionTokens: 4, TotalTokens: 4}) {
					t.Fatalf("bad usage: %+v", reply.Usage)
				}
			} else if reply.Usage != nil {
				t.Fatal("unexpected usage")
			}
			if tc.upstream == 429 {
				if len(limited) != 1 || limited[0] != "rq-1" {
					t.Fatalf("rate limit cleanup: %v", limited)
				}
			} else if len(limited) != 0 {
				t.Fatalf("unexpected cleanup: %v", limited)
			}
		})
	}
}

func TestPlaygroundSharesConcurrencySlots(t *testing.T) {
	st := playgroundTestStation()
	h := playgroundHandlerFor(st)
	chatCalls := 0
	h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
		chatCalls++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"choices":[{"index":0,"message":{"content":"ok"}}]}`))}, nil
	}
	for range MaxConcurrent {
		h.slots <- struct{}{}
	}
	reply, status, code := h.Playground(context.Background(), st, "model", "问题")
	if status != 429 || code != "edge_busy" || reply.Text != "" || chatCalls != 0 {
		t.Fatalf("busy handler accepted: %d %s %+v", status, code, reply)
	}
	<-h.slots
	if _, status, code := h.Playground(context.Background(), st, "model", "问题"); status != 200 || code != "" || chatCalls != 1 || len(h.slots) != MaxConcurrent-1 {
		t.Fatalf("freed slot not reusable: %d %s %d", status, code, len(h.slots))
	}
	for range MaxConcurrent - 1 {
		<-h.slots
	}
	if len(h.slots) != 0 {
		t.Fatal("slot leaked")
	}
}

func TestPlaygroundContextCancellation(t *testing.T) {
	st := playgroundTestStation()
	h := playgroundHandlerFor(st)
	h.chat = func(ctx context.Context, _ string, _ gateway.Identity, _ json.RawMessage) (*http.Response, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reply, status, code := h.Playground(ctx, st, "model", "问题")
	if status == http.StatusOK || code == "" || reply.Text != "" {
		t.Fatalf("canceled request reported success: %d %s %+v", status, code, reply)
	}
	if len(h.slots) != 0 {
		t.Fatal("slot leaked after cancellation")
	}
}

func TestPlaygroundRejectsNonTextModels(t *testing.T) {
	bases := []string{
		"text-embedding-3-small",
		"embedding",
		"text-embedding-ada-002",
		"reranker-v2",
		"bge-rerank-large",
		"gpt-image-1",
		"imagen-3",
		"image-generation",
		"dall-e-3",
		"dalle-2",
		"flux-1.1-pro",
		"cogview-4",
		"whisper-1",
		"whisper-large-v3",
		"tts-1",
		"gpt-4o-mini-tts",
		"text-to-speech",
		"sora",
		"video-gen",
		"veo-3",
		"stable-diffusion-xl",
		"gpt-4o-audio-preview",
		"musicgen",
		"text-moderation-latest",
		"qwen3-asr",
		"yue2-3b",
		"ace-step-v15",
		"joyai-echo",
		"wan2.2-i2v",
		"wanx-t2i",
		"bge-m3",
		"img2img",
		"ocr-model",
		"sensevoice-small",
		"glm-4v",
	}
	for _, base := range bases {
		for _, id := range []string{base, "openai/" + base, strings.ToUpper(base), "Org/" + strings.ToUpper(base)} {
			t.Run(id, func(t *testing.T) {
				st := playgroundTestStation()
				st.Models = map[string]bool{"p/" + id: true}
				h := playgroundHandlerFor(st)
				called := false
				h.Reserve = func(context.Context, Station, string, json.RawMessage) (string, int) {
					called = true
					return "", 0
				}
				h.list = func(context.Context, string, gateway.Identity) (*http.Response, error) {
					called = true
					return nil, nil
				}
				h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
					called = true
					return nil, nil
				}
				reply, status, code := h.Playground(context.Background(), st, id, "问题")
				if status != http.StatusForbidden || code != "model_forbidden" || reply.Text != "" || reply.Usage != nil || called || len(h.slots) != 0 {
					t.Fatalf("got %d %s %+v called=%v", status, code, reply, called)
				}
			})
		}
	}
	t.Run("auto-route-before-catalog", func(t *testing.T) {
		st := playgroundTestStation()
		st.Models = map[string]bool{"a/gpt-image-1": true, "b/gpt-image-1": true}
		h := playgroundHandlerFor(st)
		h.list = func(context.Context, string, gateway.Identity) (*http.Response, error) {
			t.Fatal("catalog called for forbidden model")
			return nil, nil
		}
		h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
			t.Fatal("chat called for forbidden model")
			return nil, nil
		}
		reply, status, code := h.Playground(context.Background(), st, "gpt-image-1", "问题")
		if status != http.StatusForbidden || code != "model_forbidden" || reply.Text != "" {
			t.Fatalf("got %d %s %+v", status, code, reply)
		}
	})
	t.Run("route-alias", func(t *testing.T) {
		for _, provider := range []string{"image", "gpt-image-1", "sora", "openai"} {
			t.Run(provider, func(t *testing.T) {
				st := playgroundTestStation()
				route := provider + "/alias"
				st.Models = map[string]bool{route: true}
				h := playgroundHandlerFor(st)
				reserved, forwarded := "", ""
				h.Reserve = func(_ context.Context, _ Station, model string, _ json.RawMessage) (string, int) {
					reserved = model
					return "rq-1", 0
				}
				h.chat = func(_ context.Context, _ string, who gateway.Identity, body json.RawMessage) (*http.Response, error) {
					var request struct {
						Model string `json:"model"`
					}
					if json.Unmarshal(body, &request) != nil || request.Model != route || who.Session != "rq-1" {
						t.Fatalf("unexpected forward: %s %+v", body, who)
					}
					forwarded = request.Model
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"choices":[{"index":0,"message":{"content":"ok"}}]}`))}, nil
				}
				reply, status, code := h.Playground(context.Background(), st, "alias", "问题")
				if status != http.StatusOK || code != "" || reply.Text != "ok" || reserved != route || forwarded != route || len(h.slots) != 0 {
					t.Fatalf("got %d %s %+v reserved=%q forwarded=%q", status, code, reply, reserved, forwarded)
				}
			})
		}
	})
}

func TestPlaygroundAllowsTextModelVariants(t *testing.T) {
	bases := []string{
		"gpt-4o",
		"gpt-4o-mini",
		"gpt-4-vision-preview",
		"openai/gpt-4.1",
		"qwen2.5-vl-72b-instruct",
		"llava-1.6",
		"gemini-2.0-flash",
		"claude-3-5-sonnet",
		"deepseek-chat",
		"meta/llama-3.3-70b-instruct",
		"mistral-large",
		"text-davinci-003",
		"o1-preview",
		"command-r-plus",
		"qwen-vl",
		"glm-vision",
		"glm-4.5-vision",
		"image/gpt-4o",
		"audio/deepseek-chat",
		"sora-gateway/qwen3-chat",
		"bgemini-chat",
		"aggregate-chat",
	}
	for _, base := range bases {
		for _, id := range []string{base, strings.ToUpper(base)} {
			t.Run(id, func(t *testing.T) {
				st := playgroundTestStation()
				route := "p/" + id
				st.Models = map[string]bool{route: true}
				h := playgroundHandlerFor(st)
				h.list = func(context.Context, string, gateway.Identity) (*http.Response, error) {
					t.Fatal("catalog called for direct text route")
					return nil, nil
				}
				reserved, forwarded := 0, 0
				h.Reserve = func(_ context.Context, _ Station, got string, body json.RawMessage) (string, int) {
					reserved++
					if got != route || !strings.Contains(string(body), `"model":`) {
						t.Fatalf("unexpected reservation: %q %s", got, body)
					}
					return "rq-1", 0
				}
				h.chat = func(_ context.Context, _ string, who gateway.Identity, body json.RawMessage) (*http.Response, error) {
					forwarded++
					var request struct {
						Model string `json:"model"`
					}
					if json.Unmarshal(body, &request) != nil || request.Model != route || who.Session != "rq-1" {
						t.Fatalf("unexpected forward: %s %+v", body, who)
					}
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"choices":[{"index":0,"message":{"content":"ok"}}]}`))}, nil
				}
				reply, status, code := h.Playground(context.Background(), st, id, "问题")
				if status != http.StatusOK || code != "" || reply.Text != "ok" || reply.Usage != nil || reserved != 1 || forwarded != 1 || len(h.slots) != 0 {
					t.Fatalf("got %d %s %+v reserved=%d forwarded=%d", status, code, reply, reserved, forwarded)
				}
			})
		}
	}
}

func TestPlaygroundRejectsBlankAndUnusableUpstreamText(t *testing.T) {
	cases := []struct {
		name, body string
	}{
		{"empty", `{"id":"secret-id","model":"p/model","choices":[{"index":0,"message":{"content":""}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`},
		{"whitespace", `{"id":"secret-id","model":"p/model","choices":[{"index":0,"message":{"content":" \n\t "}}]}`},
		{"null", `{"id":"secret-id","model":"p/model","choices":[{"index":0,"message":{"content":null}}]}`},
		{"missing", `{"id":"secret-id","model":"p/model","choices":[{"index":0,"message":{"role":"assistant"}}]}`},
		{"empty-parts", `{"choices":[{"index":0,"message":{"content":[]}}]}`},
		{"unusable-parts", `{"choices":[{"index":0,"message":{"content":[{"type":"image_url","image_url":{"url":"secret"}}]}}]}`},
		{"tool-only", `{"choices":[{"index":0,"message":{"content":null,"tool_calls":[{"id":"secret-call","type":"function","function":{"name":"secret","arguments":"{}"}}]}}]}`},
		{"tool-empty", `{"choices":[{"index":0,"message":{"content":"  ","tool_calls":[{"id":"secret-call","type":"function","function":{"name":"secret","arguments":"{}"}}]}}]}`},
	}
	st := playgroundTestStation()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := playgroundHandlerFor(st)
			h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			}
			reply, status, code := h.Playground(context.Background(), st, "model", "问题")
			if status != http.StatusBadGateway || code != "upstream_error" || reply.Text != "" || reply.Usage != nil {
				t.Fatalf("got %d %s %+v", status, code, reply)
			}
			encoded, _ := json.Marshal(reply)
			if strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "p/model") {
				t.Fatal("upstream metadata leaked")
			}
		})
	}
}

func TestPlaygroundUsageFallbackDoesNotOverflow(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	bodies := []string{
		`{"choices":[{"index":0,"message":{"content":"ok"}}],"usage":{"prompt_tokens":` + strconv.Itoa(maxInt) + `,"completion_tokens":` + strconv.Itoa(maxInt) + `,"total_tokens":0}}`,
		`{"choices":[{"index":0,"message":{"content":"ok"}}],"usage":{"prompt_tokens":` + strconv.Itoa(maxInt) + `,"completion_tokens":1,"total_tokens":-1}}`,
	}
	st := playgroundTestStation()
	for _, body := range bodies {
		h := playgroundHandlerFor(st)
		h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		}
		reply, status, code := h.Playground(context.Background(), st, "model", "问题")
		if status != http.StatusOK || code != "" || reply.Usage == nil || reply.Usage.TotalTokens != maxInt || reply.Usage.TotalTokens < 0 {
			t.Fatalf("got %d %s %+v", status, code, reply)
		}
	}
}

func TestPlaygroundFailsClosedWithoutUsableReservation(t *testing.T) {
	st := playgroundTestStation()
	for _, tc := range []struct {
		name    string
		reserve Meter
	}{
		{"absent", nil},
		{"empty-id", func(context.Context, Station, string, json.RawMessage) (string, int) { return "", 0 }},
		{"blank-id", func(context.Context, Station, string, json.RawMessage) (string, int) { return " \n\t", 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := playgroundHandlerFor(st)
			h.Reserve = tc.reserve
			h.list = func(context.Context, string, gateway.Identity) (*http.Response, error) {
				t.Fatal("catalog called without usable reservation")
				return nil, nil
			}
			h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
				t.Fatal("chat called without usable reservation")
				return nil, nil
			}
			reply, status, code := h.Playground(context.Background(), st, "model", "问题")
			if status != http.StatusServiceUnavailable || code != "ledger_unavailable" || reply.Text != "" || reply.Usage != nil || len(h.slots) != 0 {
				t.Fatalf("got %d %s %+v", status, code, reply)
			}
		})
	}
}

func TestPlaygroundReleasesOnlyUndispatchedReservations(t *testing.T) {
	st := playgroundTestStation()
	t.Run("canceled-in-reserve", func(t *testing.T) {
		h := playgroundHandlerFor(st)
		var releases []string
		h.PlaygroundRelease = func(id string) { releases = append(releases, id) }
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		chatCalls := 0
		h.Reserve = func(context.Context, Station, string, json.RawMessage) (string, int) {
			cancel()
			return "rq-canceled", 0
		}
		h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
			chatCalls++
			return nil, nil
		}
		reply, status, code := h.Playground(ctx, st, "model", "问题")
		if status != http.StatusServiceUnavailable || code != "gateway_unavailable" || reply.Text != "" || reply.Usage != nil || chatCalls != 0 || len(releases) != 1 || releases[0] != "rq-canceled" || len(h.slots) != 0 {
			t.Fatalf("got %d %s %+v chat=%d releases=%v", status, code, reply, chatCalls, releases)
		}
	})
	t.Run("reservation-errors", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			reserve Meter
			status  int
			code    string
		}{
			{"policy", func(context.Context, Station, string, json.RawMessage) (string, int) { return "", 403 }, 403, "policy_changed"},
			{"budget", func(context.Context, Station, string, json.RawMessage) (string, int) { return "", 429 }, 429, "daily_budget"},
			{"ledger", func(context.Context, Station, string, json.RawMessage) (string, int) { return "", 503 }, 503, "ledger_unavailable"},
			{"other", func(context.Context, Station, string, json.RawMessage) (string, int) { return "", 418 }, 418, "gateway_unavailable"},
			{"empty-id", func(context.Context, Station, string, json.RawMessage) (string, int) { return "", 0 }, 503, "ledger_unavailable"},
			{"blank-id", func(context.Context, Station, string, json.RawMessage) (string, int) { return " \n\t", 0 }, 503, "ledger_unavailable"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h := playgroundHandlerFor(st)
				releaseCalls, rateLimitCalls, chatCalls := 0, 0, 0
				h.PlaygroundRelease = func(string) { releaseCalls++ }
				h.RateLimited = func(string) { rateLimitCalls++ }
				h.Reserve = tc.reserve
				h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
					chatCalls++
					return nil, nil
				}
				reply, status, code := h.Playground(context.Background(), st, "model", "问题")
				if status != tc.status || code != tc.code || reply.Text != "" || chatCalls != 0 || releaseCalls != 0 || rateLimitCalls != 0 {
					t.Fatalf("got %d %s %+v chat=%d release=%d rate=%d", status, code, reply, chatCalls, releaseCalls, rateLimitCalls)
				}
			})
		}
	})
	t.Run("transport-errors", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			chat func(context.Context, context.CancelFunc) (*http.Response, error)
		}{
			{"plain", func(context.Context, context.CancelFunc) (*http.Response, error) {
				return nil, io.ErrUnexpectedEOF
			}},
			{"canceled", func(ctx context.Context, cancel context.CancelFunc) (*http.Response, error) {
				cancel()
				return nil, ctx.Err()
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h := playgroundHandlerFor(st)
				releaseCalls := 0
				h.PlaygroundRelease = func(string) { releaseCalls++ }
				h.Reserve = func(context.Context, Station, string, json.RawMessage) (string, int) { return "rq-1", 0 }
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				h.chat = func(_ context.Context, _ string, _ gateway.Identity, _ json.RawMessage) (*http.Response, error) {
					return tc.chat(ctx, cancel)
				}
				reply, status, code := h.Playground(ctx, st, "model", "问题")
				if status != http.StatusServiceUnavailable || code != "gateway_unavailable" || reply.Text != "" || releaseCalls != 0 || len(h.slots) != 0 {
					t.Fatalf("got %d %s %+v release=%d", status, code, reply, releaseCalls)
				}
			})
		}
	})
	t.Run("upstream-429", func(t *testing.T) {
		h := playgroundHandlerFor(st)
		releaseCalls, rateLimitCalls := 0, 0
		h.PlaygroundRelease = func(string) { releaseCalls++ }
		h.RateLimited = func(string) { rateLimitCalls++ }
		h.Reserve = func(context.Context, Station, string, json.RawMessage) (string, int) { return "rq-1", 0 }
		h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		}
		reply, status, code := h.Playground(context.Background(), st, "model", "问题")
		if status != http.StatusTooManyRequests || code != "rate_limited" || reply.Text != "" || releaseCalls != 0 || rateLimitCalls != 1 {
			t.Fatalf("got %d %s %+v release=%d rate=%d", status, code, reply, releaseCalls, rateLimitCalls)
		}
	})
	t.Run("after-dispatch", func(t *testing.T) {
		h := playgroundHandlerFor(st)
		releaseCalls := 0
		h.PlaygroundRelease = func(string) { releaseCalls++ }
		h.Reserve = func(context.Context, Station, string, json.RawMessage) (string, int) { return "rq-1", 0 }
		h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"choices":[{"index":0,"message":{"content":"ok"}}]}`))}, nil
		}
		reply, status, code := h.Playground(context.Background(), st, "model", "问题")
		if status != http.StatusOK || code != "" || reply.Text != "ok" || releaseCalls != 0 {
			t.Fatalf("got %d %s %+v release=%d", status, code, reply, releaseCalls)
		}
	})
}

func TestPlaygroundCancellationStopsBeforeGateway(t *testing.T) {
	st := playgroundTestStation()
	for _, tc := range []struct {
		name string
		make func() (context.Context, context.CancelFunc)
	}{
		{"canceled", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}},
		{"deadline", func() (context.Context, context.CancelFunc) {
			return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := playgroundHandlerFor(st)
			reserveCalls, listCalls, chatCalls := 0, 0, 0
			h.Reserve = func(context.Context, Station, string, json.RawMessage) (string, int) {
				reserveCalls++
				return "rq-1", 0
			}
			h.list = func(context.Context, string, gateway.Identity) (*http.Response, error) {
				listCalls++
				return nil, nil
			}
			h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
				chatCalls++
				return nil, nil
			}
			ctx, cancel := tc.make()
			defer cancel()
			reply, status, code := h.Playground(ctx, st, "model", "问题")
			if status == http.StatusOK || code == "" || reply.Text != "" || reply.Usage != nil || reserveCalls != 0 || listCalls != 0 || chatCalls != 0 || len(h.slots) != 0 {
				t.Fatalf("got %d %s %+v reserve=%d list=%d chat=%d", status, code, reply, reserveCalls, listCalls, chatCalls)
			}
		})
	}
	t.Run("before-reserve-check", func(t *testing.T) {
		h := playgroundHandlerFor(st)
		h.Reserve = nil
		chatCalls := 0
		h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
			chatCalls++
			return nil, nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		defer cancel()
		reply, status, code := h.Playground(ctx, st, "model", "问题")
		if status != http.StatusServiceUnavailable || code != "gateway_unavailable" || reply.Text != "" || reply.Usage != nil || chatCalls != 0 || len(h.slots) != 0 {
			t.Fatalf("got %d %s %+v chat=%d", status, code, reply, chatCalls)
		}
	})
	t.Run("during-reserve", func(t *testing.T) {
		h := playgroundHandlerFor(st)
		reserveCalls, chatCalls := 0, 0
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		h.Reserve = func(context.Context, Station, string, json.RawMessage) (string, int) {
			reserveCalls++
			cancel()
			return "rq-1", 0
		}
		h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
			chatCalls++
			return nil, nil
		}
		reply, status, code := h.Playground(ctx, st, "model", "问题")
		if status == http.StatusOK || code == "" || reply.Text != "" || reply.Usage != nil || reserveCalls != 1 || chatCalls != 0 || len(h.slots) != 0 {
			t.Fatalf("got %d %s %+v reserve=%d chat=%d", status, code, reply, reserveCalls, chatCalls)
		}
	})
}
