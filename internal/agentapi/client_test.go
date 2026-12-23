package agentapi

import (
	"context"
	"encoding/json"
	"io"
	rand "math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

func TestClientIdentificationProperties(t *testing.T) {
	products := map[string]string{
		"codex_cli_rs": ClientCodex, "codex-tui": ClientCodex, "codex": ClientCodex,
		"claude-cli": ClientClaudeCode, "claude-code": ClientClaudeCode,
		"opencode": ClientOpencode, "omp": ClientOMP, "pi": ClientPi,
		"openclaw": ClientOpenClaw, "magpie": ClientMagpie,
		"cursor-agent": ClientCursor, "cursor": ClientCursor,
		"crush": ClientCrush, "continue": ClientContinue, "continue-cli": ClientContinue,
		"aider": ClientAider, "goose": ClientGoose, "qwen": ClientQwen,
		"qwen-code": ClientQwen, "hermes": ClientHermes, "hermes-agent": ClientHermes,
	}
	rng := rand.New(rand.NewPCG(29, 7))
	for product, want := range products {
		for _, suffix := range []string{"", "0.90.0", "1.2.3-beta.1", "12.34.56", "1.2.3+build.7", "1.2.3.4"} {
			r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
			r.Header.Set("User-Agent", product+"/"+suffix+" (test)")
			got, version := IdentifyClient(r)
			if got != want || version != NormalizeClientVersion(suffix) || suffix != "" && version != suffix {
				t.Fatalf("%s/%s -> %q %q", product, suffix, got, version)
			}
		}
		for _, bad := range []string{"../../x", "<script>", strings.Repeat("1", 33), "v1.2.3", "1..2", "abc"} {
			r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
			r.Header.Set("User-Agent", product+"/"+bad)
			got, version := IdentifyClient(r)
			if got != want || version != "" {
				t.Fatalf("bad version %q: %q %q %q", bad, product, got, version)
			}
		}
	}
	nonAgents := []string{
		"", "curl/8.4.0", "Go-http-client/1.1", "python-httpx/0.27.0", "openai-python/1.0",
		"OpenAI/NodeJS 4.0.0", "anthropic-sdk-typescript/0.30", "Anthropic/JS 0.30",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X) AppleWebKit/605.1.15 Chrome/120 Safari/537.36",
		"Mozilla/5.0 (X11; Linux x86_64) opencode/1.2.3", "my-agent/1.2.3", "codex",
		"codex_cli_rs/1.2.3 claude-cli/2.0.0", "Mozilla/5.0 codex_cli_rs/0.90.0",
	}
	for _, ua := range nonAgents {
		r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
		r.Header.Set("User-Agent", ua)
		if got, version := IdentifyClient(r); got != "" || version != "" {
			t.Fatalf("%q misidentified as %q %q", ua, got, version)
		}
	}
	for range 200 {
		var b strings.Builder
		b.WriteString("SDK/")
		for range rng.IntN(64) {
			b.WriteByte(byte(32 + rng.IntN(95)))
		}
		r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
		r.Header.Set("User-Agent", b.String())
		if got, version := IdentifyClient(r); got != "" || version != "" {
			t.Fatalf("random UA %q misidentified as %q %q", b.String(), got, version)
		}
	}
}

