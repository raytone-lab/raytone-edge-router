package portal

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
)

func TestDiscoveryFollowsLiveSession(t *testing.T) {
	var st agentapi.Station
	st.Account, st.Device, st.CredentialVersion = "a", "A1", "v1"
	st.Identity.Address = netip.MustParseAddr("192.0.2.5")
	st.Identity.Session = "private"
	st.Models = map[string]bool{"example": true}
	st.Active, st.Enabled = true, true
	var lookupErr error
	handler, err := New("https://ai.example.com/", func(ctx context.Context, addr netip.Addr) (agentapi.Station, error) {
		return st, lookupErr
	})
	if err != nil {
		t.Fatal(err)
	}
	check := func(peer string, want bool) {
		t.Helper()
		req := httptest.NewRequest("GET", "https://edge.example.com/capport", nil)
		req.RemoteAddr = peer + ":4444"
		req.Header.Set("X-Forwarded-For", "192.0.2.5")
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		expected := `{"captive":false}`
		if want {
			expected = `{"captive":false,"venue-info-url":"https://ai.example.com/"}`
		}
		if out.Code != 200 || strings.TrimSpace(out.Body.String()) != expected || out.Header().Get("Content-Type") != "application/captive+json" || !strings.Contains(out.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("unexpected discovery result", out.Body.String())
		}
	}
	check("192.0.2.5", true)
	check("192.0.2.7", false)
	st.Enabled = false
	check("192.0.2.5", false)
	st.Enabled = true
	st.Active = false
	check("192.0.2.5", false)
	st.Active = true
	lookupErr = errors.New("ambiguous session")
	check("192.0.2.5", false)
}
