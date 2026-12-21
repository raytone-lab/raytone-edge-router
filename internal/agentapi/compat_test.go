package agentapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

type compatState struct {
	station       *Station
	grant         *Grant
	reserveStatus int
	reserveCalls  int
	reserveBody   []byte
	reserveRoute  string
	chatCalls     int
	chatBody      []byte
	chatIdentity  gateway.Identity
	chatKey       string
	limited       []string
	upstream      func(json.RawMessage) (*http.Response, error)
}

type flushRecorder struct {
	*httptest.ResponseRecorder
	flushes int
}

func (f *flushRecorder) Flush() {
	f.flushes++
	f.ResponseRecorder.Flush()
}

func newCompat(t *testing.T) (*Handler, string, *compatState) {
	t.Helper()
	key, digest, err := IssueProbeToken()
	if err != nil {
		t.Fatal(err)
	}
	b := Binding{"acct", "wifi", "laptop"}
	st := Station{Binding: b, Identity: gateway.Identity{Address: netip.MustParseAddr("192.168.8.10"), Session: "trusted"}, Active: true, Enabled: true, GatewayKey: "internal", Models: map[string]bool{"up/model": true}}
	grant := Grant{Binding: b, Expires: time.Now().Add(time.Hour)}
	state := &compatState{station: &st, grant: &grant}
	h := NewProbe(func(_ context.Context, addr netip.Addr, d Digest) (Station, Grant) {
		if d != digest || addr != st.Identity.Address {
			return Station{}, Grant{}
		}
		return st, grant
	})
	h.Reserve = func(_ context.Context, _ Station, route string, raw json.RawMessage) (string, int) {
		state.reserveCalls++
		state.reserveRoute = route
		state.reserveBody = append([]byte(nil), raw...)
		if state.reserveStatus != 0 {
			return "", state.reserveStatus
		}
		return "rq-1", 0
	}
	h.RateLimited = func(id string) {
		state.limited = append(state.limited, id)
	}
	h.chat = func(_ context.Context, key string, id gateway.Identity, raw json.RawMessage) (*http.Response, error) {
		state.chatCalls++
		state.chatBody = append([]byte(nil), raw...)
		state.chatIdentity = id
		state.chatKey = key
		if state.upstream == nil {
			return jsonUpstream(500, `{"error":{"message":"missing fake"}}`), nil
		}
		return state.upstream(raw)
	}
	return h, key, state
}

func jsonUpstream(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}, "X-Magpie-Session": {"internal"}, "Set-Cookie": {"private"}, "Connection": {"close"}, "X-Request-Id": {"req-1"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func streamUpstream(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}, "X-Magpie-Session": {"internal"}, "Set-Cookie": {"private"}, "Connection": {"close"}, "X-Request-Id": {"req-1"}}, Body: io.NopCloser(iotest.OneByteReader(strings.NewReader(body)))}
}

func callHandler(h *Handler, method, url, body string, headers map[string]string, w http.ResponseWriter) {
	r := httptest.NewRequest(method, url, strings.NewReader(body))
	r.RemoteAddr = "192.168.8.10:33221"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	for name, value := range headers {
		r.Header.Set(name, value)
	}
	h.ServeHTTP(w, r)
}

func sendCompat(h *Handler, method, url, body string, headers map[string]string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	callHandler(h, method, url, body, headers, w)
	return w
}

func bearer(key string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + key}
}

func responsesRequestBody(input any) string {
	data, _ := json.Marshal(map[string]any{"model": "model", "max_output_tokens": 100, "input": input})
	return string(data)
}

func messagesRequestBody() string {
	return `{"model":"model","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`
}

func forwardedMap(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("invalid forwarded body %q: %v", raw, err)
	}
	return body
}

func assertForwardedMessages(t *testing.T, body map[string]any, routes ...string) {
	t.Helper()
	route := "up/model"
	if len(routes) > 0 {
		route = routes[0]
	}
	if body["model"] != route {
		t.Fatalf("route not applied: %v", body["model"])
	}
	msgs, ok := body["messages"].([]any)
	if !ok || len(msgs) == 0 || len(msgs) > 512 {
		t.Fatalf("invalid forwarded messages: %#v", body["messages"])
	}
	for _, raw := range msgs {
		msg, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("invalid message %#v", raw)
		}
		switch msg["role"] {
		case "system", "user", "developer", "assistant", "tool":
		default:
			t.Fatalf("invalid role %#v", msg["role"])
		}
		if content, exists := msg["content"]; exists {
			if _, ok := content.(string); !ok {
				t.Fatalf("non-string content %#v", content)
			}
		}
	}
}

type failAfterReader struct {
	data []byte
	off  int
}

func (r *failAfterReader) Read(p []byte) (int, error) {
	if r.off < len(r.data) {
		n := copy(p, r.data[r.off:])
		r.off += n
		return n, nil
	}
	return 0, fmt.Errorf("connection reset")
}

type sseEvent struct {
	name string
	data map[string]any
}

func parseSSE(t *testing.T, body string) []sseEvent {
	t.Helper()
	events := []sseEvent{}
	for _, frame := range strings.Split(body, "\n\n") {
		frame = strings.TrimSpace(frame)
		if frame == "" {
			continue
		}
		var name, dataLine string
		for _, line := range strings.Split(frame, "\n") {
			switch {
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				dataLine = strings.TrimPrefix(line, "data: ")
			}
		}
		if name == "" || dataLine == "" {
			t.Fatalf("malformed sse frame %q", frame)
		}
		var data map[string]any
		if err := json.Unmarshal([]byte(dataLine), &data); err != nil {
			t.Fatalf("invalid sse data %q: %v", dataLine, err)
		}
		if data["type"] != name {
			t.Fatalf("event %q data type %v", name, data["type"])
		}
		events = append(events, sseEvent{name: name, data: data})
	}
	return events
}

func sseLine(v any) string {
	data, _ := json.Marshal(v)
	return "data: " + string(data) + "\n\n"
}

func splitText(rng *rand.Rand, s string) []string {
	if s == "" {
		return nil
	}
	runes := []rune(s)
	parts := []string{}
	for len(runes) > 0 {
		n := rng.Intn(4) + 1
		if n > len(runes) {
			n = len(runes)
		}
		parts = append(parts, string(runes[:n]))
		runes = runes[n:]
	}
	return parts
}