func TestClientHeaderWhitelistProperties(t *testing.T) {
	allowed := []string{"codex", "claude-code", "opencode", "omp", "pi", "openclaw", "magpie", "cursor", "crush", "continue", "aider", "goose", "qwen", "hermes"}
	for _, id := range allowed {
		r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
		r.Header.Set("X-Raytone-Client", id)
		r.Header.Set("User-Agent", "codex_cli_rs/0.90.0")
		got, version := IdentifyClient(r)
		if got != id {
			t.Fatalf("%s -> %q", id, got)
		}
		if id == ClientCodex && version != "0.90.0" {
			t.Fatalf("matching version lost: %q", version)
		}
		if id != ClientCodex && version != "" {
			t.Fatalf("foreign version leaked: %q %q", id, version)
		}
	}
	for _, header := range [][]string{
		{"playground"}, {"Playground"}, {"CODEX"}, {"Codex"}, {" codex"}, {"codex "}, {"codex,claude-code"}, {""},
		{"unknown"}, {"codex/0.90.0"}, {"codex", "claude-code"}, {"codex", "codex"},
	} {
		r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
		for _, value := range header {
			r.Header.Add("X-Raytone-Client", value)
		}
		r.Header.Set("User-Agent", "claude-cli/1.2.3")
		if got, version := IdentifyClient(r); got != "" || version != "" {
			t.Fatalf("header %q accepted as %q %q", header, got, version)
		}
	}
}

func TestClientMetadataIsolationAndForwarding(t *testing.T) {
	key, _, err := IssueProbeToken()
	if err != nil {
		t.Fatal(err)
	}
	binding := Binding{Account: "acct", CredentialVersion: "v1", Device: "device"}
	st := Station{Binding: binding, Identity: gateway.Identity{Address: netip.MustParseAddr("192.168.8.10"), Session: "session"}, Active: true, Enabled: true, GatewayKey: "internal", Models: map[string]bool{"model": true}}
	h := NewProbe(func(context.Context, netip.Addr, Digest) (Station, Grant) {
		return st, Grant{Binding: binding, Expires: time.Now().Add(time.Hour)}
	})
	var reserved Station
	h.Reserve = func(_ context.Context, station Station, _ string, raw json.RawMessage) (string, int) {
		reserved = station
		if strings.Contains(string(raw), "codex_cli_rs") || strings.Contains(string(raw), "secret-client-header") {
			t.Fatal("client metadata leaked into request body")
		}
		return "request-1", 0
	}
	var forwardedBody string
	h.chat = func(_ context.Context, _ string, identity gateway.Identity, raw json.RawMessage) (*http.Response, error) {
		forwardedBody = string(raw)
		expected := st.Identity
		expected.Session = "request-1"
		if identity != expected {
			t.Fatal("identity changed")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"}}]}`))}, nil
	}
	for _, tc := range []struct{ path, body, client, version, endpoint string }{
		{"/v1/chat/completions", `{"model":"model","messages":[{"role":"user","content":"hi"}]}`, "codex", "0.90.0", "/v1/chat/completions"},
		{"/v1/responses", `{"model":"model","input":"hi"}`, "", "", "/v1/responses"},
		{"/v1/messages", `{"model":"model","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`, "claude-code", "", "/v1/messages"},
	} {
		r := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body))
		r.RemoteAddr = "192.168.8.10:33221"
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/json")
		if tc.client == "codex" {
			r.Header.Set("User-Agent", "codex_cli_rs/0.90.0")
		} else if tc.client == "claude-code" {
			r.Header.Set("X-Raytone-Client", "claude-code")
			r.Header.Set("User-Agent", "secret-client-header/9.9.9")
		} else {
			r.Header.Set("User-Agent", "curl/8.4.0")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || reserved.Client != tc.client || reserved.ClientVersion != tc.version || reserved.Endpoint != tc.endpoint {
			t.Fatalf("%s got %d reserved %q %q %q body %s", tc.path, w.Code, reserved.Client, reserved.ClientVersion, reserved.Endpoint, w.Body.String())
		}
		if forwardedBody == "" || strings.Contains(forwardedBody, "raytone") || strings.Contains(forwardedBody, "X-Raytone") {
			t.Fatalf("forwarded body changed: %s", forwardedBody)
		}
	}
	st.Client, st.ClientVersion, st.Endpoint = "codex", "9.9.9", "/v1/chat/completions"
	h.Reserve = func(_ context.Context, station Station, _ string, _ json.RawMessage) (string, int) {
		if station.Client != ClientPlayground || station.ClientVersion != "" || station.Endpoint != EndpointPlayground {
			t.Fatalf("playground not isolated: %q %q %q", station.Client, station.ClientVersion, station.Endpoint)
		}
		return "playground-1", 0
	}
	h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"}}]}`))}, nil
	}
	if _, status, code := h.Playground(context.Background(), st, "model", "hi"); status != 200 || code != "" {
		t.Fatalf("playground failed: %d %s", status, code)
	}
}

