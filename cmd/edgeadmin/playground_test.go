package main

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
)

type fakePlayground struct {
	calls    int
	station  agentapi.Station
	model    string
	prompt   string
	reply    agentapi.PlaygroundReply
	status   int
	code     string
	httpHits int
}

func (f *fakePlayground) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.httpHits++
	w.WriteHeader(http.StatusTeapot)
}

func (f *fakePlayground) Playground(_ context.Context, st agentapi.Station, model, prompt string) (agentapi.PlaygroundReply, int, string) {
	f.calls++
	f.station, f.model, f.prompt = st, model, prompt
	status := f.status
	if status == 0 {
		status = http.StatusOK
	}
	return f.reply, status, f.code
}

func playgroundValidStation() agentapi.Station {
	st := validSetupStation()
	st.Identity.Address = netip.MustParseAddr("192.168.8.33")
	return st
}

func playgroundTestRequest(body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/playground", strings.NewReader(body))
	r.Host = lanAddress
	r.RemoteAddr = "192.168.8.33:40200"
	r.Header.Set("Origin", lanOrigin)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Edge-Playground", "0123456789abcdef0123456789abcdef0123")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Sec-Fetch-Mode", "cors")
	r.Header.Set("Sec-Fetch-Dest", "empty")
	r.Header.Set("Referer", lanURL)
	return r
}

func servePlaygroundHTTP(verify playgroundVerify, api http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	playgroundHandler(verify, api).ServeHTTP(w, r)
	return w
}

func playgroundHandler(verify playgroundVerify, api http.Handler) http.Handler {
	sender, _ := api.(playgroundSender)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, ok := lanPeer(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		servePlayground(w, r, peer, verify, sender)
	})
}

func playgroundVerifyStation(calls *int, proof string) playgroundVerify {
	return func(ctx context.Context, peer netip.Addr, got string) (agentapi.Station, int, string) {
		if calls != nil {
			*calls++
		}
		if peer != netip.MustParseAddr("192.168.8.33") || got != proof || ctx.Err() != nil {
			return agentapi.Station{}, http.StatusForbidden, "not_authorized"
		}
		return playgroundValidStation(), 0, ""
	}
}

func TestPlaygroundHandlerAcceptsBoundSameOriginRequest(t *testing.T) {
	proof := "0123456789abcdef0123456789abcdef0123"
	api := &fakePlayground{reply: agentapi.PlaygroundReply{Text: "回复 <script>alert(1)</script>", Usage: &agentapi.PlaygroundUsage{PromptTokens: 2, CompletionTokens: 3, TotalTokens: 5}}}
	verifyCalls := 0
	w := servePlaygroundHTTP(playgroundVerifyStation(&verifyCalls, proof), api, playgroundTestRequest(`{"model":"model-a","prompt":"为什么？"}`))
	if w.Code != http.StatusOK || verifyCalls != 1 || api.calls != 1 || api.httpHits != 0 {
		t.Fatalf("unexpected success: %d verify=%d sender=%d http=%d", w.Code, verifyCalls, api.calls, api.httpHits)
	}
	if api.station.Account != "private-account" || api.station.Identity.Session != "session-1" || api.model != "model-a" || api.prompt != "为什么？" {
		t.Fatalf("wrong captured call: %+v %q %q", api.station, api.model, api.prompt)
	}
	var out map[string]any
	if json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out) != 2 || out["text"] != "回复 <script>alert(1)</script>" {
		t.Fatalf("unexpected response: %s", w.Body.String())
	}
	usage, ok := out["usage"].(map[string]any)
	if !ok || usage["prompt_tokens"] != float64(2) || usage["completion_tokens"] != float64(3) || usage["total_tokens"] != float64(5) {
		t.Fatalf("unexpected usage: %v", out["usage"])
	}
	if strings.Contains(w.Body.String(), "<script>") {
		t.Fatal("untrusted text was rendered as HTML")
	}
	for _, header := range []string{"Cache-Control", "X-Content-Type-Options", "Referrer-Policy", "Cross-Origin-Resource-Policy", "Content-Security-Policy", "Content-Type"} {
		if w.Header().Get(header) == "" {
			t.Fatal("missing security header", header)
		}
	}
	if w.Header().Get("Cache-Control") != "private, no-store" || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatal("wrong response headers")
	}
	api2 := &fakePlayground{reply: agentapi.PlaygroundReply{Text: "ok"}}
	optional := playgroundTestRequest(`{"model":"model-a","prompt":"问题"}`)
	optional.Header.Del("Sec-Fetch-Site")
	optional.Header.Del("Sec-Fetch-Mode")
	optional.Header.Del("Sec-Fetch-Dest")
	optional.Header.Del("Referer")
	optional.Header.Set("Content-Type", "application/json; charset=utf-8")
	if out := servePlaygroundHTTP(playgroundVerifyStation(nil, proof), api2, optional); out.Code != http.StatusOK || api2.calls != 1 {
		t.Fatalf("optional fetch metadata rejected valid request: %d", out.Code)
	}
}