func TestCompatAuthAndBillingInvariants(t *testing.T) {
	cases := []struct {
		name, path, body string
		headers          func(string) map[string]string
	}{
		{"responses_bearer", "/v1/responses", `{"model":"model","max_output_tokens":64,"input":"hi"}`, bearer},
		{"responses_bad_x_api_key", "/v1/responses", `{"model":"model","max_output_tokens":64,"input":"hi"}`, func(k string) map[string]string { return map[string]string{"X-Api-Key": k} }},
		{"messages_x_api_key", "/v1/messages?beta=true", messagesRequestBody(), func(k string) map[string]string { return map[string]string{"X-Api-Key": k} }},
		{"messages_bearer", "/v1/messages", messagesRequestBody(), bearer},
		{"messages_dual_auth", "/v1/messages", messagesRequestBody(), func(k string) map[string]string {
			return map[string]string{"Authorization": "Bearer " + k, "X-Api-Key": k}
		}},
		{"messages_bad_x_api_key", "/v1/messages?beta=true", messagesRequestBody(), func(string) map[string]string { return map[string]string{"X-Api-Key": "rb_short"} }},
	}
	for _, tc := range cases {
		for _, mutate := range []struct {
			name string
			set  func(*compatState)
		}{
			{"valid", func(*compatState) {}},
			{"revoked", func(s *compatState) { s.grant.Revoked = true }},
			{"inactive", func(s *compatState) { s.station.Active = false }},
			{"disabled", func(s *compatState) { s.station.Enabled = false }},
			{"expired", func(s *compatState) { s.grant.Expires = time.Now().Add(-time.Second) }},
		} {
			h, key, state := newCompat(t)
			mutate.set(state)
			state.upstream = func(json.RawMessage) (*http.Response, error) {
				return jsonUpstream(200, `{"id":"c","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`), nil
			}
			w := sendCompat(h, "POST", tc.path, tc.body, tc.headers(key))
			valid := mutate.name == "valid"
			expectOK := valid && (tc.name == "responses_bearer" || tc.name == "messages_x_api_key" || tc.name == "messages_bearer")
			if expectOK {
				if w.Code != 200 {
					t.Fatalf("%s/%s expected 200 got %d %s", tc.name, mutate.name, w.Code, w.Body.String())
				}
				if state.reserveCalls != 1 || state.chatCalls != 1 || state.limited != nil {
					t.Fatalf("%s/%s unexpected accounting %d %d %v", tc.name, mutate.name, state.reserveCalls, state.chatCalls, state.limited)
				}
				continue
			}
			if w.Code != 401 && w.Code != 403 {
				t.Fatalf("%s/%s expected auth rejection got %d %s", tc.name, mutate.name, w.Code, w.Body.String())
			}
			if state.reserveCalls != 0 || state.chatCalls != 0 {
				t.Fatalf("%s/%s reached billing/upstream: %d %d", tc.name, mutate.name, state.reserveCalls, state.chatCalls)
			}
		}
	}
	for _, path := range []string{"/v1/responses", "/v1/messages?beta=true"} {
		h, key, state := newCompat(t)
		body := `{"model":"model","max_output_tokens":64,"input":"hi"}`
		if strings.HasPrefix(path, "/v1/messages") {
			body = messagesRequestBody()
		}
		authCases := []map[string]string{
			nil,
			{"Authorization": "Bearer invalid"},
			{"Authorization": "Basic " + key},
			{"X-Api-Key": "invalid"},
		}
		if strings.HasPrefix(path, "/v1/responses") {
			authCases = append(authCases, map[string]string{"X-Api-Key": key})
		}
		for _, headers := range authCases {
			w := sendCompat(h, "POST", path, body, headers)
			if w.Code != 401 || state.reserveCalls != 0 || state.chatCalls != 0 {
				t.Fatalf("%s bad auth %v got %d %s calls %d %d", path, headers, w.Code, w.Body.String(), state.reserveCalls, state.chatCalls)
			}
		}
	}
	for _, protoPath := range []struct{ path, body string }{{"/v1/responses", `{"model":"model","max_output_tokens":64,"input":"hi"}`}, {"/v1/messages", messagesRequestBody()}} {
		for _, status := range []int{403, 429, 503} {
			h, key, state := newCompat(t)
			state.reserveStatus = status
			state.upstream = func(json.RawMessage) (*http.Response, error) {
				return jsonUpstream(200, `{}`), nil
			}
			w := sendCompat(h, "POST", protoPath.path, protoPath.body, bearer(key))
			if w.Code != status || state.reserveCalls != 1 || state.chatCalls != 0 {
				t.Fatalf("%s reserve %d got %d %s calls %d %d", protoPath.path, status, w.Code, w.Body.String(), state.reserveCalls, state.chatCalls)
			}
			expected := "edge_busy"
			_ = expected
			if status == 429 && !strings.Contains(w.Body.String(), "daily_budget") {
				t.Fatalf("missing budget error: %s", w.Body.String())
			}
		}
		h, key, state := newCompat(t)
		w := sendCompat(h, "POST", protoPath.path, strings.Replace(protoPath.body, `"model":"model"`, `"model":"forbidden"`, 1), bearer(key))
		if w.Code != 403 || state.reserveCalls != 0 || state.chatCalls != 0 {
			t.Fatalf("%s forbidden model got %d %s", protoPath.path, w.Code, w.Body.String())
		}
		for i := 0; i < MaxConcurrent; i++ {
			h.slots <- struct{}{}
		}
		w = sendCompat(h, "POST", protoPath.path, protoPath.body, bearer(key))
		for i := 0; i < MaxConcurrent; i++ {
			<-h.slots
		}
		if w.Code != 429 || state.reserveCalls != 0 || state.chatCalls != 0 {
			t.Fatalf("%s busy got %d %s", protoPath.path, w.Code, w.Body.String())
		}
	}
}

func TestCompatControlFieldInjection(t *testing.T) {
	injections := []string{
		`,"provider":"x"`,
		`,"providers":["x"]`,
		`,"route":"other"`,
		`,"routing":"other"`,
		`,"proxy":"x"`,
		`,"base_url":"http://x"`,
		`,"baseurl":"http://x"`,
		`,"api_base":"http://x"`,
		`,"api_key":"x"`,
		`,"apikey":"x"`,
		`,"authorization":"Bearer x"`,
		`,"headers":{}`,
		`,"extra_headers":{}`,
		`,"extraheaders":{}`,
		`,"Model":"other"`,
		`,"Route":"other"`,
		`,"PROVIDER":"x"`,
		`,"model":"other"`,
	}
	for _, path := range []struct{ url, base string }{
		{"/v1/responses", `{"model":"model","max_output_tokens":64,"input":"hi"`},
		{"/v1/messages?beta=true", `{"model":"model","max_tokens":64,"messages":[{"role":"user","content":"hi"}]`},
	} {
		for _, inject := range injections {
			h, key, state := newCompat(t)
			body := path.base + inject + "}"
			if inject == `,"model":"other"` {
				body = `{"model":"model","model":"other","max_output_tokens":64,"input":"hi","messages":[{"role":"user","content":"hi"}]}`
				if strings.HasPrefix(path.url, "/v1/responses") {
					body = `{"model":"model","model":"other","max_output_tokens":64,"input":"hi"}`
				} else {
					body = `{"model":"model","model":"other","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`
				}
			}
			w := sendCompat(h, "POST", path.url, body, bearer(key))
			if w.Code != 400 || state.reserveCalls != 0 || state.chatCalls != 0 {
				t.Fatalf("%s injection %s got %d %s calls %d %d", path.url, inject, w.Code, w.Body.String(), state.reserveCalls, state.chatCalls)
			}
		}
		for _, body := range []string{
			`{"model":"model","max_output_tokens":64,"input":"hi"} {}`,
			`{"model":"model","max_tokens":64,"messages":[{"role":"user","content":"hi"}]} {}`,
			`{"model":"model","max_output_tokens":64,"input":"hi","messages":[{"role":"user","content":"hi"}]}`,
			`{"model":"model","max_tokens":64,"messages":[{"role":"user","content":"hi"}],"stream_options":{"include_usage":false}}`,
		} {
			h, key, state := newCompat(t)
			w := sendCompat(h, "POST", path.url, body, bearer(key))
			if w.Code != 400 || state.reserveCalls != 0 || state.chatCalls != 0 {
				t.Fatalf("%s malformed/control body got %d %s", path.url, w.Code, w.Body.String())
			}
		}
	}
}

func TestCompatBoundaries(t *testing.T) {
	h, key, state := newCompat(t)
	state.upstream = func(json.RawMessage) (*http.Response, error) {
		return jsonUpstream(200, `{"id":"c","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`), nil
	}
	for _, tc := range []struct {
		method, url, body string
		status            int
	}{
		{"GET", "/v1/responses", "", 405},
		{"GET", "/v1/messages", "", 405},
		{"POST", "/v1/messages?beta=false", messagesRequestBody(), 404},
		{"POST", "/v1/messages?beta=true&extra=1", messagesRequestBody(), 404},
		{"POST", "/v1/messages?beta=true&beta=true", messagesRequestBody(), 404},
		{"POST", "/v1/responses?x=1", `{"model":"model","max_output_tokens":64,"input":"hi"}`, 404},
		{"POST", "/v1/messages/count_tokens", messagesRequestBody(), 404},
		{"POST", "/v1/magpie/admin/gateway-keys", `{}`, 404},
	} {
		w := sendCompat(h, tc.method, tc.url, tc.body, bearer(key))
		if w.Code != tc.status {
			t.Fatalf("%s %s expected %d got %d %s", tc.method, tc.url, tc.status, w.Code, w.Body.String())
		}
	}
	if state.reserveCalls != 0 || state.chatCalls != 0 {
		t.Fatal("rejected boundaries reached billing or upstream")
	}
	w := sendCompat(h, "POST", "/v1/messages?beta=true", messagesRequestBody(), bearer(key))
	if w.Code != 200 || state.reserveCalls != 1 || state.chatCalls != 1 {
		t.Fatalf("beta query rejected: %d %s", w.Code, w.Body.String())
	}
	assertForwardedMessages(t, forwardedMap(t, state.reserveBody))
	assertForwardedMessages(t, forwardedMap(t, state.chatBody))
	if string(state.reserveBody) != string(state.chatBody) {
		t.Fatal("reserved and forwarded bodies differ")
	}
	if state.reserveRoute != "up/model" || state.chatKey != "internal" || state.chatIdentity.Session != "rq-1" || state.chatIdentity.Address.String() != "192.168.8.10" {
		t.Fatalf("unexpected identity/route: %q %q %#v", state.reserveRoute, state.chatKey, state.chatIdentity)
	}
}

func TestResponsesNonStreamRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	for i := 0; i < 12; i++ {
		h, key, state := newCompat(t)
		text := fmt.Sprintf("reply-%d-你好-%d", i, rng.Intn(10000))
		callID := fmt.Sprintf("call_%d", i)
		args := fmt.Sprintf(`{"cmd":"echo %d"}`, i)
		state.upstream = func(raw json.RawMessage) (*http.Response, error) {
			body := forwardedMap(t, raw)
			assertForwardedMessages(t, body)
			reply, _ := json.Marshal(map[string]any{
				"id": "chatcmpl-r", "created": 123, "model": "up/model",
				"choices": []any{map[string]any{
					"index": 0,
					"message": map[string]any{
						"role": "assistant", "content": text,
						"tool_calls": []any{map[string]any{"id": callID, "type": "function", "function": map[string]any{"name": "shell", "arguments": args}}},
					},
					"finish_reason": "tool_calls",
				}},
				"usage": map[string]any{"prompt_tokens": 7 + i, "completion_tokens": 5 + i, "total_tokens": 12 + 2*i, "prompt_tokens_details": map[string]any{"cached_tokens": 2}, "completion_tokens_details": map[string]any{"reasoning_tokens": 1}},
			})
			return jsonUpstream(200, string(reply)), nil
		}
		reqBody, _ := json.Marshal(map[string]any{
			"model": "model", "instructions": "system prompt", "input": []any{map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": fmt.Sprintf("question %d", i)}}}},
			"max_output_tokens": 500 + i, "stream": false, "store": false, "reasoning": map[string]any{"effort": "low", "summary": "auto"},
			"prompt_cache_key": fmt.Sprintf("cache-%d", i), "text": map[string]any{"verbosity": "medium"},
			"tools":       []any{map[string]any{"type": "function", "name": "shell", "description": "run", "parameters": map[string]any{"type": "object", "properties": map[string]any{"cmd": map[string]any{"type": "string"}}}}},
			"tool_choice": "auto", "parallel_tool_calls": true,
		})
		w := sendCompat(h, "POST", "/v1/responses", string(reqBody), bearer(key))
		if w.Code != 200 {
			t.Fatalf("run %d code %d %s", i, w.Code, w.Body.String())
		}
		if w.Header().Get("X-Magpie-Session") != "" || w.Header().Get("Set-Cookie") != "" || w.Header().Get("X-Request-ID") != "req-1" {
			t.Fatalf("header filtering failed: %v", w.Header())
		}
		var resp map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp["object"] != "response" || resp["status"] != "completed" || resp["model"] != "model" {
			t.Fatalf("unexpected response envelope %#v", resp)
		}
		output, ok := resp["output"].([]any)
		if !ok || len(output) != 2 {
			t.Fatalf("unexpected output %#v", resp["output"])
		}
		msg := output[0].(map[string]any)
		content := msg["content"].([]any)[0].(map[string]any)
		if msg["type"] != "message" || content["type"] != "output_text" || content["text"] != text {
			t.Fatalf("message mismatch %#v", msg)
		}
		call := output[1].(map[string]any)
		if call["type"] != "function_call" || call["call_id"] != callID || call["name"] != "shell" || call["arguments"] != args {
			t.Fatalf("tool call mismatch %#v", call)
		}
		usage := resp["usage"].(map[string]any)
		if usage["input_tokens"].(float64) != float64(7+i) || usage["output_tokens"].(float64) != float64(5+i) || usage["total_tokens"].(float64) != float64(12+2*i) {
			t.Fatalf("usage mismatch %#v", usage)
		}
		if usage["input_tokens_details"].(map[string]any)["cached_tokens"].(float64) != 2 || usage["output_tokens_details"].(map[string]any)["reasoning_tokens"].(float64) != 1 {
			t.Fatalf("usage details mismatch %#v", usage)
		}
		forwarded := forwardedMap(t, state.chatBody)
		if forwarded["max_tokens"].(float64) != float64(500+i) || forwarded["reasoning_effort"] != "low" || forwarded["prompt_cache_key"] != fmt.Sprintf("cache-%d", i) {
			t.Fatalf("forwarded options mismatch %#v", forwarded)
		}
	}
}

func TestResponsesToolsAndIncomplete(t *testing.T) {
	h, key, state := newCompat(t)
	state.upstream = func(raw json.RawMessage) (*http.Response, error) {
		body := forwardedMap(t, raw)
		assertForwardedMessages(t, body)
		msgs := body["messages"].([]any)
		if len(msgs) != 3 || msgs[0].(map[string]any)["role"] != "user" || msgs[0].(map[string]any)["content"] != "start" || msgs[1].(map[string]any)["role"] != "assistant" || msgs[2].(map[string]any)["role"] != "tool" {
			t.Fatalf("tool history mismatch %#v", msgs)
		}
		asst := msgs[1].(map[string]any)
		calls := asst["tool_calls"].([]any)
		if asst["content"] != "sure" || len(calls) != 1 || calls[0].(map[string]any)["id"] != "call_old" || calls[0].(map[string]any)["function"].(map[string]any)["arguments"] != `{"cmd":"pwd"}` {
			t.Fatalf("assistant tool call mismatch %#v", asst)
		}
		tool := msgs[2].(map[string]any)
		if tool["tool_call_id"] != "call_old" || tool["content"] != "/tmp" {
			t.Fatalf("tool result mismatch %#v", tool)
		}
		reply := `{"id":"chatcmpl-x","model":"up/model","choices":[{"index":0,"message":{"role":"assistant","content":"partial","tool_calls":[{"id":"call_new","type":"function","function":{"name":"apply_patch","arguments":"{\"input\":\"hello\"}"}}]},"finish_reason":"length"}],"usage":{"prompt_tokens":9,"completion_tokens":4,"total_tokens":13}}`
		return jsonUpstream(200, reply), nil
	}
	req := `{"model":"model","max_output_tokens":200,"input":[
		{"type":"message","role":"user","content":[{"type":"input_text","text":"start"}]},
		{"type":"message","role":"assistant","content":[{"type":"output_text","text":"sure"}]},
		{"type":"function_call","call_id":"call_old","name":"shell","arguments":"{\"cmd\":\"pwd\"}"},
		{"type":"function_call_output","call_id":"call_old","output":"/tmp"},
		{"type":"reasoning","summary":[]}
	],"tools":[{"type":"custom","name":"apply_patch","description":"patch"}]}`
	w := sendCompat(h, "POST", "/v1/responses", req, bearer(key))
	if w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["status"] != "incomplete" || resp["incomplete_details"].(map[string]any)["reason"] != "max_output_tokens" {
		t.Fatalf("incomplete mismatch %#v", resp)
	}
	output := resp["output"].([]any)
	if len(output) != 2 {
		t.Fatalf("output %#v", output)
	}
	custom := output[1].(map[string]any)
	if custom["type"] != "custom_tool_call" || custom["call_id"] != "call_new" || custom["name"] != "apply_patch" || custom["input"] != "hello" {
		t.Fatalf("custom call mismatch %#v", custom)
	}
	msgs := forwardedMap(t, state.chatBody)["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("reasoning/history merged wrong: %#v", msgs)
	}
}

func TestMessagesNonStreamRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(17))
	for i := 0; i < 12; i++ {
		h, key, state := newCompat(t)
		text := fmt.Sprintf("answer-%d-世界-%d", i, rng.Intn(9999))
		state.upstream = func(raw json.RawMessage) (*http.Response, error) {
			body := forwardedMap(t, raw)
			assertForwardedMessages(t, body)
			if body["max_tokens"].(float64) != float64(300+i) || body["stop"].([]any)[0] != "STOP" {
				t.Fatalf("options mismatch %#v", body)
			}
			msgs := body["messages"].([]any)
			if msgs[0].(map[string]any)["role"] != "system" || msgs[0].(map[string]any)["content"] != "be helpful" {
				t.Fatalf("system mismatch %#v", msgs)
			}
			reply, _ := json.Marshal(map[string]any{
				"id": "chatcmpl-m", "model": "up/model",
				"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": text}, "finish_reason": "stop"}},
				"usage":   map[string]any{"prompt_tokens": 3 + i, "completion_tokens": 4 + i, "total_tokens": 7 + 2*i},
			})
			return jsonUpstream(200, string(reply)), nil
		}
		reqBody, _ := json.Marshal(map[string]any{
			"model": "model", "max_tokens": 300 + i,
			"system":         []any{map[string]any{"type": "text", "text": "be helpful", "cache_control": map[string]any{"type": "ephemeral"}}},
			"messages":       []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": fmt.Sprintf("ask %d", i)}}}},
			"tools":          []any{map[string]any{"name": "Bash", "description": "run", "input_schema": map[string]any{"type": "object", "properties": map[string]any{"command": map[string]any{"type": "string"}}}}},
			"tool_choice":    map[string]any{"type": "auto", "disable_parallel_tool_use": false},
			"stop_sequences": []string{"STOP"}, "temperature": 0.5,
		})
		w := sendCompat(h, "POST", "/v1/messages?beta=true", string(reqBody), map[string]string{"X-Api-Key": key, "Anthropic-Version": "2023-06-01"})
		if w.Code != 200 {
			t.Fatalf("run %d code %d %s", i, w.Code, w.Body.String())
		}
		if w.Header().Get("X-Magpie-Session") != "" || w.Header().Get("Set-Cookie") != "" || w.Header().Get("X-Request-ID") != "req-1" {
			t.Fatalf("header filtering failed: %v", w.Header())
		}
		var resp map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp["type"] != "message" || resp["role"] != "assistant" || resp["stop_reason"] != "end_turn" || resp["model"] != "model" {
			t.Fatalf("unexpected message %#v", resp)
		}
		content := resp["content"].([]any)
		if len(content) != 1 || content[0].(map[string]any)["type"] != "text" || content[0].(map[string]any)["text"] != text {
			t.Fatalf("content mismatch %#v", content)
		}
		usage := resp["usage"].(map[string]any)
		if usage["input_tokens"].(float64) != float64(3+i) || usage["output_tokens"].(float64) != float64(4+i) {
			t.Fatalf("usage mismatch %#v", usage)
		}
	}
}

