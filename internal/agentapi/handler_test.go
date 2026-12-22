package agentapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

func request(h *Handler, token, method, url, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, url, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	r.Header.Set("X-Magpie-Session", "fake")
	r.RemoteAddr = "192.168.8.10:33221"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestDeviceGrant(t *testing.T) {
	key, digest, err := IssueProbeToken()
	if err != nil {
		t.Fatal(err)
	}
	binding := Binding{"acct", "a3", "laptop"}
	station := Station{Binding: binding, Identity: gateway.Identity{Address: netip.MustParseAddr("192.168.8.10"), Session: "from-ap"}, Active: true, Enabled: true, GatewayKey: "internal", Models: map[string]bool{"safe": true}}
	grant := Grant{Binding: binding, Expires: time.Now().Add(time.Hour)}
	h := NewProbe(func(_ context.Context, addr netip.Addr, d Digest) (Station, Grant) {
		if addr != station.Identity.Address {
			t.Fatal("untrusted forwarding header used")
		}
		if d != digest {
			return Station{}, Grant{}
		}
		return station, grant
	})
	calls := 0
	h.list = func(_ context.Context, key string, who gateway.Identity) (*http.Response, error) {
		calls++
		if key != "internal" || who != station.Identity {
			t.Fatal("identity was not rebuilt")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"safe","metadata":"private"},{"id":"hidden"}]}`))}, nil
	}
	check := func(status int) {
		t.Helper()
		w := request(h, key, "GET", "/v1/models", "")
		if w.Code != status || strings.Contains(w.Body.String(), "hidden") || strings.Contains(w.Body.String(), "private") || (status == 200 && !strings.Contains(w.Body.String(), `"safe"`)) {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
	check(200)
	station.Active = false
	check(403)
	station.Active = true
	station.Enabled = false
	check(403)
	station.Enabled = true
	for _, bad := range []Binding{{"other", "a3", "laptop"}, {"acct", "a4", "laptop"}, {"acct", "a3", "phone"}} {
		station.Binding = bad
		check(403)
	}
	station.Binding = binding
	grant.Revoked = true
	check(401)
	grant.Revoked = false
	grant.Expires = time.Now().Add(-time.Minute)
	check(401)
	if calls != 1 {
		t.Fatal("denied request reached gateway")
	}
}

func TestChatBoundaries(t *testing.T) {
	key, _, err := IssueProbeToken()
	if err != nil {
		t.Fatal(err)
	}
	b := Binding{"W", "V", "device"}
	st := Station{Binding: b, Identity: gateway.Identity{Address: netip.MustParseAddr("192.168.8.10"), Session: "trusted"}, Active: true, Enabled: true, GatewayKey: "internal", Models: map[string]bool{"ok": true}}
	h := NewProbe(func(context.Context, netip.Addr, Digest) (Station, Grant) {
		return st, Grant{Binding: b, Expires: time.Now().Add(time.Minute)}
	})
	const base = `"model":"ok","messages":[{"role":"user","content":"Hi"}]`
	const path = "/v1/chat/completions"
	count := 0
	h.chat = func(_ context.Context, k string, id gateway.Identity, raw json.RawMessage) (*http.Response, error) {
		count++
		if k != "internal" || id.Session != "trusted" || !strings.Contains(string(raw), `"include_usage":true`) {
			t.Fatal("bad gateway request")
		}
		return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader("rate limited"))}, nil
	}
	for _, tc := range []struct {
		path, body string
		status     int
	}{
		{"/v1/magpie/admin/gateway-keys", `{}`, 404}, {path + "?key=a", `{}`, 404}, {path, `{` + base + `,"model":"other"}`, 400}, {path, `{` + base + `,"provider":"x"}`, 400}, {path, `{` + base + `,"max_tokens":32001}`, 400}, {path, `{` + base + `,"n":2}`, 400}, {path, `{` + base + `} {}`, 400}, {path, strings.Repeat("x", maxAgentRequestBytes+1), 413}, {path, `{` + base + `,"stream":true}`, 429},
	} {
		w := request(h, key, "POST", tc.path, tc.body)
		if w.Code != tc.status || tc.status == 429 && w.Body.String() != "rate limited" {
			t.Fatalf("expected %d got %d %s", tc.status, w.Code, w.Body.String())
		}
	}
	if count != 1 {
		t.Fatal("unexpected upstream request")
	}

	for _, tc := range []struct {
		params, want string
	}{
		{``, `"max_tokens":512`},
		{`,"max_tokens":1`, `"max_tokens":1`},
		{`,"max_tokens":32000,"stream":true`, `"max_tokens":32000`},
		{`,"max_completion_tokens":32000`, `"max_completion_tokens":32000`},
		{`,"max_completion_tokens":32001`, ""},
		{`,"max_tokens":0`, ""},
		{`,"max_tokens":1.5`, ""},
		{`,"max_tokens":32000,"max_completion_tokens":1`, ""},
	} {
		var reserved, forwarded string
		h.Reserve = func(_ context.Context, _ Station, _ string, raw json.RawMessage) (string, int) {
			reserved = string(raw)
			return "rq-test", 0
		}
		h.chat = func(ctx context.Context, _ string, _ gateway.Identity, raw json.RawMessage) (*http.Response, error) {
			forwarded = string(raw)
			if deadline, ok := ctx.Deadline(); !ok || (strings.Contains(tc.want, "32000") && time.Until(deadline) < 29*time.Minute) {
				t.Fatal("missing generation deadline for", tc.params)
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		}
		w := request(h, key, "POST", path, `{`+base+tc.params+`}`)
		if tc.want == "" {
			if w.Code != 400 || reserved != "" || forwarded != "" {
				t.Errorf("invalid budget %s got %d, reserved %q, sent %q", tc.params, w.Code, reserved, forwarded)
			}
		} else if w.Code != 200 || reserved != forwarded || !strings.Contains(forwarded, tc.want) || strings.Count(forwarded, `"max_`) != 1 {
			t.Errorf("expected %s, got %d, reserved %q, sent %q", tc.want, w.Code, reserved, forwarded)
		}
	}
}