func TestPlaygroundHandlerRejectsInvalidAndCrossSiteRequests(t *testing.T) {
	const body = `{"model":"model-a","prompt":"问题"}`
	cases := []struct {
		name   string
		body   string
		edit   func(*http.Request)
		status int
	}{
		{"public-peer", body, func(r *http.Request) { r.RemoteAddr = "8.8.8.8:1234" }, 404},
		{"other-subnet", body, func(r *http.Request) { r.RemoteAddr = "192.168.9.2:1234" }, 404},
		{"bad-peer", body, func(r *http.Request) { r.RemoteAddr = "bad" }, 404},
		{"tls", body, func(r *http.Request) { r.TLS = &tls.ConnectionState{} }, 404},
		{"wrong-host", body, func(r *http.Request) { r.Host = "evil.example" }, 404},
		{"absolute-url", body, func(r *http.Request) { r.URL = &url.URL{Scheme: "http", Host: lanAddress, Path: "/playground"} }, 404},
		{"wrong-method", body, func(r *http.Request) { r.Method = http.MethodGet; r.Body = http.NoBody; r.ContentLength = 0 }, 405},
		{"query", body, func(r *http.Request) { r.URL.RawQuery = "x=1" }, 404},
		{"missing-origin", body, func(r *http.Request) { r.Header.Del("Origin") }, 403},
		{"duplicate-origin", body, func(r *http.Request) { r.Header.Add("Origin", "http://evil.example") }, 403},
		{"duplicate-origin-same", body, func(r *http.Request) { r.Header.Add("Origin", lanOrigin) }, 403},
		{"cross-origin", body, func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }, 404},
		{"cross-port-origin", body, func(r *http.Request) { r.Header.Set("Origin", "http://"+management) }, 404},
		{"https-origin", body, func(r *http.Request) { r.Header.Set("Origin", "https://"+lanAddress) }, 404},
		{"cross-site", body, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		{"same-site", body, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") }, 403},
		{"fetch-mode", body, func(r *http.Request) { r.Header.Set("Sec-Fetch-Mode", "navigate") }, 403},
		{"fetch-dest", body, func(r *http.Request) { r.Header.Set("Sec-Fetch-Dest", "document") }, 403},
		{"purpose", body, func(r *http.Request) { r.Header.Set("Purpose", "prefetch") }, 403},
		{"sec-purpose", body, func(r *http.Request) { r.Header.Set("Sec-Purpose", "prefetch") }, 403},
		{"evil-referer", body, func(r *http.Request) { r.Header.Set("Referer", "http://evil.example/") }, 403},
		{"referer-userinfo", body, func(r *http.Request) { r.Header.Set("Referer", "http://user@"+lanAddress+"/") }, 403},
		{"referer-https", body, func(r *http.Request) { r.Header.Set("Referer", "https://"+lanAddress+"/") }, 403},
		{"wrong-content-type", body, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, 415},
		{"missing-content-type", body, func(r *http.Request) { r.Header.Del("Content-Type") }, 415},
		{"duplicate-content-type", body, func(r *http.Request) { r.Header.Add("Content-Type", "application/json") }, 415},
		{"content-encoding", body, func(r *http.Request) { r.Header.Set("Content-Encoding", "gzip") }, 415},
		{"empty-content-encoding", body, func(r *http.Request) { r.Header.Add("Content-Encoding", "") }, 415},
		{"missing-proof", body, func(r *http.Request) { r.Header.Del("X-Edge-Playground") }, 401},
		{"short-proof", body, func(r *http.Request) { r.Header.Set("X-Edge-Playground", "short") }, 401},
		{"duplicate-proof", body, func(r *http.Request) { r.Header.Add("X-Edge-Playground", "duplicate-value-0123456789abcdef") }, 401},
		{"too-large-body", strings.Repeat("x", playgroundBodyLimit+1), nil, 413},
		{"invalid-json", "{", nil, 400},
		{"invalid-utf8", "{\"model\":\"model-a\",\"prompt\":\"\xff\"}", nil, 400},
		{"array-json", "[]", nil, 400},
		{"unknown-field", `{"model":"model-a","prompt":"q","provider":"evil"}`, nil, 400},
		{"duplicate-model", `{"model":"model-a","model":"model-b","prompt":"q"}`, nil, 400},
		{"duplicate-prompt", `{"model":"model-a","prompt":"q","prompt":"r"}`, nil, 400},
		{"missing-prompt", `{"model":"model-a"}`, nil, 400},
		{"missing-model", `{"prompt":"q"}`, nil, 400},
		{"null-prompt", `{"model":"model-a","prompt":null}`, nil, 400},
		{"number-prompt", `{"model":"model-a","prompt":5}`, nil, 400},
		{"whitespace-prompt", `{"model":"model-a","prompt":"  \n"}`, nil, 400},
		{"long-prompt", `{"model":"model-a","prompt":"` + strings.Repeat("天", 2001) + `"}`, nil, 400},
		{"empty-model", `{"model":" ","prompt":"q"}`, nil, 400},
		{"long-model", `{"model":"` + strings.Repeat("m", 257) + `","prompt":"q"}`, nil, 400},
		{"trailing-json", `{"model":"model-a","prompt":"q"} {}`, nil, 400},
		{"content-length-mismatch", `{"model":"model-a","prompt":"q"}`, func(r *http.Request) { r.ContentLength = int64(len(body) + 5) }, 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := &fakePlayground{reply: agentapi.PlaygroundReply{Text: "should-not-run"}}
			verifyCalls := 0
			r := playgroundTestRequest(tc.body)
			if tc.edit != nil {
				tc.edit(r)
			}
			out := servePlaygroundHTTP(playgroundVerifyStation(&verifyCalls, "0123456789abcdef0123456789abcdef0123"), api, r)
			if out.Code != tc.status || verifyCalls != 0 || api.calls != 0 || api.httpHits != 0 {
				t.Fatalf("got %d verify=%d sender=%d http=%d body=%s", out.Code, verifyCalls, api.calls, api.httpHits, out.Body.String())
			}
			if tc.status == 404 {
				if out.Body.Len() == 0 {
					t.Fatal("empty rejection response")
				}
			} else {
				var reply map[string]any
				if json.Unmarshal(out.Body.Bytes(), &reply) != nil || len(reply) != 1 || reply["error"] == "" {
					t.Fatalf("expected safe error JSON: %s", out.Body.String())
				}
			}
			if strings.Contains(out.Body.String(), "should-not-run") {
				t.Fatal("rejected request produced model output")
			}
		})
	}
	r := playgroundTestRequest(body)
	r.Header.Set("Origin", "http://evil.example")
	w := httptest.NewRecorder()
	peer := netip.MustParseAddr("192.168.8.33")
	servePlayground(w, r, peer, playgroundVerifyStation(nil, ""), &fakePlayground{})
	if w.Code != http.StatusForbidden {
		t.Fatalf("direct handler accepted cross-origin request: %d", w.Code)
	}
}

