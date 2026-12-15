// Package agentapi serves the two OpenAI endpoints exposed to LAN Agents.
package agentapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

// Binding survives a reconnect, but not a Wi-Fi credential rotation.
type Binding struct{ Account, CredentialVersion, Device string }
type Grant struct {
	Binding
	Expires time.Time
	Revoked bool
}

type Station struct {
	Binding
	Identity        gateway.Identity
	Active, Enabled bool
	GatewayKey      string
	Models          map[string]bool
}

type Digest = [sha256.Size]byte

// Lookup must consult fresh AP authorization and anti-spoofing state for the
// actual TCP peer, independent of the grant. Never infer a station from a key.
type Lookup func(context.Context, netip.Addr, Digest) (Station, Grant)

// Meter reserves the account balance before forwarding. Each reservation gets
// its own upstream correlation ID, linked locally to the wireless session.
type Meter func(context.Context, Station, string, json.RawMessage) (string, int)

type Handler struct {
	Reserve Meter
	lookup  Lookup
	accept  func(*http.Request, string) bool
	slots   chan struct{}
	list    func(context.Context, string, gateway.Identity) (*http.Response, error)
	chat    func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error)
}

func newHandler(lookup Lookup, accept func(*http.Request, string) bool) *Handler {
	return &Handler{lookup: lookup, accept: accept, slots: make(chan struct{}, 2), list: gateway.Models, chat: gateway.Completions}
}

func fail(w http.ResponseWriter, status int, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": reason, "type": "edge_error", "code": reason}})
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	path := r.URL.EscapedPath()
	if r.URL.RawQuery != "" || (path != "/v1/models" && path != "/v1/chat/completions") {
		fail(w, 404, "unknown_endpoint")
		return
	}
	list := path == "/v1/models"
	method := "POST"
	if list {
		method = "GET"
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		fail(w, 405, "wrong_method")
		return
	}
	auth := strings.Fields(r.Header.Get("Authorization"))
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || len(r.Header.Values("Authorization")) != 1 || len(auth) != 2 || !strings.EqualFold(auth[0], "Bearer") || !h.accept(r, auth[1]) {
		fail(w, 401, "invalid_api_key")
		return
	}
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	default:
		fail(w, 429, "edge_busy")
		return
	}
	var chat *chatRequest
	const idle = 2 * time.Minute
	timeout := idle
	if !list {
		typ, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if e != nil || typ != "application/json" || r.Header.Get("Content-Encoding") != "" {
			fail(w, 415, "json_required")
			return
		}
		data, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
		if e != nil {
			fail(w, 413, "invalid_or_oversize_body")
			return
		}
		chat = payload(data)
		if chat == nil {
			fail(w, 400, "invalid_chat_request")
			return
		}
		// Bound long generations by the requested output budget. A stalled
		// stream must not occupy one of the two slots for the whole window.
		timeout = max(idle, 30*time.Minute*time.Duration(chat.output)/maxOutputTokens)
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	st, g := h.lookup(ctx, peer.Addr().Unmap(), sha256.Sum256([]byte(auth[1])))
	if g.Revoked || !time.Now().Before(g.Expires) || g.Account == "" || g.CredentialVersion == "" {
		fail(w, 401, "invalid_api_key")
		return
	}
	if !st.Active || g.Device == "" || st.Binding != g.Binding || st.Identity.Session == "" || !st.Identity.Address.IsGlobalUnicast() {
		fail(w, 403, "wifi_binding_required")
		return
	}
	if !st.Enabled || st.GatewayKey == "" || len(st.Models) == 0 {
		fail(w, 403, "model_forbidden")
		return
	}
	routes := Routes(st.Models)
	var resp *http.Response
	var stalled *time.Timer
	if list {
		resp, err = h.list(ctx, st.GatewayKey, st.Identity)
	} else {
		route := routes[chat.model]
		if route == "" {
			fail(w, 403, "model_forbidden")
			return
		}
		if strings.HasPrefix(route, "auto/") {
			// Magpie only lists this group if the caller key covers all members.
			catalog, e := h.list(ctx, st.GatewayKey, st.Identity)
			if e != nil {
				fail(w, 503, "gateway_unavailable")
				return
			}
			ids := readModels(catalog.Body)
			catalog.Body.Close()
			if catalog.StatusCode != 200 || !ids[route] {
				fail(w, 403, "model_forbidden")
				return
			}
		}
		chat.fields["model"], _ = json.Marshal(route)
		body, e := json.Marshal(chat.fields)
		if e != nil {
			fail(w, 400, "invalid_chat_request")
			return
		}
		if h.Reserve != nil {
			id, status := h.Reserve(ctx, st, route, body)
			if status != 0 {
				fail(w, status, map[int]string{403: "policy_changed", 429: "daily_budget", 503: "ledger_unavailable"}[status])
				return
			}
			st.Identity.Session = id
		}
		if timeout > idle {
			// Override the server's short write timeout only for this response.
			deadline, _ := ctx.Deadline()
			http.NewResponseController(w).SetWriteDeadline(deadline.Add(10 * time.Second))
			if chat.stream {
				stalled = time.AfterFunc(idle, cancel)
				defer stalled.Stop()
			}
		}
		resp, err = h.chat(ctx, st.GatewayKey, st.Identity, body)
	}
	if err != nil {
		fail(w, 503, "gateway_unavailable")
		return
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200:
	case 400, 403, 429:
		fail(w, resp.StatusCode, "gateway_rejected")
		return
	default:
		fail(w, 503, "gateway_unavailable")
		return
	}
	if list {
		models(w, resp.Body, routes)
		return
	}
	typ, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if typ != "application/json" && typ != "text/event-stream" {
		fail(w, 502, "invalid_response")
		return
	}
	w.Header().Set("Content-Type", typ)
	if typ == "text/event-stream" {
		streamReply(w, resp.Body, chat.model, func() {
			if stalled != nil {
				stalled.Reset(idle)
			}
		})
		return
	}
	data, e := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if e != nil || len(data) > 4<<20 {
		fail(w, 502, "invalid_response")
		return
	}
	out := publicReply(data, chat.model)
	if out == nil {
		fail(w, 502, "invalid_response")
		return
	}
	w.Write(out)
}

func readModels(body io.Reader) map[string]bool {
	var page struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	data, err := io.ReadAll(io.LimitReader(body, (512<<10)+1))
	if err != nil || len(data) > 512<<10 || json.Unmarshal(data, &page) != nil || page.Data == nil {
		return nil
	}
	ids := map[string]bool{}
	for _, item := range page.Data {
		ids[item.ID] = true
	}
	return ids
}
func models(w http.ResponseWriter, body io.Reader, routes map[string]string) {
	ids := readModels(body)
	if ids == nil {
		fail(w, 502, "invalid_catalogue")
		return
	}
	out := []map[string]any{}
	for _, id := range slices.Sorted(maps.Keys(routes)) {
		if ids[routes[id]] {
			out = append(out, map[string]any{"id": id, "object": "model", "created": 0, "owned_by": "raytone-edge-router"})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": out})
}