func TestChatExtensions(t *testing.T) {
	const base = `{"model":"glm-5.3","messages":[{"role":"user","content":"hello"}],"max_tokens":32000,"stream":true,`
	const extra = `"prompt_cache_key":"session","reasoning_effort":"low","future_agent":{"mode":[true,9007199254740993]},"stream_options":{"include_usage":false,"include_obfuscation":false}`
	chat := payload([]byte(base + extra + "}"))
	if chat == nil || chat.model != "glm-5.3" || chat.output != 32000 || !chat.stream {
		t.Fatal("lost chat settings")
	}
	for field, want := range map[string]string{
		"prompt_cache_key": `"session"`,
		"reasoning_effort": `"low"`,
		"future_agent":     `{"mode":[true,9007199254740993]}`,
		"stream_options":   `{"include_obfuscation":false,"include_usage":true}`,
	} {
		if got := string(chat.fields[field]); got != want {
			t.Errorf("%s = %s, want %s", field, got, want)
		}
	}
	for _, bad := range []string{
		`"future_agent":"a","future_agent":"b"`,
		`"MODEL":"other"`, `"Max_Tokens":90000`, `"baseURL":"https://other.invalid"`,
		`"prompt_cache_key":"session","provider":"other"`, `"extra_headers":{}`,
	} {
		if payload([]byte(base+bad+"}")) != nil {
			t.Errorf("unexpectedly accepted %s", bad)
		}
	}
}

func TestUpstreamResponses(t *testing.T) {
	key, _, err := IssueProbeToken()
	if err != nil {
		t.Fatal(err)
	}
	b := Binding{"acct", "wifi", "laptop"}
	st := Station{Binding: b, Identity: gateway.Identity{Address: netip.MustParseAddr("192.168.8.10"), Session: "trusted"}, Active: true, Enabled: true, GatewayKey: "internal", Models: map[string]bool{"one/model": true}}
	h := NewProbe(func(context.Context, netip.Addr, Digest) (Station, Grant) {
		return st, Grant{Binding: b, Expires: time.Now().Add(time.Hour)}
	})
	h.Reserve = func(context.Context, Station, string, json.RawMessage) (string, int) {
		return "request-1", 0
	}
	var limited []string
	h.RateLimited = func(id string) { limited = append(limited, id) }
	for _, tc := range []struct {
		code      int
		typ, body string
	}{
		{201, "application/json; charset=utf-8", " { \"model\": \"source/model\", \"x\": 1.00 }\r\n"},
		{204, "", ""},
		{401, "application/problem+json", "{\"error\":{\"message\":\"denied\"}}\n"},
		{422, "text/plain; charset=UTF-8", "参数无效\r\n"},
		{429, "application/json", "{\"retry\": 30}"},
		{502, "text/html", "<p>gateway timeout</p>"},
		{529, "text/plain", "overloaded"},
	} {
		reply := func() *http.Response {
			return &http.Response{StatusCode: tc.code, Header: http.Header{"Content-Type": {tc.typ}, "Retry-After": {"30"}, "X-Request-Id": {"req-17"}, "X-Ratelimit-Remaining-Tokens": {"0"}, "X-Magpie-Session": {"internal"}, "Set-Cookie": {"private"}, "Connection": {"close"}}, Body: io.NopCloser(strings.NewReader(tc.body))}
		}
		h.list = func(context.Context, string, gateway.Identity) (*http.Response, error) { return reply(), nil }
		h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
			return reply(), nil
		}
		check := func(w *httptest.ResponseRecorder) {
			t.Helper()
			if w.Code != tc.code || w.Body.String() != tc.body || w.Header().Get("Content-Type") != tc.typ || w.Header().Get("Retry-After") != "30" || w.Header().Get("X-Request-ID") != "req-17" || w.Header().Get("X-RateLimit-Remaining-Tokens") != "0" {
				t.Errorf("unexpected relay of %d: %d %q %v", tc.code, w.Code, w.Body.String(), w.Header())
			}
			for _, header := range []string{"X-Magpie-Session", "Set-Cookie", "Connection"} {
				if w.Header().Get(header) != "" {
					t.Error("leaked header", header)
				}
			}
		}
		check(request(h, key, "POST", "/v1/chat/completions", "{\"model\":\"model\",\"messages\":[{\"role\":\"user\"}]}"))
		if tc.code >= 400 {
			check(request(h, key, "GET", "/v1/models", ""))
		}
	}
	if len(limited) != 1 || limited[0] != "request-1" {
		t.Fatalf("only a chat 429 should release its own reservation: %v", limited)
	}
}