func TestMessagesToolsMultiTurn(t *testing.T) {
	h, key, state := newCompat(t)
	state.upstream = func(raw json.RawMessage) (*http.Response, error) {
		body := forwardedMap(t, raw)
		assertForwardedMessages(t, body)
		msgs := body["messages"].([]any)
		if len(msgs) != 5 {
			t.Fatalf("history mismatch %#v", msgs)
		}
		if msgs[0].(map[string]any)["role"] != "system" || msgs[1].(map[string]any)["content"] != "start" {
			t.Fatalf("first messages %#v", msgs)
		}
		asst := msgs[2].(map[string]any)
		calls := asst["tool_calls"].([]any)
		call := calls[0].(map[string]any)
		var args map[string]any
		if err := json.Unmarshal([]byte(call["function"].(map[string]any)["arguments"].(string)), &args); err != nil || args["command"] != "pwd" {
			t.Fatalf("tool call args %#v %v", call, err)
		}
		if call["id"] != "tu_1" || call["function"].(map[string]any)["name"] != "Bash" {
			t.Fatalf("tool call identity %#v", call)
		}
		toolMsg := msgs[3].(map[string]any)
		if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "tu_1" || toolMsg["content"] != "/tmp" {
			t.Fatalf("tool result %#v", toolMsg)
		}
		if msgs[4].(map[string]any)["role"] != "user" || msgs[4].(map[string]any)["content"] != "next" {
			t.Fatalf("next user %#v", msgs[4])
		}
		reply := `{"id":"chatcmpl-mt","model":"up/model","choices":[{"index":0,"message":{"role":"assistant","content":"ok","tool_calls":[{"id":"tu_2","type":"function","function":{"name":"Bash","arguments":"{\"command\":\"ls\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":11,"completion_tokens":6,"total_tokens":17}}`
		return jsonUpstream(200, reply), nil
	}
	req := `{"model":"model","max_tokens":500,"system":"sys","messages":[
		{"role":"user","content":"start"},
		{"role":"assistant","content":[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"calling"},{"type":"tool_use","id":"tu_1","name":"Bash","input":{"command":"pwd"}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","content":[{"type":"text","text":"/tmp"}]},{"type":"text","text":"next"}]}
	],"tools":[{"name":"Bash","description":"run","input_schema":{"type":"object","properties":{"command":{"type":"string"}}}}],"tool_choice":{"type":"tool","name":"Bash"}}`
	w := sendCompat(h, "POST", "/v1/messages", req, map[string]string{"X-Api-Key": key})
	if w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["stop_reason"] != "tool_use" {
		t.Fatalf("stop %v", resp["stop_reason"])
	}
	content := resp["content"].([]any)
	if len(content) != 2 {
		t.Fatalf("content %#v", content)
	}
	tool := content[1].(map[string]any)
	input := tool["input"].(map[string]any)
	if tool["type"] != "tool_use" || tool["id"] != "tu_2" || tool["name"] != "Bash" || input["command"] != "ls" {
		t.Fatalf("tool_use %#v", tool)
	}
}

func TestCompatStreamingResponses(t *testing.T) {
	rng := rand.New(rand.NewSource(23))
	for run := 0; run < 8; run++ {
		h, key, state := newCompat(t)
		text := fmt.Sprintf("stream-%d-你好-%s", run, strings.Repeat("x", rng.Intn(5)))
		args := fmt.Sprintf(`{"cmd":"echo %d %s"}`, run, strings.Repeat("y", rng.Intn(5)))
		callID := fmt.Sprintf("call_s%d", run)
		var upstream strings.Builder
		upstream.WriteString(sseLine(map[string]any{"id": "chatcmpl-s", "created": 55, "model": "up/model", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "content": ""}, "finish_reason": nil}}}))
		for _, part := range splitText(rng, text) {
			upstream.WriteString(sseLine(map[string]any{"id": "chatcmpl-s", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": part}, "finish_reason": nil}}}))
		}
		argParts := splitText(rng, args)
		upstream.WriteString(sseLine(map[string]any{"id": "chatcmpl-s", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": callID, "type": "function", "function": map[string]any{"name": "shell", "arguments": argParts[0]}}}}, "finish_reason": nil}}}))
		for _, part := range argParts[1:] {
			upstream.WriteString(sseLine(map[string]any{"id": "chatcmpl-s", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "function": map[string]any{"arguments": part}}}}, "finish_reason": nil}}}))
		}
		upstream.WriteString(sseLine(map[string]any{"id": "chatcmpl-s", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}}}))
		upstream.WriteString(sseLine(map[string]any{"id": "chatcmpl-s", "choices": []any{}, "usage": map[string]any{"prompt_tokens": 12, "completion_tokens": 8, "total_tokens": 20, "prompt_tokens_details": map[string]any{"cached_tokens": 3}, "completion_tokens_details": map[string]any{"reasoning_tokens": 2}}}))
		upstream.WriteString("data: [DONE]\n\n")
		state.upstream = func(json.RawMessage) (*http.Response, error) {
			return streamUpstream(upstream.String()), nil
		}
		reqBody := responsesRequestBody("do it")
		reqMap := forwardedMap(t, []byte(reqBody))
		delete(reqMap, "max_output_tokens")
		reqMap["stream"] = true
		reqMap["tools"] = []any{map[string]any{"type": "function", "name": "shell", "parameters": map[string]any{"type": "object", "properties": map[string]any{"cmd": map[string]any{"type": "string"}}}}}
		data, _ := json.Marshal(reqMap)
		w := &flushRecorder{ResponseRecorder: httptest.NewRecorder()}
		callHandler(h, "POST", "/v1/responses", string(data), bearer(key), w)
		if w.Code != 200 || w.Header().Get("Content-Type") != "text/event-stream" || w.Header().Get("X-Magpie-Session") != "" {
			t.Fatalf("run %d headers/code %d %v %s", run, w.Code, w.Header(), w.Body.String())
		}
		events := parseSSE(t, w.Body.String())
		if len(events) < 6 || events[0].name != "response.created" || events[1].name != "response.in_progress" || events[len(events)-1].name != "response.completed" {
			t.Fatalf("run %d event sequence %#v", run, events)
		}
		prevSeq := -1.0
		var textOut strings.Builder
		var argsOut strings.Builder
		for _, ev := range events {
			seq, ok := ev.data["sequence_number"].(float64)
			if !ok || seq <= prevSeq {
				t.Fatalf("run %d sequence broken %#v", run, ev)
			}
			prevSeq = seq
			switch ev.name {
			case "response.output_text.delta":
				textOut.WriteString(ev.data["delta"].(string))
			case "response.function_call_arguments.delta":
				argsOut.WriteString(ev.data["delta"].(string))
			}
		}
		if textOut.String() != text || argsOut.String() != args {
			t.Fatalf("run %d delta rebuild %q/%q want %q/%q", run, textOut.String(), argsOut.String(), text, args)
		}
		final := events[len(events)-1].data["response"].(map[string]any)
		if final["status"] != "completed" || final["model"] != "model" {
			t.Fatalf("run %d final envelope %#v", run, final)
		}
		output := final["output"].([]any)
		if len(output) != 2 {
			t.Fatalf("run %d output %#v", run, output)
		}
		if output[0].(map[string]any)["content"].([]any)[0].(map[string]any)["text"] != text {
			t.Fatalf("run %d output text mismatch %#v", run, output[0])
		}
		call := output[1].(map[string]any)
		if call["type"] != "function_call" || call["call_id"] != callID || call["name"] != "shell" || call["arguments"] != args {
			t.Fatalf("run %d output call mismatch %#v", run, call)
		}
		usage := final["usage"].(map[string]any)
		if usage["input_tokens"].(float64) != 12 || usage["output_tokens"].(float64) != 8 || usage["total_tokens"].(float64) != 20 {
			t.Fatalf("run %d usage mismatch %#v", run, usage)
		}
		if w.flushes < len(events) {
			t.Fatalf("run %d not flushed per event: %d < %d", run, w.flushes, len(events))
		}
		forwarded := forwardedMap(t, state.chatBody)
		assertForwardedMessages(t, forwarded)
		if forwarded["stream"] != true || forwarded["stream_options"].(map[string]any)["include_usage"] != true || forwarded["max_tokens"].(float64) != maxOutputTokens {
			t.Fatalf("run %d forwarded stream options %#v", run, forwarded)
		}
	}
}