func TestPlaygroundHandlerSafeErrorMessages(t *testing.T) {
	proof := "0123456789abcdef0123456789abcdef0123"
	cases := []struct {
		name         string
		verifyStatus int
		verifyCode   string
		sendStatus   int
		sendCode     string
		status       int
		message      string
	}{
		{"proof", 401, "proof_invalid", 0, "", 401, "试用页面已失效，请刷新后重试。"},
		{"session", 403, "session_changed", 0, "", 403, "当前连接或账号状态已变化，请确认 Wi-Fi 连接后刷新页面。"},
		{"authorization", 403, "not_authorized", 0, "", 403, "当前连接或账号状态已变化，请确认 Wi-Fi 连接后刷新页面。"},
		{"resolve", 503, "resolve_failed", 0, "", 503, "暂时无法验证当前连接，请稍后重试。"},
		{"model", 0, "", 403, "model_forbidden", 403, "该模型当前不可用，请重新选择模型。"},
		{"policy", 0, "", 403, "policy_changed", 403, "该模型当前不可用，请重新选择模型。"},
		{"busy", 0, "", 429, "edge_busy", 429, "整机已有 128 个模型请求正在处理，请稍后再试。"},
		{"device-busy", 0, "", 429, "device_busy", 429, "这台终端已有 4 个模型请求正在处理，请稍后再试。"},
		{"budget", 0, "", 429, "daily_budget", 429, "今日额度不足，请查看页面上的当前可用 Token。"},
		{"rate-limit", 0, "", 429, "rate_limited", 429, "当前试用请求较多，请稍后再试。"},
		{"gateway", 0, "", 503, "gateway_unavailable", 503, "模型服务暂时不可用，请稍后重试。"},
		{"upstream-down", 0, "", 503, "upstream_unavailable", 503, "模型服务暂时不可用，请稍后重试。"},
		{"ledger", 0, "", 503, "ledger_unavailable", 503, "模型服务暂时不可用，请稍后重试。"},
		{"timeout", 0, "", 504, "request_timeout", 504, "模型响应超时，请稍后重试。"},
		{"upstream-error", 0, "", 502, "upstream_error", 502, "模型响应异常，请稍后重试。"},
		{"invalid", 0, "", 400, "invalid_request", 400, "请输入有效的模型和问题。"},
		{"unknown", 0, "", 418, "unexpected_secret_route", 418, "试用失败，请稍后重试。"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := &fakePlayground{status: tc.sendStatus, code: tc.sendCode, reply: agentapi.PlaygroundReply{Text: "upstream-detail"}}
			verifyCalls := 0
			verify := playgroundVerifyStation(&verifyCalls, proof)
			if tc.verifyStatus != 0 {
				verify = func(context.Context, netip.Addr, string) (agentapi.Station, int, string) {
					return agentapi.Station{}, tc.verifyStatus, tc.verifyCode
				}
			}
			out := servePlaygroundHTTP(verify, api, playgroundTestRequest(`{"model":"model-a","prompt":"问题"}`))
			if out.Code != tc.status {
				t.Fatalf("status %d want %d", out.Code, tc.status)
			}
			var payload map[string]any
			if json.Unmarshal(out.Body.Bytes(), &payload) != nil || len(payload) != 1 || payload["error"] != tc.message {
				t.Fatalf("unexpected error payload: %s", out.Body.String())
			}
			if tc.verifyStatus != 0 && (api.calls != 0 || verifyCalls != 0) {
				t.Fatal("verification failure reached sender")
			}
			if strings.Contains(out.Body.String(), "upstream-detail") || strings.Contains(out.Body.String(), "unexpected_secret_route") {
				t.Fatal("internal detail leaked")
			}
		})
	}
}

func TestPublicRoutesPlaygroundEndpoint(t *testing.T) {
	api := &fakePlayground{}
	h := new(service).public(api)
	r := playgroundTestRequest(`{"model":"model-a","prompt":"问题"}`)
	r.Header.Del("X-Edge-Playground")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized || api.httpHits != 0 || api.calls != 0 {
		t.Fatalf("playground route not isolated: %d http=%d sender=%d", w.Code, api.httpHits, api.calls)
	}
	get := playgroundTestRequest("")
	get.Method = http.MethodGet
	get.Body = http.NoBody
	get.ContentLength = 0
	gw := httptest.NewRecorder()
	h.ServeHTTP(gw, get)
	if gw.Code != http.StatusMethodNotAllowed || api.httpHits != 0 {
		t.Fatalf("wrong method reached agent api: %d", gw.Code)
	}
	cross := playgroundTestRequest(`{"model":"model-a","prompt":"问题"}`)
	cross.Header.Set("Origin", "http://evil.example")
	cw := httptest.NewRecorder()
	h.ServeHTTP(cw, cross)
	if cw.Code != http.StatusNotFound || api.httpHits != 0 {
		t.Fatalf("cross-site request reached agent api: %d", cw.Code)
	}
	other := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	other.Host = lanAddress
	other.RemoteAddr = "192.168.8.33:40200"
	ow := httptest.NewRecorder()
	h.ServeHTTP(ow, other)
	if ow.Code != http.StatusTeapot || api.httpHits != 1 {
		t.Fatal("unrelated agent api route changed")
	}
}

