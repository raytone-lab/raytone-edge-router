package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/raytone-lab/raytone-edge-router/pilot/console"
)

const management = "192.168.8.1:18882"
const managementOrigin = "http://" + management
const adminWiFi = "192.168.9.1:18882"

var adminSubnet = netip.MustParsePrefix("192.168.9.0/24")

type consoleSession struct {
	mac     string
	expires time.Time
}

type consoleHandler struct {
	service    *service
	relayMu    sync.Mutex
	mu         sync.Mutex
	sessions   map[string]consoleSession
	attempt    time.Time
	wiredMAC   func(netip.Addr) string
	wifiMAC    func(netip.Addr) string
	verify     func(context.Context, string) bool
	relayWired func() bool
}

// OpenWrt validates the password locally. The short-lived rpcd result is never
// exposed to a browser or reused for router commands.
func checkAdmin(ctx context.Context, pass string) bool {
	if pass == "" || len(pass) > 512 {
		return false
	}
	payload, _ := json.Marshal(object{"jsonrpc": "2.0", "id": 1, "method": "call", "params": []any{"00000000000000000000000000000000", "session", "login", object{"username": "root", "password": pass, "timeout": 5}}})
	req, err := http.NewRequestWithContext(ctx, "POST", "http://127.0.0.1/ubus", bytes.NewReader(payload))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := client.Do(req)
	var reply struct{ Result []json.RawMessage }
	if !decode(r, err, &reply) || len(reply.Result) != 2 || string(reply.Result[0]) != "0" {
		return false
	}
	var login struct {
		Session string `json:"ubus_rpc_session"`
		Data    struct{ Username string }
	}
	return json.Unmarshal(reply.Result[1], &login) == nil && len(login.Session) == 32 && login.Data.Username == "root"
}
func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func (h *consoleHandler) login(w http.ResponseWriter, r *http.Request, raw []byte, mac string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	if now.Before(h.attempt) {
		respond(w, 429, object{"error": "busy"})
		return
	}
	h.attempt = now.Add(2 * time.Second)
	var c struct{ Pass string }
	if json.Unmarshal(raw, &c) != nil || !h.verify(r.Context(), c.Pass) {
		respond(w, 401, object{"error": "login"})
		return
	}
	for id, session := range h.sessions {
		if !now.Before(session.expires) {
			delete(h.sessions, id)
		}
	}
	if len(h.sessions) >= 16 {
		respond(w, 429, object{"error": "busy"})
		return
	}
	id := token(32)
	h.sessions[id] = consoleSession{mac: mac, expires: now.Add(30 * time.Minute)}
	respond(w, 200, object{"session": id})
}
func (h *consoleHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.console(w, r, management, lanSubnet, h.wiredMAC)
}

// Select the trust boundary by the listening socket, never Host or proxy headers.
func (h *consoleHandler) wireless(w http.ResponseWriter, r *http.Request) {
	h.console(w, r, adminWiFi, adminSubnet, h.wifiMAC)
}

func (h *consoleHandler) console(w http.ResponseWriter, r *http.Request, address string, subnet netip.Prefix, identify func(netip.Addr) string) {
	expectedOrigin := "http://" + address
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	origin := r.Header.Get("Origin")
	if err != nil || !subnet.Contains(peer.Addr()) || r.TLS != nil || r.Host != address || r.URL.IsAbs() || r.URL.RawQuery != "" || r.URL.ForceQuery || (origin != "" && origin != expectedOrigin) || identify == nil {
		respond(w, 403, object{"error": "denied"})
		return
	}
	mac := identify(peer.Addr())
	if mac == "" {
		respond(w, 403, object{"error": "denied"})
		return
	}
	if address == adminWiFi {
		mac = "wifi/" + mac
	}
	if r.Method == "GET" {
		if logo, ok := strings.CutPrefix(r.URL.Path, "/logos/"); ok && !strings.Contains(logo, "/") && strings.HasSuffix(logo, ".svg") {
			if data, err := console.Assets.ReadFile("logos/" + logo); err == nil {
				w.Header().Set("Content-Type", "image/svg+xml")
				w.Write(data)
				return
			}
		}
		name := map[string]string{"/": "index.html", "/tokens.css": "tokens.css", "/app.css": "app.css", "/i18n.js": "i18n.js", "/app.js": "app.js", "/uplinks.js": "uplinks.js", "/favicon.svg": "favicon.svg", "/favicon.ico": "favicon.svg"}[r.URL.Path]
		if name != "" {
			data, _ := console.Assets.ReadFile(name)
			types := map[string]string{"index.html": "text/html", "tokens.css": "text/css", "app.css": "text/css", "i18n.js": "text/javascript", "app.js": "text/javascript", "uplinks.js": "text/javascript", "favicon.svg": "image/svg+xml"}
			w.Header().Set("Content-Type", types[name]+"; charset=utf-8")
			w.Write(data)
			return
		}
	}
	if r.Header.Get("X-Edge-Console") != "1" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		respond(w, 403, object{"error": "denied"})
		return
	}
	var raw []byte
	if r.Method == "POST" {
		if origin != expectedOrigin || r.Header.Get("Content-Type") != "application/json" {
			respond(w, 403, object{"error": "denied"})
			return
		}
		var err error
		raw, err = io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<10))
		if err != nil {
			respond(w, 413, object{})
			return
		}
		if r.URL.Path == "/api/login" {
			h.login(w, r, raw, mac)
			return
		}
	}
	id := r.Header.Get("X-Edge-Session")
	h.mu.Lock()
	session := h.sessions[id]
	logout := r.URL.Path == "/api/logout" && r.Method == "POST"
	if logout && session.mac == mac {
		delete(h.sessions, id)
	}
	h.mu.Unlock()
	if session.mac != mac || !time.Now().Before(session.expires) {
		respond(w, 401, object{"error": "login"})
		return
	}
	if logout {
		respond(w, 200, object{})
		return
	}
	if r.URL.Path == "/api/management" {
		h.managementSettings(w, r, raw)
		return
	}
	if r.URL.Path == "/api/uplinks" {
		h.uplinks(w, r, raw)
		return
	}
	var c command
	switch {
	case r.Method == "GET" && r.URL.Path == "/api/accounts":
		c.Action = "status"
	case r.Method == "GET" && r.URL.Path == "/api/devices":
		c.Action = "snapshot"
	case r.Method == "POST" && r.URL.Path == "/api/accounts":
		if json.Unmarshal(raw, &c) != nil {
			respond(w, 400, object{"error": "invalid"})
			return
		}
		switch c.Action {
		case "reveal", "reveal-provider":
			var result object
			var err error
			if c.Action == "reveal-provider" {
				result, err = h.service.revealProvider(c.Provider)
			} else {
				result, err = h.service.reveal(c)
			}
			if err != nil {
				respond(w, 409, safeError(err))
				return
			}
			respond(w, 200, result)
			return
		case "create", "edit", "rotate", "sessions", "disconnect", "providers", "provider-switch", "fetch-models", "audit", "remove":
		default:
			respond(w, 400, object{"error": "invalid"})
			return
		}
	default:
		respond(w, 404, object{})
		return
	}
	result, e := h.service.dispatch(c)
	if e != nil {
		respond(w, 409, safeError(e))
		return
	}
	respond(w, 200, result)
}
func safeError(e error) object {
	switch e.Error() {
	case "credential", "invalid", "conflict", "provider", "discovery", "endpoint", "duplicate", "history":
		return object{"error": e.Error()}
	}
	return object{"error": "unavailable"}
}