func TestCompatStreamingMessages(t *testing.T) {
	rng := rand.New(rand.NewSource(29))
	for run := 0; run < 8; run++ {
		h, key, state := newCompat(t)
		text := fmt.Sprintf("claude-%d-世界-%s", run, strings.Repeat("a", rng.Intn(5)))
		args := fmt.Sprintf(`{"command":"echo %d %s"}`, run, strings.Repeat("b", rng.Intn(5)))
		callID := fmt.Sprintf("toolu_%d", run)
		var upstream strings.Builder
		upstream.WriteString(sseLine(map[string]any{"id": "chatcmpl-a", "created": 66, "model": "up/model", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "content": ""}, "finish_reason": nil}}}))
		for _, part := range splitText(rng, text) {
			upstream.WriteString(sseLine(map[string]any{"id": "chatcmpl-a", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": part}, "finish_reason": nil}}}))
		}
		argParts := splitText(rng, args)
		upstream.WriteString(sseLine(map[string]any{"id": "chatcmpl-a", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": callID, "type": "function", "function": map[string]any{"name": "Bash", "arguments": argParts[0]}}}}, "finish_reason": nil}}}))
		for _, part := range argParts[1:] {
			upstream.WriteString(sseLine(map[string]any{"id": "chatcmpl-a", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "function": map[string]any{"arguments": part}}}}, "finish_reason": nil}}}))
		}
		upstream.WriteString(sseLine(map[string]any{"id": "chatcmpl-a", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}}}))
		upstream.WriteString(sseLine(map[string]any{"id": "chatcmpl-a", "choices": []any{}, "usage": map[string]any{"prompt_tokens": 15, "completion_tokens": 9, "total_tokens": 24}}))
		upstream.WriteString("data: [DONE]\n\n")
		state.upstream = func(json.RawMessage) (*http.Response, error) {
			return streamUpstream(upstream.String()), nil
		}
		reqBody, _ := json.Marshal(map[string]any{
			"model": "model", "max_tokens": 900, "stream": true,
			"system": "sys", "messages": []any{map[string]any{"role": "user", "content": "hi"}},
			"tools": []any{map[string]any{"name": "Bash", "description": "run", "input_schema": map[string]any{"type": "object", "properties": map[string]any{"command": map[string]any{"type": "string"}}}}},
		})
		w := &flushRecorder{ResponseRecorder: httptest.NewRecorder()}
		callHandler(h, "POST", "/v1/messages?beta=true", string(reqBody), map[string]string{"X-Api-Key": key}, w)
		if w.Code != 200 || w.Header().Get("Content-Type") != "text/event-stream" || w.Header().Get("X-Magpie-Session") != "" {
			t.Fatalf("run %d headers/code %d %v %s", run, w.Code, w.Header(), w.Body.String())
		}
		events := parseSSE(t, w.Body.String())
		if len(events) < 8 || events[0].name != "message_start" || events[len(events)-1].name != "message_stop" {
			t.Fatalf("run %d event sequence %#v", run, events)
		}
		var textOut strings.Builder
		var argsOut strings.Builder
		sawToolStart := false
		var stopReason string
		for _, ev := range events {
			switch ev.name {
			case "content_block_delta":
				delta := ev.data["delta"].(map[string]any)
				if delta["type"] == "text_delta" {
					textOut.WriteString(delta["text"].(string))
				}
				if delta["type"] == "input_json_delta" {
					argsOut.WriteString(delta["partial_json"].(string))
				}
			case "content_block_start":
				block := ev.data["content_block"].(map[string]any)
				if block["type"] == "tool_use" {
					sawToolStart = true
					if block["id"] != callID || block["name"] != "Bash" {
						t.Fatalf("run %d tool block %#v", run, block)
					}
				}
			case "message_delta":
				delta := ev.data["delta"].(map[string]any)
				stopReason = delta["stop_reason"].(string)
				usage := ev.data["usage"].(map[string]any)
				if usage["input_tokens"].(float64) != 15 || usage["output_tokens"].(float64) != 9 {
					t.Fatalf("run %d stream usage %#v", run, usage)
				}
			}
		}
		if !sawToolStart || stopReason != "tool_use" || textOut.String() != text || argsOut.String() != args {
			t.Fatalf("run %d stream content %v %q %q %q", run, sawToolStart, stopReason, textOut.String(), argsOut.String())
		}
		if w.flushes < len(events) {
			t.Fatalf("run %d not flushed per event: %d < %d", run, w.flushes, len(events))
		}
		forwarded := forwardedMap(t, state.chatBody)
		assertForwardedMessages(t, forwarded)
		if forwarded["stream"] != true || forwarded["stream_options"].(map[string]any)["include_usage"] != true || forwarded["max_tokens"].(float64) != 900 {
			t.Fatalf("run %d forwarded stream options %#v", run, forwarded)
		}
	}
}

func TestCompatUpstreamErrors(t *testing.T) {
	for _, tc := range []struct {
		path, body, errorKey string
	}{
		{"/v1/responses", `{"model":"model","max_output_tokens":64,"input":"hi"}`, ""},
		{"/v1/messages", messagesRequestBody(), ""},
	} {
		for _, upstream := range []struct {
			status int
			body   string
			want   int
		}{
			{429, `{"error":{"message":"quota exhausted","type":"rate_limit_exceeded"}}`, 429},
			{401, `{"error":{"message":"denied"}}`, 401},
			{502, `<p>bad gateway</p>`, 502},
			{200, `{"error":{"message":"hidden failure"}}`, 502},
			{200, `not json`, 502},
			{200, `{"choices":[]}`, 502},
		} {
			h, key, state := newCompat(t)
			state.upstream = func(json.RawMessage) (*http.Response, error) {
				return jsonUpstream(upstream.status, upstream.body), nil
			}
			w := sendCompat(h, "POST", tc.path, tc.body, bearer(key))
			if w.Code != upstream.want {
				t.Fatalf("%s upstream %d/%s got %d %s", tc.path, upstream.status, upstream.body, w.Code, w.Body.String())
			}
			if strings.HasPrefix(tc.path, "/v1/messages") && !strings.Contains(w.Body.String(), `"type":"error"`) {
				t.Fatalf("%s error body not anthropic shape: %s", tc.path, w.Body.String())
			}
			if !strings.HasPrefix(tc.path, "/v1/messages") && !strings.Contains(w.Body.String(), `"error"`) {
				t.Fatalf("%s error body missing error: %s", tc.path, w.Body.String())
			}
			if upstream.status == 429 && (len(state.limited) != 1 || state.limited[0] != "rq-1") {
				t.Fatalf("429 did not release reservation: %v", state.limited)
			}
		}
	}
}