func TestClientInfoCanonicalProperties(t *testing.T) {
	rng := rand.New(rand.NewPCG(31, 11))
	for range 500 {
		var b strings.Builder
		for range rng.IntN(20) {
			b.WriteByte(byte(32 + rng.IntN(95)))
		}
		raw := "x" + b.String()
		client, version, endpoint := CanonicalClientInfo(raw, raw, raw)
		if client != "" && !clientIDs[client] {
			t.Fatal("unlisted client", client)
		}
		if version != "" && NormalizeClientVersion(version) != version {
			t.Fatal("untrusted version", version)
		}
		if endpoint != "" && NormalizeEndpoint(endpoint) != endpoint {
			t.Fatal("unlisted endpoint", endpoint)
		}
		if client == ClientPlayground && endpoint != EndpointPlayground {
			t.Fatal("playground on api endpoint", endpoint)
		}
		if endpoint == EndpointPlayground && (client != ClientPlayground || version != "") {
			t.Fatal("playground endpoint mislabelled", client, version)
		}
	}
	if c, v, e := CanonicalClientInfo("playground", "1.2.3", "/v1/chat/completions"); c != "" || v != "" || e != "/v1/chat/completions" {
		t.Fatal("playground allowed on api", c, v, e)
	}
	if c, v, e := CanonicalClientInfo("codex", "1.2.3", "/playground"); c != "playground" || v != "" || e != "/playground" {
		t.Fatal("playground path not marked", c, v, e)
	}
	if c, v, e := CanonicalClientInfo("Claude-Code", "1.2.3", "/v1/messages"); c != "claude-code" || v != "1.2.3" || e != "/v1/messages" {
		t.Fatal("normalization failed", c, v, e)
	}
}

func TestObservedClientsAndAmbiguousUserAgents(t *testing.T) {
	for product, want := range map[string]string{"codex_exec/0.178.0": "codex", "claude-cli/2.1.356": "claude-code", "opencode/1.19.6": "opencode", "omp/19.8.9": "omp"} {
		for _, header := range []string{"", want} {
			for _, suffix := range []string{"", " (macOS; arm64)", " (test) sdk/2.0"} {
				r := httptest.NewRequest("POST", "/v1/responses", nil)
				if header != "" {
					r.Header.Set("X-Raytone-Client", header)
				}
				r.Header.Set("User-Agent", product+suffix)
				_, v, _ := strings.Cut(product, "/")
				if got, version := IdentifyClient(r); got != want || version != v {
					t.Errorf("%q with marker %q got %q %q", product, header, got, version)
				}
				r.Header.Add("User-Agent", "claude-cli/9.9.9")
				if got, version := IdentifyClient(r); got != header || version != "" {
					t.Errorf("duplicate User-Agent got %q %q", got, version)
				}
			}
		}
	}
	for _, ua := range []string{"(codex/1.0)", ";codex/1.2", ",omp/1.0", "codex/1.2,omp/2.0", "codex/1.2 (" + strings.Repeat("x", 1024) + ")"} {
		r := httptest.NewRequest("POST", "/v1/responses", nil)
		r.Header.Set("User-Agent", ua)
		if got, version := IdentifyClient(r); got != "" || version != "" {
			t.Errorf("unexpected %q %q", got, version)
		}
	}
	for _, suffix := range []string{"1.2.3-personalData", "1.0+abcdefg", "1.2.rc", "1.2.3-beta..1", "1.0.0+build.7+id"} {
		if NormalizeClientVersion(suffix) != "" {
			t.Errorf("unsafe version %q", suffix)
		}
	}
}
