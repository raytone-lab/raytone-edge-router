package main

import (
	"encoding/json"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestRelayManagementAccess(t *testing.T) {
	wired := true
	h := consoleHandler{wiredMAC: func(ip netip.Addr) string {
		if wired && ip.String() == testAdminIP {
			return testAdminMAC
		}
		return ""
	}, sessions: map[string]consoleSession{"test": {mac: testAdminMAC, expires: time.Now().Add(time.Minute)}}}
	send := func(key, origin, body string) int {
		r := httptest.NewRequest("POST", "/api/uplinks", strings.NewReader(body))
		r.Host = management
		r.RemoteAddr = testAdminIP + ":53000"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Edge-Console", "1")
		r.Header.Set("X-Edge-Session", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	const scan = `{"action":"scan","radio":"radio1"}`
	if send("", managementOrigin, scan) != 401 || send("test", "http://outside.test", scan) != 403 {
		t.Fatal("authentication")
	}
	wired = false
	if send("test", managementOrigin, scan) != 403 {
		t.Fatal("wireless management")
	}
	wired = true
	for _, bad := range []string{`{"action":"remove","id":"radio0"}`, `{"action":"scan","radio":"eth0"}`, `{"action":"exec"}`, `{"action":"scan","radio":"radio0","nonce":"x"}`, scan + scan} {
		if send("test", managementOrigin, bad) != 400 {
			t.Fatal("unexpected input accepted", bad)
		}
	}
	h.relayMu.Lock()
	defer h.relayMu.Unlock()
	if send("test", managementOrigin, scan) != 409 {
		t.Fatal("parallel operation")
	}
}

func TestRelayPublicFields(t *testing.T) {
	var out relayReply
	if json.Unmarshal([]byte(`{"items":[{"id":"one","ssid":"test","channel":"36","key":"redact"}],"networks":[{"channel":36,"password":"redact","bssid":"redact"}]}`), &out) != nil {
		t.Fatal("invalid response")
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "redact") || !strings.Contains(string(raw), "test") {
		t.Fatal("unexpected public fields")
	}
}
