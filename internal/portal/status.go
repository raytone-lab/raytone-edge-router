// Package portal advertises an optional user page on a network with unrestricted
// Internet access. An advertised URL carries no authority to use the service.
package portal

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
)

// Resolve must confirm the peer's live AP session, credential version and
// effective account permissions. Unknown/conflicting mappings return no station.
type Resolve func(context.Context, netip.Addr) (agentapi.Station, error)

type status struct {
	Captive bool   `json:"captive"`
	Venue   string `json:"venue-info-url,omitempty"`
}

func New(page string, resolve Resolve) (http.Handler, error) {
	u, err := url.Parse(page)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(page, "?#") || resolve == nil {
		return nil, errors.New("expected a fixed HTTPS page and session resolver")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if r.TLS == nil || r.URL.EscapedPath() != "/capport" || r.URL.RawQuery != "" || r.URL.ForceQuery {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var result status
		if peer, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
			ctx, cancel := context.WithTimeout(r.Context(), time.Second)
			defer cancel()
			ip := peer.Addr().Unmap()
			st, e := resolve(ctx, ip)
			if e == nil && ctx.Err() == nil && ip.IsGlobalUnicast() && st.Identity.Address.Unmap() == ip && st.Identity.Session != "" && st.Active && st.Enabled && st.Device != "" && st.Account != "" && st.CredentialVersion != "" {
				for _, allowed := range st.Models {
					if allowed {
						result.Venue = page
						break
					}
				}
			}
		}
		w.Header().Set("Content-Type", "application/captive+json")
		json.NewEncoder(w).Encode(result)
	}), nil
}