func TestCompatStreamingErrorsAndInterruption(t *testing.T) {
	for _, tc := range []struct {
		path, body string
		success    string
	}{
		{"/v1/responses", `{"model":"model","max_output_tokens":64,"input":"hi","stream":true}`, "response.completed"},
		{"/v1/messages", `{"model":"model","max_tokens":64,"messages":[{"role":"user","content":"hi"}],"stream":true}`, "message_stop"},
	} {
		for _, upstream := range []struct {
			name string
			body string
		}{
			{"truncated", sseLine(map[string]any{"id": "c", "model": "up/model", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "partial"}, "finish_reason": nil}}})},
			{"error_chunk", sseLine(map[string]any{"id": "c", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "partial"}, "finish_reason": nil}}}) + sseLine(map[string]any{"error": map[string]any{"message": "boom"}})},
			{"malformed", sseLine(map[string]any{"id": "c", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "partial"}, "finish_reason": nil}}}) + "data: {bad\n\n"},
			{"type_error", sseLine(map[string]any{"id": "c", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "partial"}, "finish_reason": nil}}}) + sseLine(map[string]any{"type": "error", "message": "upstream exploded"})},
		} {
			h, key, state := newCompat(t)
			state.upstream = func(json.RawMessage) (*http.Response, error) {
				return streamUpstream(upstream.body), nil
			}
			w := sendCompat(h, "POST", tc.path, tc.body, bearer(key))
			if w.Code != 200 || !strings.Contains(w.Body.String(), "event: error") {
				t.Fatalf("%s/%s expected sse error got %d %s", tc.path, upstream.name, w.Code, w.Body.String())
			}
			if strings.Contains(w.Body.String(), tc.success) {
				t.Fatalf("%s/%s disguised failure as success: %s", tc.path, upstream.name, w.Body.String())
			}
			events := parseSSE(t, w.Body.String())
			if events[len(events)-1].name != "error" {
				t.Fatalf("%s/%s last event %q", tc.path, upstream.name, events[len(events)-1].name)
			}
		}
		h, key, state := newCompat(t)
		state.upstream = func(json.RawMessage) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(iotest.ErrReader(fmt.Errorf("broken pipe")))}, nil
		}
		w := sendCompat(h, "POST", tc.path, tc.body, bearer(key))
		if w.Code != 502 || strings.Contains(w.Body.String(), tc.success) {
			t.Fatalf("%s read failure before stream got %d %s", tc.path, w.Code, w.Body.String())
		}
		state.upstream = func(json.RawMessage) (*http.Response, error) {
			first := sseLine(map[string]any{"id": "c", "model": "up/model", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "partial"}, "finish_reason": nil}}})
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(&failAfterReader{data: []byte(first)})}, nil
		}
		w = sendCompat(h, "POST", tc.path, tc.body, bearer(key))
		if w.Code != 200 || !strings.Contains(w.Body.String(), "event: error") || strings.Contains(w.Body.String(), tc.success) {
			t.Fatalf("%s midstream read failure got %d %s", tc.path, w.Code, w.Body.String())
		}
	}
	h, key, state := newCompat(t)
	state.upstream = func(json.RawMessage) (*http.Response, error) {
		return jsonUpstream(200, `{"id":"c","model":"up/model","choices":[{"index":0,"message":{"role":"assistant","content":"x","tool_calls":[{"id":"c1","type":"function","function":{"name":"Bash","arguments":"{bad"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`), nil
	}
	w := sendCompat(h, "POST", "/v1/messages", messagesRequestBody(), bearer(key))
	if w.Code != 502 {
		t.Fatalf("malformed tool arguments disguised: %d %s", w.Code, w.Body.String())
	}
	h, key, state = newCompat(t)
	state.upstream = func(json.RawMessage) (*http.Response, error) {
		stream := sseLine(map[string]any{"id": "c", "model": "up/model", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "cut"}, "finish_reason": nil}}}) +
			sseLine(map[string]any{"id": "c", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "length"}}}) +
			"data: [DONE]\n\n"
		return streamUpstream(stream), nil
	}
	w = sendCompat(h, "POST", "/v1/responses", `{"model":"model","max_output_tokens":64,"input":"hi","stream":true}`, bearer(key))
	if w.Code != 200 {
		t.Fatalf("incomplete stream status %d %s", w.Code, w.Body.String())
	}
	events := parseSSE(t, w.Body.String())
	last := events[len(events)-1]
	if last.name != "response.incomplete" || last.data["response"].(map[string]any)["status"] != "incomplete" {
		t.Fatalf("incomplete stream terminal %#v", last)
	}
}
func TestRealCLIRequests(t *testing.T) {
	t.Run("codex_responses", func(t *testing.T) {
		h, key, state := newCompat(t)
		state.station.Models["up/ok"] = true
		state.upstream = func(raw json.RawMessage) (*http.Response, error) {
			body := forwardedMap(t, raw)
			assertForwardedMessages(t, body, "up/ok")
			if body["model"] != "up/ok" || body["tool_choice"] != "auto" || body["parallel_tool_calls"] != true || body["max_tokens"].(float64) != maxOutputTokens {
				t.Fatalf("forwarded codex options %#v", body)
			}
			msgs := body["messages"].([]any)
			if len(msgs) != 2 || msgs[0].(map[string]any)["role"] != "system" || msgs[0].(map[string]any)["content"] != "dev" || msgs[1].(map[string]any)["role"] != "user" || msgs[1].(map[string]any)["content"] != "hi" {
				t.Fatalf("forwarded codex messages %#v", msgs)
			}
			tools := body["tools"].([]any)
			if len(tools) != 1 {
				t.Fatalf("forwarded codex tools %#v", tools)
			}
			tool := tools[0].(map[string]any)
			if tool["type"] != "function" || tool["function"].(map[string]any)["name"] != "exec_command" {
				t.Fatalf("forwarded codex tool %#v", tool)
			}
			stream := sseLine(map[string]any{"id": "chatcmpl-codex", "created": 7, "model": "up/ok", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "done"}, "finish_reason": nil}}}) +
				sseLine(map[string]any{"id": "chatcmpl-codex", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}}}) +
				sseLine(map[string]any{"id": "chatcmpl-codex", "choices": []any{}, "usage": map[string]any{"prompt_tokens": 5, "completion_tokens": 2, "total_tokens": 7}}) +
				"data: [DONE]\n\n"
			return streamUpstream(stream), nil
		}
		req := `{"model":"ok","stream":true,"input":[{"type":"message","role":"developer","content":[{"type":"input_text","text":"dev"}]},{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],"tools":[{"type":"function","name":"exec_command","parameters":{"type":"object"}},{"type":"namespace","name":"message_user","tools":[{"type":"function","name":"ask","parameters":{"type":"object"}}]},{"type":"web_search"}],"tool_choice":"auto","parallel_tool_calls":true,"store":false}`
		w := &flushRecorder{ResponseRecorder: httptest.NewRecorder()}
		callHandler(h, "POST", "/v1/responses", req, bearer(key), w)
		if w.Code != 200 || w.Header().Get("Content-Type") != "text/event-stream" {
			t.Fatalf("codex default got %d %v %s", w.Code, w.Header(), w.Body.String())
		}
		if strings.Contains(w.Body.String(), "up/") {
			t.Fatalf("internal model leaked: %s", w.Body.String())
		}
		events := parseSSE(t, w.Body.String())
		final := events[len(events)-1]
		if final.name != "response.completed" {
			t.Fatalf("codex terminal %#v", final)
		}
		resp := final.data["response"].(map[string]any)
		if resp["model"] != "ok" || resp["usage"].(map[string]any)["total_tokens"].(float64) != 7 {
			t.Fatalf("codex response %#v", resp)
		}
	})
	t.Run("claude_messages", func(t *testing.T) {
		h, key, state := newCompat(t)
		state.station.Models["up/ok"] = true
		state.upstream = func(raw json.RawMessage) (*http.Response, error) {
			body := forwardedMap(t, raw)
			assertForwardedMessages(t, body, "up/ok")
			if body["model"] != "up/ok" || body["max_tokens"].(float64) != 32000 || body["stream"] != true {
				t.Fatalf("forwarded claude options %#v", body)
			}
			msgs := body["messages"].([]any)
			if len(msgs) != 3 {
				t.Fatalf("forwarded claude messages %#v", msgs)
			}
			for i, want := range []struct{ role, content string }{{"system", "sys"}, {"user", "hi"}, {"system", "reminder"}} {
				msg := msgs[i].(map[string]any)
				if msg["role"] != want.role || msg["content"] != want.content {
					t.Fatalf("claude message %d %#v", i, msgs)
				}
			}
			stream := sseLine(map[string]any{"id": "chatcmpl-claude", "model": "up/ok", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "ok"}, "finish_reason": nil}}}) +
				sseLine(map[string]any{"id": "chatcmpl-claude", "model": "up/ok", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}}}) +
				sseLine(map[string]any{"id": "chatcmpl-claude", "choices": []any{}, "usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 4, "total_tokens": 14, "prompt_tokens_details": map[string]any{"cached_tokens": 3}}}) +
				"data: [DONE]\n\n"
			return streamUpstream(stream), nil
		}
		req := `{"model":"ok","max_tokens":32000,"stream":true,"system":[{"type":"text","text":"sys"}],"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]},{"role":"system","content":[{"type":"text","text":"reminder"}]}]}`
		w := &flushRecorder{ResponseRecorder: httptest.NewRecorder()}
		callHandler(h, "POST", "/v1/messages?beta=true", req, map[string]string{"X-Api-Key": key}, w)
		if w.Code != 200 || w.Header().Get("Content-Type") != "text/event-stream" {
			t.Fatalf("claude default got %d %v %s", w.Code, w.Header(), w.Body.String())
		}
		if strings.Contains(w.Body.String(), "up/") {
			t.Fatalf("internal model leaked: %s", w.Body.String())
		}
		events := parseSSE(t, w.Body.String())
		if events[0].name != "message_start" || events[len(events)-1].name != "message_stop" {
			t.Fatalf("claude terminal %#v", events)
		}
		start := events[0].data["message"].(map[string]any)
		if start["model"] != "ok" {
			t.Fatalf("claude start model %#v", start)
		}
		var usage map[string]any
		for _, ev := range events {
			if ev.name == "message_delta" {
				usage = ev.data["usage"].(map[string]any)
			}
		}
		if usage["input_tokens"].(float64) != 7 || usage["cache_read_input_tokens"].(float64) != 3 || usage["output_tokens"].(float64) != 4 {
			t.Fatalf("claude usage %#v", usage)
		}
	})
}

func TestCompatCLIPropertyInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(101))
	for i := 0; i < 16; i++ {
		h, key, state := newCompat(t)
		stream := i%2 == 0
		mode := rng.Intn(3)
		reqTools := []any{
			map[string]any{"type": "function", "name": "exec_command", "parameters": map[string]any{"type": "object"}},
			map[string]any{"type": "web_search"},
			map[string]any{"type": "namespace", "name": "message_user", "tools": []any{map[string]any{"type": "function", "name": "ask", "parameters": map[string]any{"type": "object"}}}},
		}
		expectedTools := map[string]bool{"exec_command": true}
		choice := any("auto")
		switch mode {
		case 1:
			reqTools = append(reqTools, map[string]any{"type": "custom", "name": "apply_patch"})
			expectedTools["apply_patch"] = true
			choice = map[string]any{"type": "custom", "name": "apply_patch"}
		case 2:
			reqTools = append(reqTools, map[string]any{"type": "file_search"})
			choice = map[string]any{"type": "function", "name": "exec_command"}
		}
		prompt, completion, cached, reasoning := 10+i, 3+i, i%4, 1+i%3
		state.upstream = func(raw json.RawMessage) (*http.Response, error) {
			body := forwardedMap(t, raw)
			assertForwardedMessages(t, body)
			if body["model"] != "up/model" {
				t.Fatalf("route not applied %#v", body)
			}
			tools, _ := body["tools"].([]any)
			if len(tools) != len(expectedTools) {
				t.Fatalf("forwarded tools %#v", tools)
			}
			for _, rawTool := range tools {
				tool := rawTool.(map[string]any)
				name := tool["function"].(map[string]any)["name"].(string)
				if tool["type"] != "function" || !expectedTools[name] {
					t.Fatalf("unsupported tool forwarded %#v", tool)
				}
			}
			if body["tool_choice"] == nil {
				t.Fatalf("tool choice dropped %#v", body)
			}
			usage := map[string]any{"prompt_tokens": prompt, "completion_tokens": completion, "total_tokens": prompt + completion, "prompt_tokens_details": map[string]any{"cached_tokens": cached}, "completion_tokens_details": map[string]any{"reasoning_tokens": reasoning}}
			if stream {
				body := sseLine(map[string]any{"id": "chatcmpl-p", "created": 9, "model": "up/model", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "p"}, "finish_reason": nil}}}) +
					sseLine(map[string]any{"id": "chatcmpl-p", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}}}) +
					sseLine(map[string]any{"id": "chatcmpl-p", "choices": []any{}, "usage": usage}) +
					"data: [DONE]\n\n"
				return streamUpstream(body), nil
			}
			reply, _ := json.Marshal(map[string]any{"id": "chatcmpl-p", "created": 9, "model": "up/model", "choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "p"}, "finish_reason": "stop"}}, "usage": usage})
			return jsonUpstream(200, string(reply)), nil
		}
		req := map[string]any{"model": "model", "stream": stream, "store": false, "parallel_tool_calls": true, "input": []any{map[string]any{"type": "message", "role": "developer", "content": []any{map[string]any{"type": "input_text", "text": "dev"}}}, map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "hi"}}}}, "tools": reqTools, "tool_choice": choice}
		data, _ := json.Marshal(req)
		w := &flushRecorder{ResponseRecorder: httptest.NewRecorder()}
		callHandler(h, "POST", "/v1/responses", string(data), bearer(key), w)
		if w.Code != 200 || state.reserveCalls != 1 || state.chatCalls != 1 {
			t.Fatalf("run %d got %d calls %d %d %s", i, w.Code, state.reserveCalls, state.chatCalls, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "up/") {
			t.Fatalf("run %d leaked internal model %s", i, w.Body.String())
		}
		var gotUsage map[string]any
		if stream {
			events := parseSSE(t, w.Body.String())
			last := events[len(events)-1]
			if last.name != "response.completed" {
				t.Fatalf("run %d terminal %#v", i, last)
			}
			gotUsage = last.data["response"].(map[string]any)["usage"].(map[string]any)
		} else {
			var resp map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp["model"] != "model" {
				t.Fatalf("run %d model %#v", i, resp)
			}
			gotUsage = resp["usage"].(map[string]any)
		}
		if gotUsage["input_tokens"].(float64) != float64(prompt) || gotUsage["output_tokens"].(float64) != float64(completion) || gotUsage["total_tokens"].(float64) != float64(prompt+completion) || gotUsage["input_tokens_details"].(map[string]any)["cached_tokens"].(float64) != float64(cached) || gotUsage["output_tokens_details"].(map[string]any)["reasoning_tokens"].(float64) != float64(reasoning) {
			t.Fatalf("run %d usage %#v", i, gotUsage)
		}
	}
	for i := 0; i < 16; i++ {
		h, key, state := newCompat(t)
		stream := i%2 == 0
		prompt, completion, cached := 12+i, 5+i, i%5
		state.upstream = func(raw json.RawMessage) (*http.Response, error) {
			body := forwardedMap(t, raw)
			assertForwardedMessages(t, body)
			if body["model"] != "up/model" || body["max_tokens"].(float64) != 32000 {
				t.Fatalf("claude options %#v", body)
			}
			msgs := body["messages"].([]any)
			if len(msgs) != 3 {
				t.Fatalf("claude messages %#v", msgs)
			}
			for j, want := range []struct{ role, content string }{{"system", "sys"}, {"user", "hi"}, {"system", "reminder"}} {
				msg := msgs[j].(map[string]any)
				if msg["role"] != want.role || msg["content"] != want.content {
					t.Fatalf("claude msg %d %#v", j, msgs)
				}
			}
			usage := map[string]any{"prompt_tokens": prompt, "completion_tokens": completion, "total_tokens": prompt + completion, "prompt_tokens_details": map[string]any{"cached_tokens": cached}}
			if stream {
				body := sseLine(map[string]any{"id": "chatcmpl-c", "model": "up/model", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "c"}, "finish_reason": nil}}}) +
					sseLine(map[string]any{"id": "chatcmpl-c", "model": "up/model", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}}}) +
					sseLine(map[string]any{"id": "chatcmpl-c", "choices": []any{}, "usage": usage}) +
					"data: [DONE]\n\n"
				return streamUpstream(body), nil
			}
			reply, _ := json.Marshal(map[string]any{"id": "chatcmpl-c", "model": "up/model", "choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "c"}, "finish_reason": "stop"}}, "usage": usage})
			return jsonUpstream(200, string(reply)), nil
		}
		req := map[string]any{"model": "model", "max_tokens": 32000, "stream": stream, "system": []any{map[string]any{"type": "text", "text": "sys", "cache_control": map[string]any{"type": "ephemeral"}}}, "messages": []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "hi"}}}, map[string]any{"role": "system", "content": []any{map[string]any{"type": "text", "text": "reminder"}}}}}
		data, _ := json.Marshal(req)
		w := &flushRecorder{ResponseRecorder: httptest.NewRecorder()}
		callHandler(h, "POST", "/v1/messages?beta=true", string(data), map[string]string{"X-Api-Key": key}, w)
		if w.Code != 200 || state.reserveCalls != 1 || state.chatCalls != 1 {
			t.Fatalf("claude run %d got %d calls %d %d %s", i, w.Code, state.reserveCalls, state.chatCalls, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "up/") {
			t.Fatalf("claude run %d leaked internal model %s", i, w.Body.String())
		}
		var gotUsage map[string]any
		if stream {
			events := parseSSE(t, w.Body.String())
			if events[0].name != "message_start" || events[len(events)-1].name != "message_stop" {
				t.Fatalf("claude run %d events %#v", i, events)
			}
			for _, ev := range events {
				if ev.name == "message_delta" {
					gotUsage = ev.data["usage"].(map[string]any)
				}
			}
		} else {
			var resp map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp["model"] != "model" {
				t.Fatalf("claude run %d model %#v", i, resp)
			}
			gotUsage = resp["usage"].(map[string]any)
		}
		if gotUsage["input_tokens"].(float64) != float64(prompt-cached) || gotUsage["output_tokens"].(float64) != float64(completion) {
			t.Fatalf("claude run %d usage %#v", i, gotUsage)
		}
		if cached > 0 && gotUsage["cache_read_input_tokens"].(float64) != float64(cached) {
			t.Fatalf("claude run %d cached usage %#v", i, gotUsage)
		}
	}
}