func TestPlaygroundProofBindingRotationExpiryAndBounds(t *testing.T) {
	b := newSetupService(t)
	defer b.db.Close()
	st := playgroundValidStation()
	proof1, view1 := b.issuePlaygroundProof(st)
	if len(proof1) != 36 || len(view1) != 32 {
		t.Fatalf("bad proof/view shape: %q %q", proof1, view1)
	}
	if _, err := hex.DecodeString(proof1); err != nil {
		t.Fatal("proof is not opaque hex", err)
	}
	if _, err := hex.DecodeString(view1); err != nil {
		t.Fatal("view is not opaque hex", err)
	}
	if proof1 == b.Owners[0].KeyID || proof1 == b.Owners[0].Secret || view1 == b.Owners[0].KeyID || view1 == b.Owners[0].Secret {
		t.Fatal("page proof exposed credential material")
	}
	proof2, view2 := b.issuePlaygroundProof(st)
	if proof2 == proof1 || view2 != view1 || len(b.proofs.entries) != 2 {
		t.Fatalf("proof rotation/view stability broken: %q %q %q", proof1, proof2, view1)
	}
	b.mu.Lock()
	stored, ok := b.proofs.lookup(proof1, time.Now())
	b.mu.Unlock()
	if !ok {
		t.Fatal("fresh proof missing")
	}
	peer := netip.MustParseAddr("192.168.8.33")
	if status, code := b.playgroundStationLocked(stored, st, peer); status != 0 || code != "" {
		t.Fatalf("valid station rejected: %d %s", status, code)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*agentapi.Station)
	}{
		{"account", func(st *agentapi.Station) { st.Account = "other-account" }},
		{"credential", func(st *agentapi.Station) { st.CredentialVersion = "other-key" }},
		{"device", func(st *agentapi.Station) { st.Device = "other-device" }},
		{"session", func(st *agentapi.Station) { st.Identity.Session = "other-session" }},
		{"address", func(st *agentapi.Station) { st.Identity.Address = netip.MustParseAddr("192.168.8.34") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := st
			tc.mutate(&other)
			if tc.name != "address" && b.proofs.view(other) == view1 {
				t.Fatal("view did not change with binding")
			}
			if status, code := b.playgroundStationLocked(stored, other, peer); status == 0 || code == "" {
				t.Fatal("proof accepted for another binding")
			}
		})
	}
	for _, tc := range []struct {
		name   string
		mutate func(*service, *agentapi.Station)
	}{
		{"inactive", func(_ *service, st *agentapi.Station) { st.Active = false }},
		{"disabled", func(_ *service, st *agentapi.Station) { st.Enabled = false }},
		{"missing-device", func(_ *service, st *agentapi.Station) { st.Device = "" }},
		{"missing-session", func(_ *service, st *agentapi.Station) { st.Identity.Session = "" }},
		{"invalid-address", func(_ *service, st *agentapi.Station) { st.Identity.Address = netip.Addr{} }},
		{"empty-models", func(_ *service, st *agentapi.Station) { st.Models = nil }},
		{"unknown-account", func(_ *service, st *agentapi.Station) { st.Account = "other-account" }},
		{"stale-credential", func(b *service, _ *agentapi.Station) { b.Owners[0].KeyID = "rotated" }},
		{"wifi-disabled", func(b *service, _ *agentapi.Station) { b.Owners[0].WiFi = false }},
		{"account-no-models", func(b *service, _ *agentapi.Station) { b.Owners[0].Models = nil }},
		{"unsynced", func(b *service, _ *agentapi.Station) { b.synced["private-account"] = false }},
		{"gateway-down", func(b *service, _ *agentapi.Station) { b.gatewayOK = false }},
		{"wireless-down", func(b *service, _ *agentapi.Station) { b.wirelessOK = false }},
	} {
		t.Run("ready-"+tc.name, func(t *testing.T) {
			svc := newSetupService(t)
			defer svc.db.Close()
			candidate := playgroundValidStation()
			tc.mutate(svc, &candidate)
			if proof, view := svc.issuePlaygroundProof(candidate); proof != "" || view != "" {
				t.Fatal("issued proof for unauthorized station")
			}
		})
	}
	now := time.Now()
	b.mu.Lock()
	b.proofs.ensureKey()
	tok := b.proofs.issue(st, now)
	b.mu.Unlock()
	if _, ok := b.proofs.lookup(tok, now.Add(playgroundProofTTL-time.Second)); !ok {
		t.Fatal("proof expired early")
	}
	if _, ok := b.proofs.lookup(tok, now.Add(playgroundProofTTL)); ok {
		t.Fatal("expired proof accepted")
	}
	if _, ok := b.proofs.lookup(tok, now); ok {
		t.Fatal("expired proof not purged")
	}
	var store playgroundProofs
	store.ensureKey()
	tokens := make([]string, 0, playgroundProofLimit+20)
	for i := range playgroundProofLimit + 20 {
		tokens = append(tokens, store.issue(st, now.Add(time.Duration(i)*time.Millisecond)))
	}
	if len(store.entries) != playgroundProofLimit {
		t.Fatalf("proof map not bounded: %d", len(store.entries))
	}
	if _, ok := store.lookup(tokens[0], now); ok {
		t.Fatal("oldest proof was not evicted")
	}
	if _, ok := store.lookup(tokens[len(tokens)-1], now); !ok {
		t.Fatal("newest proof was evicted")
	}
	missing, status, code := b.playgroundStation(context.Background(), peer, "ffffffffffffffffffffffffffffffffffff")
	if status != http.StatusUnauthorized || code != "proof_invalid" || missing.Account != "" {
		t.Fatalf("unknown proof result: %d %s", status, code)
	}
	expired := playgroundProof{account: st.Account, keyID: st.CredentialVersion, device: st.Device, session: st.Identity.Session, issued: now.Add(-playgroundProofTTL), expires: now.Add(-time.Second)}
	b.mu.Lock()
	b.proofs.entries["expiredproof000000000000000000000000"] = expired
	b.mu.Unlock()
	if _, status, code := b.playgroundStation(context.Background(), peer, "expiredproof000000000000000000000000"); status != http.StatusUnauthorized || code != "proof_invalid" {
		t.Fatalf("expired proof passed collection: %d %s", status, code)
	}
	html := renderLanding(t, userPage{Name: "测试账号", Models: []modelRow{{ID: "p/a"}}, Proof: proof1, View: view1})
	wantContains(t, "proof page", html, `data-proof="`+proof1+`"`, `data-view="`+view1+`"`, `id="playground-dialog"`)
	wantNotContains(t, "proof secrets", html, b.Owners[0].KeyID, b.Owners[0].Secret, b.Owners[0].ID)
}

func TestModelRowPlaygroundEligibility(t *testing.T) {
	for _, tc := range []struct {
		id       string
		eligible bool
	}{
		{"deepseek-v4", true},
		{"openai/gpt-4o", true},
		{"qwen-vl", true},
		{"glm-vision", true},
		{"image/gpt-4o", true},
		{"gpt-image-1", false},
		{"text-embedding-3-small", false},
		{"sora", false},
		{"whisper-1", false},
		{"qwen3-asr", false},
		{"yue2-3b", false},
		{"ace-step-v15", false},
		{"joyai-echo", false},
		{"wan2.2-i2v", false},
		{"wanx-t2i", false},
		{"bge-m3", false},
	} {
		if got := (modelRow{ID: tc.id}).PlaygroundEligible(); got != tc.eligible {
			t.Fatalf("%q eligibility = %v", tc.id, got)
		}
	}
}

