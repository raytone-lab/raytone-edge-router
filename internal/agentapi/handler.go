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

const streamIdle = 2 * time.Minute

// MaxConcurrent bounds the shared LAN listeners and the gateway caller policy.
// A single Agent may send its title and chat requests together.
const MaxConcurrent = 2

type Handler struct {
	Reserve     Meter
	RateLimited func(requestID string)
	lookup      Lookup
	accept      func(*http.Request, string) bool
	slots       chan struct{}
	list        func(context.Context, string, gateway.Identity) (*http.Response, error)
	chat        func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error)
}

func newHandler(lookup Lookup, accept func(*http.Request, string) bool) *Handler {
	return &Handler{lookup: lookup, accept: accept, slots: make(chan struct{}, MaxConcurrent), list: gateway.Models, chat: gateway.Completions}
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
	timeout := streamIdle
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
		timeout = max(streamIdle, 30*time.Minute*time.Duration(chat.output)/maxOutputTokens)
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
			if catalog.StatusCode != http.StatusOK {
				defer catalog.Body.Close()
				relay(w, catalog, nil)
				return
			}
			ids := readModels(catalog.Body)
			catalog.Body.Close()
			if !ids[route] {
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
		if timeout > streamIdle {
			// Override the server's short write timeout only for this response.
			deadline, _ := ctx.Deadline()
			http.NewResponseController(w).SetWriteDeadline(deadline.Add(10 * time.Second))
			if chat.stream {
				stalled = time.AfterFunc(streamIdle, cancel)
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
	if !list && h.Reserve != nil && h.RateLimited != nil && resp.StatusCode == http.StatusTooManyRequests {
		h.RateLimited(st.Identity.Session)
	}
	if list && resp.StatusCode == http.StatusOK {
		models(w, resp.Body, routes)
		return
	}
	relay(w, resp, stalled)
}

// Keep the upstream status and body, including non-JSON errors and SSE framing.
// Only client-facing response metadata may cross the gateway boundary.
func relay(w http.ResponseWriter, resp *http.Response, stalled *time.Timer) {
	header := w.Header()
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	header["Content-Type"] = nil // Don't sniff a missing upstream media type.
	for name, values := range resp.Header {
		field := strings.ToLower(name)
		switch field {
		case "content-type", "content-encoding", "content-language", "retry-after", "request-id", "x-request-id", "ratelimit", "ratelimit-policy":
		default:
			if !strings.HasPrefix(field, "x-ratelimit-") && !strings.HasPrefix(field, "ratelimit-") {
				continue
			}
		}
		header[http.CanonicalHeaderKey(name)] = values
	}
	w.WriteHeader(resp.StatusCode)
	media, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
	ctrl := http.NewResponseController(w)
	buf := make([]byte, 16<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if stalled != nil {
				stalled.Reset(streamIdle)
			}
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return
			}
			if media == "text/event-stream" && ctrl.Flush() != nil {
				return
			}
		}
		if err == io.EOF {
			return
		}
		if err != nil {
			// After headers, a broken upstream must not look like a complete reply.
			panic(http.ErrAbortHandler)
		}
	}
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
			out = append(out, map[string]any{"id": id, "object": "model"})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": out})
}
