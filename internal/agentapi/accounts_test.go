package agentapi

import (
	"context"
	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestSharedWiFiPassword(t *testing.T) {
	issue := func() (string, Digest) {
		p, d, e := NewWiFiPassword()
		if e != nil {
			t.Fatal(e)
		}
		return p, d
	}
	a, da := issue()
	b, db := issue()
	ip := netip.MustParseAddr
	snap := Snapshot{ValidUntil: time.Now().Add(time.Minute), Accounts: []Account{
		{ID: "lin", KeyID: "wa3", PasswordDigest: da, WiFi: true, ModelsEnabled: true, Models: map[string]bool{"ok": true}, GatewayKey: "internal"},
		{ID: "zhou", KeyID: "wb1", PasswordDigest: db, WiFi: true},
	}, Online: []Connection{
		{"phone", "s1", "ap0", "wa3", ip("192.168.8.10"), true},
		{"mac", "s2", "ap1", "wa3", ip("192.168.8.11"), true},
		{"pad", "s3", "ap0", "wb1", ip("192.168.8.12"), true},
	}}
	h := NewAccounts(func(context.Context) (Snapshot, error) { return snap, nil }, "192.168.8.1:18885")
	calls := 0
	h.list = func(_ context.Context, key string, id gateway.Identity) (*http.Response, error) {
		calls++
		if key != "internal" || id.Session != map[string]string{"192.168.8.10": "s1", "192.168.8.11": "s2"}[id.Address.String()] {
			t.Fatal("wrong gateway identity")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"ok"}]}`))}, nil
	}
	check := func(idx int, pass, protocol string, status int) {
		t.Helper()
		r := httptest.NewRequest("GET", protocol+"://edge.test/v1/models", nil)
		r.RemoteAddr = snap.Online[idx].Address.String() + ":2222"
		if protocol == "lan" || protocol == "wrong" {
			r.TLS = nil
			r.Host = "192.168.8.1:18885"
			addr := &net.TCPAddr{IP: net.ParseIP("192.168.8.1"), Port: 18885}
			if protocol == "wrong" {
				addr.Port = 18882
			}
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, addr))
		}
		r.Header.Set("Authorization", "Bearer "+pass)
		r.Header.Set("X-Forwarded-For", "192.168.8.10")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status || strings.Contains(w.Body.String(), pass) {
			t.Fatalf("device %d got %d, want %d", idx, w.Code, status)
		}
	}
	count := func(owner string, n int) {
		t.Helper()
		rows, e := snap.Devices(owner)
		if e != nil || len(rows) != n {
			t.Errorf("%s: got %d devices, expected %d: %v", owner, len(rows), n, e)
		}
	}
	count("lin", 2)
	count("zhou", 1)
	check(0, a, "https", 200)
	check(1, a, "https", 200)
	check(0, a, "http", 401)
	check(0, a, "lan", 200)
	check(0, a, "wrong", 401)
	check(2, a, "lan", 403)
	check(2, b, "lan", 403)
	check(2, b, "https", 403)
	check(2, a, "https", 403)
	check(0, b, "https", 403)
	snap.Accounts[0].ModelsEnabled = false
	check(0, a, "https", 403)
	count("lin", 2)
	snap.Accounts[0].ModelsEnabled = true
	snap.Online[0].SourceVerified = false
	check(0, a, "https", 403)
	snap.Online[0].SourceVerified = true
	c, dc := issue()
	snap.Accounts[0].PasswordDigest = dc
	snap.Accounts[0].KeyID = "wa4"
	count("lin", 0)
	count("zhou", 1)
	check(0, a, "https", 401)
	check(0, c, "https", 403)
	snap.Online[0].KeyID = "wa4"
	check(0, c, "https", 200)
	snap.Online[1].Address = snap.Online[0].Address
	check(0, c, "https", 401)
	if _, e := snap.Devices("lin"); e == nil {
		t.Fatal("ambiguous address accepted")
	}
	snap.Online = snap.Online[:1]
	snap.ValidUntil = time.Now().Add(-time.Second)
	check(0, c, "https", 401)
	if calls != 4 {
		t.Fatal("rejected request reached gateway")
	}
}