func TestPlaygroundReleaseGuardedSQL(t *testing.T) {
	b := newSetupService(t)
	defer b.db.Close()
	for _, row := range []struct {
		id, status string
		code, used int
	}{
		{"unused", "pending", 0, 0},
		{"recorded", "pending", 0, 0},
		{"settled", "settled", 200, 5},
		{"pending-used", "pending", 0, 5},
		{"pending-code", "pending", 429, 0},
		{"rejected", "rejected", 429, 0},
		{"other", "pending", 0, 0},
	} {
		if _, err := b.db.Exec(`INSERT INTO calls(id,account,kid,day,reserved,status,code,used) VALUES(?,?,?,?,?,?,?,?)`, row.id, "a", "kid", day(time.Now()), 400, row.status, row.code, row.used); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.db.Exec(`INSERT INTO records(id,seq,req,tokens) VALUES('rec-recorded',1,'recorded',5)`); err != nil {
		t.Fatal(err)
	}
	b.playgroundRelease("")
	for _, id := range []string{"unused", "recorded", "settled", "pending-used", "pending-code", "rejected"} {
		b.playgroundRelease(id)
	}
	b.playgroundRelease("unused")
	for _, tc := range []struct {
		id      string
		deleted bool
	}{
		{"unused", true},
		{"recorded", false},
		{"settled", false},
		{"pending-used", false},
		{"pending-code", false},
		{"rejected", false},
		{"other", false},
	} {
		var count int
		if err := b.db.QueryRow(`SELECT count(*) FROM calls WHERE id=?`, tc.id).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if (count == 0) != tc.deleted {
			t.Fatalf("%s count=%d want deleted=%v", tc.id, count, tc.deleted)
		}
	}
	var records int
	if err := b.db.QueryRow(`SELECT count(*) FROM records`).Scan(&records); err != nil || records != 1 {
		t.Fatalf("records changed: count=%d err=%v", records, err)
	}
	if !b.gatewayOK {
		t.Fatal("healthy release marked gateway down")
	}
}

func TestLandingPlaygroundMarkupAndMobileLayout(t *testing.T) {
	models := []modelRow{{ID: "gpt-image-1"}, {ID: "deepseek-v4"}, {ID: "qwen3-asr"}, {ID: "custom-model"}, {ID: "qwen-vl"}}
	html := renderLanding(t, userPage{Models: models, Proof: "proof-token", View: "view-token"})
	buttons := regexp.MustCompile(`(?s)<button[^>]*data-playground-open[^>]*>.*?</button>`).FindAllString(html, -1)
	if len(buttons) != 5 {
		t.Fatalf("play entry buttons: %v", buttons)
	}
	tops := 0
	for _, button := range buttons {
		if !strings.Contains(button, `aria-haspopup="dialog"`) || !strings.Contains(button, `aria-controls="playground-dialog"`) {
			t.Fatalf("play entry button wiring: %v", button)
		}
		if strings.Contains(button, `data-playground-model=`) {
			if !strings.Contains(button, `data-playground-model="deepseek-v4"`) && !strings.Contains(button, `data-playground-model="custom-model"`) && !strings.Contains(button, `data-playground-model="qwen-vl"`) {
				t.Fatalf("unexpected row trial button: %v", button)
			}
			if !strings.Contains(button, `>试用</span>`) {
				t.Fatalf("row trial label missing: %v", button)
			}
			continue
		}
		tops++
		if strings.Contains(button, `class="primary play-top mobile-try"`) {
			if !strings.Contains(button, `在线试用`) {
				t.Fatalf("mobile play label missing: %v", button)
			}
			continue
		}
		if !strings.Contains(button, `class="play-entry play-top"`) || !strings.Contains(button, `>试用模型</button>`) {
			t.Fatalf("top play entry mismatch: %v", button)
		}
	}
	if tops != 2 {
		t.Fatalf("expected two top play entries, got %d", tops)
	}
	for _, id := range []string{"gpt-image-1", "qwen3-asr"} {
		if strings.Contains(html, `data-playground-model="`+id+`"`) {
			t.Fatalf("ineligible model exposed row trial: %s", id)
		}
	}
	wantContains(t, "play entry", html, `试用模型`, `M8 5l11 7-11 7z`, `class="play-entry play-top"`, `class="row-action" data-copy="model-0"`, `>复制 ID</span>`)
	for i, model := range models {
		wantContains(t, "mixed catalog", html, fmt.Sprintf(`data-copy="model-%d"`, i), fmt.Sprintf(`<code id="model-%d">%s</code>`, i, model.ID))
	}
	dialogRe := regexp.MustCompile(`(?s)<dialog\b[^>]*id="playground-dialog".*?</dialog>`)
	match := dialogRe.FindString(html)
	if match == "" || strings.Count(html, `id="playground-dialog"`) != 1 {
		t.Fatal("missing playground dialog")
	}
	if strings.Count(match, "<dialog") != 1 {
		t.Fatal("playground dialog not singular")
	}
	wantContains(t, "playground dialog", match,
		`class="modal playground"`,
		`aria-labelledby="playground-title"`,
		`id="playground-title" tabindex="-1"`,
		`data-proof="proof-token"`,
		`模型试用`,
		`class="icon tile indigo"`,
		`<span class="playground-tag">Playground</span>`,
		`data-playground-close`,
		`aria-label="关闭模型试用"`,
		`id="playground-model-badge" aria-hidden="true"><svg><use href="#mark-deepseek"/></svg>`,
		`<label for="playground-model">模型</label>`,
		`id="playground-model"`,
		`value="deepseek-v4" selected data-mark="deepseek"`,
		`value="custom-model" data-mark=""`,
		`value="qwen-vl" data-mark="qwen"`,
		`href="#mark-deepseek"`,
		`<label for="playground-prompt">问题</label>`,
		`id="playground-prompt"`,
		`maxlength="2000"`,
		`用一句话解释，为什么天空是蓝色的？`,
		`id="playground-waiting"`,
		`正在等待模型回复…`,
		`id="playground-reply"`,
		`模型回复`,
		`id="playground-copy"`,
		`id="playground-reply-text"`,
		`试用会计入今日用量`,
		`id="playground-send"`,
		`M22 2 11 13M22 2l-7 20-4-9-9-4z`,
		`发送测试`,
		`id="playground-stop"`,
		`停止`,
	)
	selectMatch := regexp.MustCompile(`(?s)<select[^>]*id="playground-model".*?</select>`).FindString(match)
	wantContains(t, "text model options", selectMatch,
		`value="deepseek-v4" selected data-mark="deepseek"`,
		`value="custom-model" data-mark=""`,
		`value="qwen-vl" data-mark="qwen"`,
	)
	wantNotContains(t, "non-text model options", selectMatch, `gpt-image-1`, `qwen3-asr`)
	if strings.Index(selectMatch, `value="deepseek-v4"`) > strings.Index(selectMatch, `value="custom-model"`) || strings.Index(selectMatch, `value="custom-model"`) > strings.Index(selectMatch, `value="qwen-vl"`) {
		t.Fatal("model selector order changed")
	}
	wantContains(t, "playground script", html, `再次发送`, `X-Edge-Playground`, `AbortController`, `textContent=text`, `pageRefresh=update`, `syncPlaygroundModels`, `wirePlayground`, `updateView`, `clearPrivate`)
	wantNotContains(t, "single classifier", html, `NON_TEXT`, `textModel(`)
	escaped := renderLanding(t, userPage{Models: []modelRow{{ID: `"><script>alert(1)</script>`}}, Proof: `"><script>x</script>`, View: `"><img src=x>`})
	wantNotContains(t, "playground escaping", escaped, `<script>alert(1)</script>`, `"><script>x</script>`, `<img src=x>`)
	wantContains(t, "playground escaping", escaped, `&lt;script&gt;alert(1)&lt;/script&gt;`, `&lt;script&gt;x&lt;/script&gt;`, `&lt;img src=x&gt;`)
	wantContains(t, "mobile layout", html,
		`@media(max-width:640px)`,
		`grid-template-areas:"title play" "search search"`,
		`.catalog-tools{display:contents}`,
		`.catalog-head .search{grid-area:search;width:100%`,
		`.model-select select,.playground textarea,.playground-reply pre{font-size:16px}`,
		`.playground textarea{display:block;width:100%;min-height:86px;max-width:100%`,
		`.model-select select{flex:1;min-width:0;width:100%`,
		`*{box-sizing:border-box}`,
	)
}

func TestPlaygroundScriptBehaviorProperties(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	html := renderLanding(t, userPage{Models: []modelRow{{ID: "deepseek-v4"}, {ID: "custom-model"}}, Proof: "proof-1", View: "view-1", Platform: "windows"})
	js := regexp.MustCompile(`(?s)<script nonce="test-nonce">(.*?)</script>`).FindStringSubmatch(html)[1]
	run := exec.Command(node, "-e", `
const assert=require('node:assert/strict');
const vm=require('node:vm');
const js=require('node:fs').readFileSync(0,'utf8');
function makeElement(tag,id){
  const node={
    tagName:String(tag||'div').toUpperCase(),id:id||'',dataset:{},hidden:false,disabled:false,open:false,
    textContent:'',_innerHTML:'',children:[],childNodes:[],parent:null,attrs:{},listeners:{},
    addEventListener(name,fn){(this.listeners[name]=this.listeners[name]||[]).push(fn)},
    setAttribute(name,value){this.attrs[name]=String(value)},
    getAttribute(name){return Object.prototype.hasOwnProperty.call(this.attrs,name)?this.attrs[name]:null},
    appendChild(child){this.children.push(child);if(child)child.parent=this;return child},
    append(child){this.appendChild(child)},
    remove(){if(this.parent)this.parent.children=this.parent.children.filter(item=>item!==this)},
    replaceWith(other){if(this.parent){const index=this.parent.children.indexOf(this);if(index>=0)this.parent.children[index]=other;if(other)other.parent=this.parent}this.replacedWith=other},
    after(other){if(this.parent){const index=this.parent.children.indexOf(this);if(index>=0)this.parent.children.splice(index+1,0,other);if(other)other.parent=this.parent}},
    removeAllRanges(){},selectAllChildren(){}
  };
  Object.defineProperty(node,'innerHTML',{get(){return this._innerHTML},set(value){this._innerHTML=String(value)}});
  return node;
}
function makeOption(value,mark,text){
  const option=makeElement('option');
  option.value=value;option.textContent=text||value;if(mark)option.dataset.mark=mark;
  return option;
}
function makeSelect(id,entries,selectedIndex){
  const select=makeElement('select',id);
  select.options=[];select.selectedIndex=selectedIndex||0;select._value=null;
  Object.defineProperty(select,'value',{
    get(){return this._value!==null?this._value:(this.options[this.selectedIndex]?this.options[this.selectedIndex].value:'')},
    set(value){this._value=null;const index=this.options.findIndex(option=>option.value===String(value));if(index>=0)this.selectedIndex=index}
  });
  Object.defineProperty(select,'textContent',{
    get(){return ''},
    set(value){if(value===''){this.options=[];this.selectedIndex=0;this._value=null}}
  });
  select.appendChild=function(child){this.options.push(child);if(child)child.parent=this;return child};
  for(const entry of entries){
    const option=makeOption(entry.value,entry.mark||'');
    option.selected=!!entry.selected;
    select.appendChild(option);
    if(entry.selected)select.selectedIndex=select.options.length-1;
  }
  return select;
}
function response(status,data){return {ok:status>=200&&status<300,status,json:async()=>data}}
function pageResponse(status,text){return Promise.resolve({status,text:async()=>text})}
let fetchImpl=()=>Promise.reject(new Error('unused'));
let pageFetch=()=>Promise.reject(new Error('unused'));
let fetchCalls=0,pageCalls=0,intervalFn=null,lastSignal=null,nextMain=null;
const main=makeElement('main');
main.dataset.view='view-1';main._innerHTML='initial-main';
const owner=makeElement('span');owner.textContent='测试账号';
const search=makeElement('input');search.value='';
const count=makeElement('span');count.textContent='2';
const empty=makeElement('p');
const feedback=makeElement('div','feedback');
const setupFake=makeElement('div');
const catalog=makeElement('div');
const dialog=makeElement('dialog','playground-dialog');
dialog.dataset.proof='proof-1';dialog.open=false;
dialog.showModal=function(){this.open=true;this.shown=(this.shown||0)+1};
dialog.close=function(){this.open=false;for(const fn of this.listeners.close||[])fn()};
const select=makeSelect('playground-model',[{value:'deepseek-v4',mark:'deepseek'},{value:'custom-model',mark:''}],0);
const prompt=makeElement('textarea','playground-prompt');
prompt.value='用一句话解释，为什么天空是蓝色的？';
prompt.focus=function(){this.focused=true};
const send=makeElement('button','playground-send');
const label=makeElement('span','playground-send-label');label.textContent='发送测试';
const stop=makeElement('button','playground-stop');stop.hidden=true;
const waiting=makeElement('div','playground-waiting');waiting.hidden=true;
const error=makeElement('p','playground-error');error.hidden=true;
const notice=makeElement('p','playground-notice');notice.hidden=true;
const reply=makeElement('section','playground-reply');reply.hidden=true;
const replyText=makeElement('pre','playground-reply-text');
const meta=makeElement('p','playground-meta');
const copy=makeElement('button','playground-copy');
const badge=makeElement('span','playground-model-badge');
const title=makeElement('h2','playground-title');title.focus=function(){this.focused=true};
const entry=makeElement('button');entry.hidden=false;entry.disabled=false;
function makeRow(id,index){
  const row=makeElement('button');
  row.dataset.copy='model-'+index;row.hidden=false;
  const code=makeElement('code');code.textContent=id;
  row.querySelector=sel=>sel==='code'?code:null;
  return row;
}
const rows=[makeRow('deepseek-v4',0),makeRow('custom-model',1)];
const byId={'playground-dialog':dialog,'playground-model':select,'playground-prompt':prompt,'playground-title':title,'playground-send':send,'playground-send-label':label,'playground-stop':stop,'playground-waiting':waiting,'playground-error':error,'playground-notice':notice,'playground-reply':reply,'playground-reply-text':replyText,'playground-meta':meta,'playground-copy':copy,'playground-model-badge':badge,'feedback':feedback,'empty':empty,'setup-dialog':null};
main.querySelectorAll=function(sel){
  if(sel==='.grid .row'||sel==='.row')return rows;
  return [];
};
main.querySelector=function(sel){
  if(sel==='input')return search;
  if(sel==='.count')return count;
  if(sel==='#owner')return owner;
  if(sel==='.catalog')return catalog;
  if(sel==='#other-usage')return catalog.children.find(node=>node.id==='other-usage');
  if(sel==='[data-playground-open]')return entry;
  if(sel==='#setup-dialog')return setupFake;
  return null;
};
main.replaceChildren=function(...nodes){this.children=nodes;this.replacedWithChildren=nodes};
dialog.querySelector=function(sel){if(sel==='#playground-model')return select;return null};
let nextLanguage='zh-CN',reloads=0;
const document={
  documentElement:{lang:'zh-CN'},
  hidden:false,
  getElementById(id){return Object.prototype.hasOwnProperty.call(byId,id)?byId[id]:null},
  querySelector(sel){return sel==='main'?main:null},
  querySelectorAll(){return []},
  createElement(tag){if(tag==='option'){const option=makeElement('option');option.value='';option.dataset={};return option}return makeElement(tag)},
  createElementNS(ns,tag){return makeElement(tag)},
  addEventListener(){}
};
const context={
  document,
  window:{addEventListener(){},getSelection(){return null}},
  location:{protocol:'http:',hash:'',reload(){reloads++}},
  navigator:{userAgent:'Windows NT 10.0',platform:'Win32',maxTouchPoints:0},
  requestAnimationFrame(){},
  setInterval(fn){intervalFn=fn},
  setTimeout(){return 1},
  clearTimeout(){},
  AbortController,AbortSignal,
  fetch(url,opts){if(url==='/'){pageCalls++;return pageFetch(url,opts)}fetchCalls++;return fetchImpl(url,opts)},
  DOMParser:function(){this.parseFromString=()=>({documentElement:{lang:nextLanguage},querySelector:sel=>sel==='main'?nextMain:null})},
  console
};
vm.createContext(context);
vm.runInContext(js,context);
function change(target){for(const fn of main.listeners.change||[])fn({target})}
function click(target){for(const fn of main.listeners.click||[])fn({target,preventDefault(){}})}
function page(view,html,dialog){
  const next=makeElement('main');
  next.dataset.view=view;next._innerHTML=html;
  next.querySelector=sel=>sel==='#playground-dialog'?dialog:null;
  return next;
}
(async()=>{
  assert.equal(fetchCalls,0);
  assert.equal(pageCalls,0);
  const limits=makeElement('p','limits');
  catalog.append(limits);
  for(const requests of [0,1,2,0,0,3]){
    const next=page('view-1','usage-'+requests,dialog);
    const usage=requests?makeElement('p','other-usage'):null;
    if(usage)usage.textContent=String(requests);
    const find=next.querySelector;
    next.querySelector=sel=>sel==='#other-usage'?usage:find(sel);
    context.updateView(next,next.innerHTML);
    assert.equal(catalog.children[0],limits);
    assert.equal(catalog.children.length,requests?2:1);
    if(requests)assert.equal(catalog.children[1].textContent,String(requests));
  }
  rows[0].hidden=true;
  click({closest:sel=>sel==='[data-playground-open]'?entry:null});
  assert.equal(dialog.open,true);
  assert.equal(dialog.shown,1);
  assert.equal(select.value,'custom-model');
  assert.equal(prompt.value,'用一句话解释，为什么天空是蓝色的？');
  assert.equal(title.focused,true);
  assert.notEqual(prompt.focused,true);
  assert.equal(fetchCalls,0);
  prompt.value='临时';reply.hidden=false;replyText.textContent='旧';error.hidden=false;error.textContent='错误';
  dialog.close();
  assert.equal(dialog.open,false);
  assert.equal(prompt.value,'用一句话解释，为什么天空是蓝色的？');
  assert.equal(reply.hidden,true);
  assert.equal(replyText.textContent,'');
  assert.equal(error.hidden,true);
  assert.equal(label.textContent,'发送测试');
  rows[0].hidden=false;
  context.openPlayground();
  assert.equal(select.value,'deepseek-v4');
  prompt.value='保留问题';
  select.value='custom-model';change(select);
  assert.equal(prompt.value,'保留问题');
  assert.equal(reply.hidden,true);
  assert.equal(badge.textContent,'c');
  change(select);
  assert.equal(prompt.value,'保留问题');
  select.value='deepseek-v4';change(select);
  assert.equal(prompt.value,'保留问题');
  prompt.value='测试问题';
  let resolves=[];
  fetchImpl=(url,opts)=>{
    assert.equal(url,'/playground');
    assert.equal(opts.method,'POST');
    assert.equal(opts.headers['X-Edge-Playground'],'proof-1');
    assert.deepEqual(JSON.parse(opts.body),{model:'deepseek-v4',prompt:'测试问题'});
    return new Promise((resolve,reject)=>{resolves.push({resolve,reject,signal:opts.signal})});
  };
  const first=context.sendPlayground();
  const second=context.sendPlayground();
  assert.equal(fetchCalls,1);
  assert.equal(send.disabled,true);
  assert.equal(stop.hidden,false);
  assert.equal(waiting.hidden,false);
  assert.equal(select.disabled,true);
  assert.equal(prompt.disabled,true);
  resolves[0].resolve(response(200,{text:'答案',usage:{prompt_tokens:2,completion_tokens:3,total_tokens:5}}));
  await first;await second;
  assert.equal(fetchCalls,1);
  assert.equal(reply.hidden,false);
  assert.equal(replyText.textContent,'答案');
  assert.ok(meta.textContent.includes('秒'));
  assert.ok(meta.textContent.endsWith('5 Token'));
  assert.ok(!meta.textContent.includes('输入') && !meta.textContent.includes('输出') && !meta.textContent.includes('2 Token') && !meta.textContent.includes('3 Token'));
  assert.equal(label.textContent,'再次发送');
  assert.equal(send.disabled,false);
  assert.equal(stop.hidden,true);
  assert.equal(waiting.hidden,true);
  assert.equal(select.disabled,false);
  assert.equal(prompt.disabled,false);
  fetchImpl=()=>Promise.resolve(response(200,{text:'第二次'}));
  await context.sendPlayground();
  assert.equal(fetchCalls,2);
  assert.equal(replyText.textContent,'第二次');
  let lateResolve=null;
  fetchImpl=(url,opts)=>{lastSignal=opts.signal;return new Promise(resolve=>{lateResolve=resolve})};
  prompt.value='停止测试';
  const pending=context.sendPlayground();
  assert.equal(fetchCalls,3);
  assert.equal(waiting.hidden,false);
  context.stopPlayground();
  assert.equal(lastSignal.aborted,true);
  assert.equal(waiting.hidden,true);
  assert.equal(stop.hidden,true);
  assert.equal(send.disabled,false);
  assert.equal(label.textContent,'发送测试');
  assert.equal(notice.hidden,false);
  assert.ok(notice.textContent.includes('已停止'));
  lateResolve(response(200,{text:'迟到'}));
  await pending;
  assert.equal(reply.hidden,true);
  assert.equal(replyText.textContent,'');
  assert.equal(label.textContent,'发送测试');
  prompt.value='正在编辑';search.value='搜索词';
  const nextSelect=makeSelect('playground-model',[{value:'deepseek-v4',mark:'deepseek'},{value:'custom-model',mark:''}],0);
  const nextDialog=makeElement('dialog');nextDialog.dataset.proof='proof-2';
  nextDialog.querySelector=sel=>sel==='#playground-model'?nextSelect:null;
  nextMain=page('view-1','next-1',nextDialog);
  pageFetch=()=>pageResponse(200,'<main></main>');
  await intervalFn();
  assert.equal(dialog.dataset.proof,'proof-2');
  assert.equal(dialog.open,true);
  assert.equal(prompt.value,'正在编辑');
  assert.equal(search.value,'搜索词');
  assert.equal(select.value,'deepseek-v4');
  assert.equal(main.dataset.view,'view-1');
  assert.equal(rows[0].dataset.copy,'model-0');
  const emptySelect=makeSelect('playground-model',[],0);
  const emptyDialog=makeElement('dialog');emptyDialog.dataset.proof='proof-3';
  emptyDialog.querySelector=sel=>sel==='#playground-model'?emptySelect:null;
  nextMain=page('view-1','next-2',emptyDialog);
  await intervalFn();
  assert.equal(entry.hidden,true);
  assert.equal(entry.disabled,true);
  assert.equal(dialog.open,false);
  assert.equal(select.options.length,0);
  assert.equal(select.value,'');
  const restoredSelect=makeSelect('playground-model',[{value:'deepseek-v4',mark:'deepseek'},{value:'custom-model',mark:''}],0);
  const restoredDialog=makeElement('dialog');restoredDialog.dataset.proof='proof-4';
  restoredDialog.querySelector=sel=>sel==='#playground-model'?restoredSelect:null;
  nextMain=page('view-1','next-3',restoredDialog);
  await intervalFn();
  assert.equal(select.value,'deepseek-v4');
  assert.equal(dialog.dataset.proof,'proof-4');
  assert.equal(entry.hidden,true);
  assert.equal(entry.disabled,true);
  context.openPlayground();
  assert.equal(dialog.open,false);
  search.value='';
  context.filter();
  assert.equal(entry.hidden,false);
  assert.equal(entry.disabled,false);
  context.openPlayground();
  assert.equal(dialog.open,true);
  assert.equal(select.value,'deepseek-v4');
  prompt.value='机密问题';
  let removedResolve=null,removedSignal=null;
  fetchImpl=(url,opts)=>{removedSignal=opts.signal;return new Promise(resolve=>{removedResolve=resolve})};
  const removed=context.sendPlayground();
  assert.equal(waiting.hidden,false);
  const onlySelect=makeSelect('playground-model',[{value:'custom-model',mark:''}],0);
  const onlyDialog=makeElement('dialog');onlyDialog.dataset.proof='proof-5';
  onlyDialog.querySelector=sel=>sel==='#playground-model'?onlySelect:null;
  nextMain=page('view-1','next-4',onlyDialog);
  await intervalFn();
  assert.equal(removedSignal.aborted,true);
  assert.equal(dialog.open,false);
  assert.notEqual(prompt.value,'机密问题');
  assert.equal(reply.hidden,true);
  assert.equal(select.value,'custom-model');
  assert.equal(entry.hidden,false);
  removedResolve(response(200,{text:'迟到'}));
  await removed;
  assert.equal(reply.hidden,true);
  assert.equal(replyText.textContent,'');
  context.openPlayground();
  assert.equal(dialog.open,true);
  assert.equal(select.value,'custom-model');
  prompt.value='机密发送';
  let revokedResolve=null,revokedSignal=null;
  fetchImpl=(url,opts)=>{
    assert.equal(url,'/playground');
    assert.equal(opts.headers['X-Edge-Playground'],'proof-5');
    revokedSignal=opts.signal;
    return new Promise(resolve=>{revokedResolve=resolve});
  };
  const revoked=context.sendPlayground();
  reply.hidden=false;replyText.textContent='机密旧回复';
  nextMain=page('','revoked',null);
  pageFetch=()=>pageResponse(403,'<main></main>');
  await intervalFn();
  assert.equal(revokedSignal.aborted,true);
  assert.equal(dialog.open,false);
  assert.notEqual(prompt.value,'机密发送');
  assert.equal(reply.hidden,true);
  assert.equal(replyText.textContent,'');
  assert.equal(main.dataset.view,'');
  revokedResolve(response(200,{text:'迟到机密'}));
  await revoked;
  assert.equal(reply.hidden,true);
  assert.equal(replyText.textContent,'');
  assert.equal(waiting.hidden,true);
  assert.equal(label.textContent,'发送测试');
  context.openPlayground();
  assert.equal(dialog.open,true);
  prompt.value='机密失效';
  reply.hidden=false;replyText.textContent='机密回复';
  pageFetch=()=>Promise.reject(new Error('network'));
  await intervalFn();
  assert.equal(dialog.open,false);
  assert.notEqual(prompt.value,'机密失效');
  assert.equal(reply.hidden,true);
  assert.equal(replyText.textContent,'');
  assert.ok(main.innerHTML.includes('暂时无法核验连接，正在重试'));
  assert.ok(main.innerHTML.includes('立即重试'));
  assert.ok(!main.innerHTML.includes('当前连接没有可用模型'));
  assert.equal(reloads,0);
  nextLanguage='en';
  nextMain=page('view-2','private-data',null);
  pageFetch=()=>pageResponse(200,'<main></main>');
  await intervalFn();
  assert.equal(reloads,1);
  assert.equal(main.dataset.view,'');
  assert.ok(!main.innerHTML.includes('private-data'));
})().catch(error=>{console.error(error);process.exit(1)});
`)
	run.Stdin = strings.NewReader(js)
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("playground script behavior: %v %s", err, out)
	}
}