func TestResponsesUnsupportedToolSelection(t *testing.T) {
	tools := `[{"type":"function","name":"exec_command","parameters":{"type":"object"}},{"type":"namespace","name":"message_user","tools":[{"type":"function","name":"ask","parameters":{"type":"object"}}]},{"type":"web_search"}]`
	for _, tc := range []struct {
		name, tools, choice string
		status              int
		wantTools           int
	}{
		{"auto", tools, `"auto"`, 200, 1},
		{"supported_function", tools, `{"type":"function","name":"exec_command"}`, 200, 1},
		{"web_search", tools, `{"type":"web_search"}`, 400, 0},
		{"namespace", tools, `{"type":"namespace","name":"message_user"}`, 400, 0},
		{"namespaced_function", tools, `{"type":"function","name":"ask"}`, 400, 0},
		{"builtin_only_auto", `[{"type":"web_search"}]`, `"auto"`, 200, 0},
		{"builtin_only_required", `[{"type":"web_search"}]`, `"required"`, 400, 0},
	} {
		h, key, state := newCompat(t)
		state.upstream = func(raw json.RawMessage) (*http.Response, error) {
			body := forwardedMap(t, raw)
			list, _ := body["tools"].([]any)
			if len(list) != tc.wantTools {
				t.Fatalf("%s forwarded tools %#v", tc.name, body["tools"])
			}
			return jsonUpstream(200, `{"id":"c","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`), nil
		}
		body := fmt.Sprintf(`{"model":"model","max_output_tokens":64,"input":"hi","tools":%s,"tool_choice":%s}`, tc.tools, tc.choice)
		w := sendCompat(h, "POST", "/v1/responses", body, bearer(key))
		if w.Code != tc.status {
			t.Fatalf("%s expected %d got %d %s", tc.name, tc.status, w.Code, w.Body.String())
		}
		if tc.status == 400 && (state.reserveCalls != 0 || state.chatCalls != 0) {
			t.Fatalf("%s rejected after billing/upstream", tc.name)
		}
		if tc.status == 200 && (state.reserveCalls != 1 || state.chatCalls != 1) {
			t.Fatalf("%s not forwarded once", tc.name)
		}
	}
}

func TestCompatErrorDoesNotLeakRoute(t *testing.T) {
	for _, tc := range []struct {
		path, body string
	}{
		{"/v1/responses", `{"model":"model","max_output_tokens":64,"input":"hi"}`},
		{"/v1/messages?beta=true", messagesRequestBody()},
	} {
		h, key, state := newCompat(t)
		state.upstream = func(json.RawMessage) (*http.Response, error) {
			return jsonUpstream(429, `{"error":{"message":"model up/model is busy","type":"rate_limit_error"}}`), nil
		}
		w := sendCompat(h, "POST", tc.path, tc.body, bearer(key))
		if w.Code != 429 || !strings.Contains(w.Body.String(), "model is busy") || strings.Contains(w.Body.String(), "up/") {
			t.Fatalf("%s error leaked route: %d %s", tc.path, w.Code, w.Body.String())
		}
		h, key, state = newCompat(t)
		state.upstream = func(json.RawMessage) (*http.Response, error) {
			stream := sseLine(map[string]any{"id": "c", "model": "up/model", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "x"}, "finish_reason": nil}}}) +
				sseLine(map[string]any{"error": map[string]any{"message": "up/model failed"}})
			return streamUpstream(stream), nil
		}
		body := strings.TrimSuffix(tc.body, "}") + `,"stream":true}`
		w = sendCompat(h, "POST", tc.path, body, bearer(key))
		if w.Code != 200 || !strings.Contains(w.Body.String(), "event: error") || strings.Contains(w.Body.String(), "up/") {
			t.Fatalf("%s stream error leaked route: %d %s", tc.path, w.Code, w.Body.String())
		}
	}
}

func TestStreamCompletionAndIdentityProperties(t *testing.T) {
	for _, endpoint := range []struct{ path, body, success string }{
		{"/v1/responses", `{"model":"model","input":"hi","stream":true}`, "response.completed"},
		{"/v1/messages", `{"model":"model","max_tokens":64,"messages":[{"role":"user","content":"hi"}],"stream":true}`, "message_stop"},
	} {
		for _, parts := range []int{0, 1, 3, 17} {
			for _, terminal := range []string{"", "stop", "bad_index", "large_index", "late_content"} {
				h, key, state := newCompat(t)
				var upstream strings.Builder
				for i := 0; i < parts; i++ {
					upstream.WriteString("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"xyz\"}}]}\n\n")
				}
				if terminal == "bad_index" || terminal == "large_index" {
					idx := -1
					if terminal == "large_index" {
						idx = 1000000
					}
					fmt.Fprintf(&upstream, "data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":%d,\"function\":{\"name\":\"noop\",\"arguments\":\"{}\"}}]}}]}\n\n", idx)
				}
				if terminal != "" {
					upstream.WriteString("data: {\"id\":\"late\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
				}
				if terminal == "late_content" {
					upstream.WriteString("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"late\"}}]}\n\n")
				}
				upstream.WriteString("data: {\"choices\":[],\"usage\":{\"prompt_tokens\":2}}\n\ndata: [DONE]\n\n")
				state.upstream = func(json.RawMessage) (*http.Response, error) { return streamUpstream(upstream.String()), nil }
				w := sendCompat(h, "POST", endpoint.path, endpoint.body, bearer(key))
				if terminal != "stop" {
					if strings.Contains(w.Body.String(), endpoint.success) || !strings.Contains(w.Body.String(), "event: error") {
						t.Errorf("invalid terminal accepted %s parts=%d terminal=%q", endpoint.path, parts, terminal)
					}
					continue
				}
				events := parseSSE(t, w.Body.String())
				last := events[len(events)-1]
				if last.name != endpoint.success {
					t.Fatalf("valid stream rejected %s %s", endpoint.path, w.Body.String())
				}
				if endpoint.path == "/v1/responses" {
					first := events[0].data["response"].(map[string]any)
					final := last.data["response"].(map[string]any)
					if first["id"] == "" || first["id"] != final["id"] || first["created_at"] != final["created_at"] {
						t.Errorf("stream identity changed for %d parts", parts)
					}
				}
			}
		}
	}
}

func TestChatTextPartProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(294))
	for n := 1; n <= 32; n++ {
		parts := make([]map[string]any, n)
		var text strings.Builder
		for i := range parts {
			piece := fmt.Sprintf("模型 %d\n\t%q", rng.Int(), i)
			parts[i] = map[string]any{"type": "text", "text": piece}
			text.WriteString(piece)
		}
		for _, extra := range []string{"", "image_url", "input_audio", "missing", "unknown", "extension"} {
			modified := append([]map[string]any{}, parts...)
			if extra != "" {
				part := map[string]any{"type": extra, "text": "other"}
				if extra == "missing" {
					part = map[string]any{"type": "text"}
				}
				if extra == "extension" {
					part = map[string]any{"type": "text", "text": "hi", "other": true}
				}
				modified[rng.Intn(n)] = part
			}
			msgs := []any{map[string]any{"role": "system", "content": "guide"}, map[string]any{"role": "user", "content": modified, "name": "person"}}
			data, _ := json.Marshal(map[string]any{"model": "model", "messages": msgs})
			req := payload(data)
			if req == nil {
				t.Fatal("lost request")
			}
			var got []map[string]any
			if json.Unmarshal(req.fields["messages"], &got) != nil || len(got) != 2 || got[0]["content"] != "guide" || got[1]["name"] != "person" {
				t.Fatal("changed message metadata")
			}
			if extra == "" {
				if got[1]["content"] != text.String() {
					t.Fatalf("text not preserved for %d parts", n)
				}
			} else if _, ok := got[1]["content"].([]any); !ok {
				t.Fatalf("non-text parts bypassed original validation: %s", extra)
			}
		}
	}
}
