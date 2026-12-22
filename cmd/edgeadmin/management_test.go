package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestManagementBoundaries(t *testing.T) {
	// The same MAC and password on two interfaces must not make sessions portable.
	identity := func(ip netip.Addr) string { return testAdminMAC }
	h := consoleHandler{sessions: map[string]consoleSession{}, wiredMAC: identity, wifiMAC: identity,
		verify: func(_ context.Context, pass string) bool { return pass == "fake" }}
	const wifiOrigin = "http://" + adminWiFi
	const wifiPeer = "192.168.9.120"
	send := func(wifi bool, host, origin, peer, session, path, body string) *httptest.ResponseRecorder {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = host
		r.RemoteAddr = peer + ":45000"
		r.Header.Set("Origin", origin)
		if strings.HasPrefix(path, "/api/") {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Edge-Console", "1")
			r.Header.Set("X-Edge-Session", session)
		}
		w := httptest.NewRecorder()
		if wifi {
			h.wireless(w, r)
		} else {
			h.ServeHTTP(w, r)
		}
		return w
	}
	for _, tc := range []struct {
		wifi               bool
		host, origin, peer string
		want               int
	}{
		{true, adminWiFi, "", wifiPeer, 200},
		{false, management, "", testAdminIP, 200},
		{true, adminWiFi, wifiOrigin, testAdminIP, 403},
		{false, management, managementOrigin, wifiPeer, 403},
		{true, management, managementOrigin, testAdminIP, 403},
		{false, adminWiFi, wifiOrigin, wifiPeer, 403},
		{true, management, wifiOrigin, wifiPeer, 403},
		{true, adminWiFi, managementOrigin, wifiPeer, 403},
	} {
		if got := send(tc.wifi, tc.host, tc.origin, tc.peer, "", "/", "").Code; got != tc.want {
			t.Fatalf("%+v: %d", tc, got)
		}
		for _, path := range []string{"/i18n.js", "/uplinks.js", "/app.js"} {
			w := send(tc.wifi, tc.host, tc.origin, tc.peer, "", path, "")
			if w.Code != tc.want || w.Code == 200 && (!strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") || w.Body.Len() == 0) {
				t.Fatalf("script must follow console access for %+v %s: %d", tc, path, w.Code)
			}
		}
		for _, path := range []string{"/favicon.ico", "/favicon.svg", "/logos/openai.svg"} {
			w := send(tc.wifi, tc.host, tc.origin, tc.peer, "", path, "")
			if w.Code != tc.want || w.Code == 200 && (!strings.HasPrefix(w.Header().Get("Content-Type"), "image/svg+xml") || !strings.HasPrefix(w.Body.String(), "<svg")) {
				t.Fatalf("icon must follow console access for %+v %s: %d", tc, path, w.Code)
			}
		}
	}
	req := func(token, path, body string) *httptest.ResponseRecorder {
		return send(true, adminWiFi, wifiOrigin, wifiPeer, token, path, body)
	}
	if req("", "/api/management", "").Code != 401 {
		t.Fatal("anonymous status")
	}
	login := req("", "/api/login", `{"pass":"fake"}`)
	var auth struct{ Session string }
	if login.Code != 200 || json.Unmarshal(login.Body.Bytes(), &auth) != nil || auth.Session == "" {
		t.Fatal("login")
	}
	if send(false, management, managementOrigin, testAdminIP, auth.Session, "/api/logout", "{}").Code != 401 {
		t.Fatal("wireless session replayed on cable")
	}
	if req(auth.Session, "/api/uplinks", `{"action":"admin-toggle","enabled":true}`).Code != 400 {
		t.Fatal("wrong endpoint")
	}
	for _, body := range []string{`{"enabled":false}`, `{"action":"save"}`, `{"enabled":true,"revision":"` + strings.Repeat("a", 64) + `","ssid":"x"}`} {
		if req(auth.Session, "/api/management", body).Code != 400 {
			t.Fatal("unsafe change")
		}
	}
	h.relayMu.Lock()
	if req(auth.Session, "/api/management", "").Code != 409 || req(auth.Session, "/api/management", `{"enabled":false,"revision":"`+strings.Repeat("f", 64)+`"}`).Code != 409 {
		t.Fatal("concurrent change")
	}
	h.relayMu.Unlock()
	h.wifiMAC = func(netip.Addr) string { return "" }
	if req(auth.Session, "/api/management", "").Code != 403 {
		t.Fatal("missing lease")
	}
	h.wifiMAC = identity
	if req(auth.Session, "/api/logout", "{}").Code != 200 || req(auth.Session, "/api/management", "").Code != 401 {
		t.Fatal("logout")
	}
}
