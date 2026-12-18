package main

import (
	"bytes"
	"encoding/json"
	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCurrentPassword(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	b, err := openService(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { b.db.Close() }()
	secret, err := b.update(command{Action: "create", policy: policy{Name: "alice", WiFi: true}})
	if err != nil {
		t.Fatal(err)
	}
	a := b.Owners[0]
	var raw []byte
	if b.db.QueryRow("select data from config where id=1").Scan(&raw) != nil || len(a.Sealed) == 0 || bytes.Contains(raw, []byte(secret)) {
		t.Fatal("storage")
	}
	kid := a.KeyID
	c := command{Action: "reveal", policy: a.policy}
	h := consoleHandler{wiredMAC: func(netip.Addr) string { return testAdminMAC }, service: b, sessions: map[string]consoleSession{"active": {mac: testAdminMAC, expires: time.Now().Add(time.Minute)}}}
	post := func(session string, cmd command) *httptest.ResponseRecorder {
		body, _ := json.Marshal(cmd)
		r := httptest.NewRequest("POST", "/api/accounts", bytes.NewReader(body))
		r.Host = management
		r.RemoteAddr = testAdminIP + ":3333"
		r.Header.Set("X-Edge-Console", "1")
		r.Header.Set("X-Edge-Session", session)
		r.Header.Set("Origin", managementOrigin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if post("", c).Code != 401 {
		t.Fatal("no login")
	}
	w := post("active", c)
	var result struct{ Pass string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Pass != secret || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("admin access")
	}
	if _, err = b.dispatch(c); err == nil {
		t.Fatal("reveal must require an authenticated wired console")
	}
	b.Owners[0].Sealed = nil
	c.Action = "restore-pass"
	c.Pass = strings.Repeat("x", 24)
	if post("active", c).Code != 400 || b.restorePassword(c) == nil {
		t.Fatal("bad import")
	}
	c.Pass = secret
	if b.restorePassword(c) != nil || b.Owners[0].KeyID != kid || b.restorePassword(c) == nil {
		t.Fatal("import must preserve existing access")
	}
	next, err := b.update(command{Action: "rotate", policy: a.policy})
	if err != nil || next == secret {
		t.Fatal("rotation")
	}
	if _, err = b.reveal(c); err == nil {
		t.Fatal("stale revision")
	}
	b.db.Close()
	b, err = openService(path)
	if err != nil {
		t.Fatal(err)
	}
	c = command{Action: "reveal", policy: b.Owners[0].policy}
	if v, e := b.reveal(c); e != nil || v["pass"] != next {
		t.Fatal("restart")
	}
	b.Owners[0].Sealed = a.Sealed
	if _, e := b.reveal(c); e == nil {
		t.Fatal("replay")
	}
	if os.Remove(b.keyPath) != nil {
		t.Fatal("temp key")
	}
	if _, e := b.update(command{Action: "rotate", policy: c.policy}); e == nil {
		t.Fatal("overwrote missing key")
	}
}

func TestPublicListenerBoundary(t *testing.T) {
	h := new(service).public(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		peer, host, path, origin string
		code                     int
	}{
		{"192.168.8.7", lanAddress, "/v1/models", "", 204},
		{"192.168.8.7", lanAddress, "/capport", "", 404},
		{"192.168.8.7", management, "/v1/models", "", 404},
		{"192.168.8.7", lanAddress, "/v1/models", "https://example.com", 404},
		{"192.168.9.2", lanAddress, "/v1/models", "", 404},
	} {
		r := httptest.NewRequest("GET", tc.path, nil)
		r.Host = tc.host
		r.RemoteAddr = tc.peer + ":4000"
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("X-Forwarded-For", "192.168.8.7")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Errorf("%+v got %d", tc, w.Code)
		}
	}
}

func TestProviderVault(t *testing.T) {
	b, err := openService(filepath.Join(t.TempDir(), "edge.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	spec := gateway.Catalog()["rb-kimi"]
	b.Providers["rb-kimi"] = modelList{"first"}
	const secret = "mock-private-value-last"
	change := providerChange{ID: "rb-kimi", Protocol: spec.Protocol, URL: spec.URL, Key: secret}
	if b.restoreProvider(change) != nil || b.restoreProvider(change) == nil {
		t.Fatal("import should only fill a missing key")
	}
	raw, _ := json.Marshal(b.state)
	if bytes.Contains(raw, []byte(secret)) || b.poolViews()[change.ID]["rows"].([]object)[0]["mask"] != "mock••••••••last" {
		t.Fatal("provider not protected")
	}
	if _, err := b.dispatch(command{Action: "reveal-provider", Provider: change}); err == nil {
		t.Fatal("private socket revealed key")
	}
	h := consoleHandler{wiredMAC: func(netip.Addr) string { return testAdminMAC }, service: b, sessions: map[string]consoleSession{"active": {mac: testAdminMAC, expires: time.Now().Add(time.Minute)}}}
	for _, session := range []string{"", "active"} {
		r := httptest.NewRequest("POST", "/api/accounts", strings.NewReader(`{"action":"reveal-provider","provider":{"id":"rb-kimi"}}`))
		r.Host = management
		r.RemoteAddr = testAdminIP + ":7777"
		r.Header.Set("Origin", managementOrigin)
		r.Header.Set("X-Edge-Console", "1")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Edge-Session", session)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if session == "" && (w.Code != 401 || strings.Contains(w.Body.String(), secret)) || session != "" && (w.Code != 200 || !strings.Contains(w.Body.String(), secret) || w.Header().Get("Cache-Control") != "no-store") {
			t.Fatal("console disclosure policy")
		}
	}
	spec.URL = "https://example.com"
	if _, err := b.pool(change.ID, spec); err == nil {
		t.Fatal("wrong destination")
	}
}

func TestProviderPool(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	b, err := openService(path)
	if err != nil {
		t.Fatal(err)
	}
	id := "iruidong"
	spec := b.catalog()[id]
	b.Providers[id] = modelList{"model"}
	const a, bad, c = "local-demo-alpha", "local-demo-bravo", "local-demo-charlie"
	g, err := b.passwordCipher()
	if err != nil {
		t.Fatal(err)
	}
	b.ProviderKeys = map[string][]byte{id: g.Seal(nil, nil, []byte(a), providerScope(id, spec))}
	change := providerChange{ID: id, Revision: b.poolRevision(id), Keys: []keyChange{{Key: c}, {Ref: gateway.KeyRef(a)}, {Key: bad, Off: true}}}
	old, next, err := b.resolvePool(change, spec)
	if err != nil || old[0].Key != a || strings.Join(next.enabled(), " ") != c+" "+a {
		t.Fatal("migration or enabled set")
	}
	for _, rows := range [][]keyChange{{{Key: a}, {Key: a}}, {{Key: a, Off: true}}, {{Ref: "unknown"}}, {{Key: a, Ref: gateway.KeyRef(a)}}, {{Key: a + "," + bad}}} {
		invalid := change
		invalid.Keys = rows
		if _, _, err := b.resolvePool(invalid, spec); err == nil {
			t.Fatal("accepted invalid key set")
		}
	}
	s := b.state
	if b.sealPool(&s, id, spec, next) != nil || b.save(s) != nil {
		t.Fatal("write")
	}
	b.db.Close()
	b, err = openService(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	if _, _, err := b.resolvePool(change, spec); err == nil {
		t.Fatal("stale form")
	}
	view, _ := json.Marshal(b.poolViews())
	raw, _ := json.Marshal(b.state)
	for _, k := range []string{a, bad, c} {
		if bytes.Contains(raw, []byte(k)) || bytes.Contains(view, []byte(k)) {
			t.Fatal("exposed key")
		}
		got, err := b.revealProvider(providerChange{ID: id, Ref: gateway.KeyRef(k)})
		if err != nil || got["key"] != k {
			t.Fatal("individual key")
		}
	}
	if _, e := b.revealProvider(providerChange{ID: id}); e == nil {
		t.Fatal("ambiguous key")
	}
}
