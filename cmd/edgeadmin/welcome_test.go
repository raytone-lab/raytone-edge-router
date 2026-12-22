package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

func TestWelcomeLimitedToFreshAuthorizedSessions(t *testing.T) {
	b := service{wirelessOK: true, gatewayOK: true, synced: map[string]bool{"a": true}, providerEnabled: map[string]bool{"p": true}}
	b.Owners = []owner{{KeyID: "k", policy: policy{ID: "a", WiFi: true}}}
	var events []bool
	b.notify = func(_ string, on bool) bool { events = append(events, on); return true }
	now := time.Now()
	j := join{key: "k", session: "s"}
	b.startWelcome("sta", j, now)
	if len(events) != 0 {
		t.Fatal("network-only account prompted")
	}
	b.Owners[0].Models = []string{"p/m"}
	b.startWelcome("sta", j, now)
	st := agentapi.Station{Binding: agentapi.Binding{Account: "a", Device: "device", CredentialVersion: "k"}, Identity: gateway.Identity{Session: "s"}, Active: true, Enabled: true, Models: map[string]bool{"p/m": true}}
	if !b.pendingWelcome(st, now, probeStep) || b.pendingWelcome(st, now.Add(welcomeWindow), probeStep) {
		t.Fatal("window")
	}
	other := st
	other.Identity.Session = "other"
	if b.pendingWelcome(other, now, visibleStep) {
		t.Fatal("cross session")
	}
	if !b.pendingWelcome(st, now, visibleStep) || b.pendingWelcome(st, now, probeStep) {
		t.Fatal("page dismissal")
	}
	b.stopWelcome("sta", j, now)
	j.session = "next"
	b.startWelcome("sta", j, now.Add(time.Millisecond))
	if len(events) != 3 || !events[0] || events[1] || !events[2] || b.pendingWelcome(st, now.Add(time.Millisecond), probeStep) {
		t.Fatal("rapid reconnect should immediately prompt only the new session")
	}
	st.Identity.Session = j.session
	if !b.pendingWelcome(st, now.Add(time.Millisecond), probeStep) {
		t.Fatal("reconnect delayed")
	}

	b.providerEnabled["p"] = false
	b.sweepWelcomes(now.Add(13 * time.Second))
	if len(events) != 4 || events[3] {
		t.Fatal("revocation")
	}
}
func TestProbeIsolation(t *testing.T) {
	h := probeHandler(func(_ context.Context, ip netip.Addr, _ string) probeAction {
		if ip.String() == "192.168.8.33" {
			return probeAccepted
		}
		return probeDenied
	})
	for _, tc := range []struct {
		url     string
		allowed bool
	}{
		{"captive.apple.com/hotspot-detect.html", true},
		{"www.msftconnecttest.com/redirect?next=example.org", false},
		{"www.msftconnecttest.com.evil/redirect", false},
		{"www.msftncsi.com/ncsi.txt", true},
		{"www.msftncsi.com/redirect", false},
		{"www.msftconnecttest.com/connecttest.txt?target=example.org", false},
		{"connectivitycheck.gstatic.com/generate_204", true},
		{"wifi.vivo.com.cn/generate_204", true},
		{"wifi.vivo.com.cn/", false},
		{"wifi.vivo.com.cn/generate_204?url=x", false},
		{"example.org/generate_204", false},
		{"captive.apple.com/", false},
		{"captive.apple.com/hotspot-detect.html?redirect=bad", false},
		{"ping.omacom.io/nm-check.txt", true},
		{"PING.ArchLinux.org:80/nm-check.txt", true},
		{"ping.omacom.io/nm-check.txt?url=x", false},
		{"ping.omacom.io/generate_204", false},
		{"ping.archlinux.org/", false},
		{"example.org/nm-check.txt", false},
	} {
		for _, ip := range []string{"192.168.8.33", "192.168.8.34"} {
			req := httptest.NewRequest("GET", "http://"+tc.url, nil)
			req.URL.Scheme = ""
			req.URL.Host = ""
			req.RemoteAddr = ip + ":1290"
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if tc.allowed && ip == "192.168.8.33" {
				if w.Code != 302 || w.Header().Get("Location") != lanURL {
					t.Fatal(tc.url, w.Code)
				}
			} else if w.Code != 404 || w.Header().Get("Location") != "" {
				t.Fatal("unexpected redirect")
			}
		}
	}
}

func TestWindowsProbeThenBrowser(t *testing.T) {
	for _, tc := range []struct {
		path       string
		navigation bool
		want       int
	}{
		{"/connecttest.txt", false, 200},
		{"/connecttest.txt", true, 307},
		{"/redirect", false, 307},
		{"/redirect", true, 307},
	} {
		for _, allowed := range []bool{false, true} {
			req := httptest.NewRequest("GET", tc.path, nil)
			req.Host = "WWW.MSFTCONNECTTEST.COM:80"
			req.RemoteAddr = "192.168.8.33:1234"
			if tc.navigation {
				req.Header.Set("Sec-Fetch-Mode", "navigate")
				req.Header.Set("Sec-Fetch-Dest", "document")
			}
			w := httptest.NewRecorder()
			probeHandler(func(context.Context, netip.Addr, string) probeAction {
				if allowed {
					return probeAccepted
				}
				return probeDenied
			}).ServeHTTP(w, req)
			location := w.Header().Get("Location")
			if !allowed {
				if w.Code != 404 || location != "" || w.Body.Len() != 0 {
					t.Fatal("unverified station received portal")
				}
				continue
			}
			if w.Code != tc.want || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
				t.Fatal(tc, w.Code)
			}
			if tc.want == 307 && location != lanURL {
				t.Fatal("wrong portal target")
			}
			if tc.want == 200 {
				wantContains(t, "probe fallback", w.Body.String(), "查看我的模型", "View my models")
			}
			if tc.want == 200 && (location != "" || !strings.Contains(w.Body.String(), lanURL) || strings.Contains(w.Body.String(), "Microsoft Connect Test")) {
				t.Fatal("unexpected probe body")
			}
		}
	}
}

func TestWindowsConcurrentProbeDuringRelease(t *testing.T) {
	b := service{wirelessOK: true, gatewayOK: true, synced: map[string]bool{"a": true}, providerEnabled: map[string]bool{"p": true}}
	b.Owners = []owner{{KeyID: "k", policy: policy{ID: "a", WiFi: true, Models: []string{"p/m"}}}}
	st := agentapi.Station{Binding: agentapi.Binding{Account: "a", Device: "device", CredentialVersion: "k"}, Identity: gateway.Identity{Session: "s"}, Active: true, Enabled: true, Models: map[string]bool{"p/m": true}}
	var signals []bool
	b.notify = func(_ string, on bool) bool { signals = append(signals, on); return true }
	t0 := time.Now()
	b.startWelcome("sta", join{key: "k", session: "s"}, t0)
	if b.classifyWelcome(st, t0, "windows-dns-local") != probeAccepted || b.welcomes["sta"].windows ||
		b.welcomeEvents[len(b.welcomeEvents)-1].Event != "windows-dns-local" {
		t.Fatal("local DNS must not count as Windows HTTP or a page visit")
	}
	if b.classifyWelcome(st, t0.Add(welcomeWindow), "windows-dns-local") != probeDenied {
		t.Fatal("expired DNS override")
	}
	if b.classifyWelcome(st, t0, "windows") != probeAccepted || b.classifyWelcome(st, t0, "windows-redirect") != probeAccepted || len(signals) != 1 {
		t.Fatal("background probe released the station")
	}
	if !b.pendingWelcome(st, t0, navigationStep) || b.classifyWelcome(st, t0.Add(70*time.Millisecond), "windows") != probeDraining {
		t.Fatal("late NCSI probe did not pass through")
	}
	if b.classifyWelcome(st, t0.Add(140*time.Millisecond), "visible") != probeAccepted || b.classifyWelcome(st, t0.Add(200*time.Millisecond), "windows") != probeDraining {
		t.Fatal("late probe after visibility")
	}
	other := st
	other.Identity.Session = "different"
	if b.classifyWelcome(st, t0.Add(time.Second), "windows-dns-local") != probeDenied ||
		b.classifyWelcome(other, t0, "windows-dns-local") != probeDenied {
		t.Fatal("DNS override survived release or changed sessions")
	}
	if b.classifyWelcome(other, t0, "windows") != probeDenied || b.classifyWelcome(st, t0, "windows-redirect") != probeDenied || b.classifyWelcome(st, t0.Add(2*time.Second), "windows") != probeDenied {
		t.Fatal("session scope")
	}
	b.sweepWelcomes(t0.Add(3 * time.Second))
	if len(b.welcomes) != 0 || len(signals) != 2 || !signals[0] || signals[1] {
		t.Fatal("incorrect cleanup")
	}
}

type probeTransport func(*http.Request) (*http.Response, error)

func (f probeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNCSIRequiresRealResponse(t *testing.T) {
	for _, tc := range []struct {
		code int
		body string
		want int
	}{
		{200, "Microsoft Connect Test", 200},
		{200, "Microsoft Connect Test extra", 502},
		{302, "Microsoft Connect Test", 502},
		{200, "upstream portal", 502},
		{0, "", 502},
	} {
		w := httptest.NewRecorder()
		replyNCSI(context.Background(), w, probeTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != "http://www.msftconnecttest.com/connecttest.txt" || len(r.Header) != 0 {
				t.Fatal("unexpected upstream request")
			}
			if tc.code == 0 {
				return nil, context.DeadlineExceeded
			}
			return &http.Response{StatusCode: tc.code, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		}))
		if w.Code != tc.want || (w.Code == 200 && w.Body.String() != tc.body) || (w.Code != 200 && w.Body.Len() != 0) {
			t.Fatal("incorrect NCSI response", tc, w.Code)
		}
	}
}

func TestWelcomeStartupAndDiagnosticScope(t *testing.T) {
	b := service{wirelessOK: true, synced: map[string]bool{"a": true}, providerEnabled: map[string]bool{"p": true}}
	b.Owners = []owner{{KeyID: "rbprivate", policy: policy{ID: "a", WiFi: true, Models: []string{"p/m"}}}}
	var signals []bool
	b.notify = func(_ string, on bool) bool { signals = append(signals, on); return true }
	now := time.Now()
	const mac = "02:00:00:00:00:01"
	j := join{key: "rbprivate", session: "private-session"}
	b.startWelcome(mac, j, now)
	if len(signals) != 0 {
		t.Fatal("unsynced prompt")
	}
	b.gatewayOK = true
	b.sweepWelcomes(now.Add(time.Second))
	b.sweepWelcomes(now.Add(2 * time.Second))
	b.sweepWelcomes(now.Add(welcomeWindow))
	b.sweepWelcomes(now.Add(welcomeWindow + time.Second))
	if len(signals) != 2 || !signals[0] || signals[1] || len(b.welcomes) != 0 {
		t.Fatal("missed or extended startup window")
	}
	out, err := b.dispatch(command{Action: "welcome-diagnostics"})
	data, e := json.Marshal(out)
	if err != nil || e != nil || strings.Contains(string(data), mac) || strings.Contains(string(data), "private") || !strings.Contains(string(data), "expired") {
		t.Fatal("diagnostic scope")
	}
	for i := 0; i < 100; i++ {
		b.recordWelcome("test", "page")
	}
	if len(b.welcomeEvents) != 64 {
		t.Fatal("event history not bounded")
	}
}

func TestDocumentReleasesOnlyItsStationBeforeVisible(t *testing.T) {
	r := httptest.NewRequest("GET", lanURL, nil)
	r.Header.Set("Accept", "*/*")
	if documentNavigation(r) {
		t.Fatal("background probe")
	}
	r.Header.Set("Accept", "text/html,application/xhtml+xml")
	r.Header.Set("User-Agent", "Mozilla/5.0 AppleWebKit/605.1.15")
	if !documentNavigation(r) {
		t.Fatal("WebKit navigation missed")
	}
	r.Header.Set("Sec-Fetch-Mode", "cors")
	if documentNavigation(r) {
		t.Fatal("background fetch")
	}
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	r.Header.Set("Sec-Fetch-Dest", "document")
	if !documentNavigation(r) {
		t.Fatal("browser navigation missed")
	}
	r.Header.Set("Sec-Purpose", "prefetch")
	if documentNavigation(r) {
		t.Fatal("prefetch")
	}
	b := service{wirelessOK: true, gatewayOK: true, synced: map[string]bool{"a": true}, providerEnabled: map[string]bool{"p": true}}
	b.Owners = []owner{{KeyID: "k", policy: policy{ID: "a", WiFi: true, Models: []string{"p/m"}}}}
	var events []string
	b.notify = func(mac string, on bool) bool {
		if on {
			mac = "+" + mac
		}
		events = append(events, mac)
		return true
	}
	now := time.Now()
	b.startWelcome("mac", join{key: "k", session: "s"}, now)
	b.startWelcome("pc", join{key: "k", session: "t"}, now)
	st := agentapi.Station{Binding: agentapi.Binding{Account: "a", Device: "device", CredentialVersion: "k"}, Identity: gateway.Identity{Session: "s"}, Active: true, Enabled: true, Models: map[string]bool{"p/m": true}}
	if !b.pendingWelcome(st, now, navigationStep) || b.pendingWelcome(st, now, probeStep) {
		t.Fatal("repeat redirect")
	}
	b.sweepWelcomes(now.Add(time.Second))
	if b.pendingWelcome(st, now, probeStep) || !b.pendingWelcome(st, now, visibleStep) {
		t.Fatal("rearmed or lost visibility report")
	}
	st.Identity.Session = "t"
	if !b.pendingWelcome(st, now, probeStep) || strings.Join(events, ",") != "+mac,+pc,mac" {
		t.Fatal(events)
	}
	b.notify = func(string, bool) bool { return false }
	b.pendingWelcome(st, now, navigationStep)
	b.notify = func(string, bool) bool { return true }
	if !b.pendingWelcome(st, now, visibleStep) || len(b.welcomes) != 0 {
		t.Fatal("missed release retry")
	}
}

func TestWindowsOneShotComparison(t *testing.T) {
	b, err := openService(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	b.wirelessOK, b.gatewayOK = true, true
	b.synced["a"] = true
	b.providerEnabled = map[string]bool{"p": true}
	b.notify = func(string, bool) bool { return true }
	b.Owners = []owner{{KeyID: "k", Version: 1, policy: policy{ID: "a", WiFi: true, Models: []string{"p/m"}}}}
	prior := join{key: "k", session: "before"}
	if _, err = b.db.Exec(`INSERT INTO sessions VALUES ('before','a',1,?,'5 GHz',unixepoch()-60,unixepoch()),('stale','a',1,?,'5 GHz',unixepoch()-95000,unixepoch()-94000),('rotated','a',0,?,'5 GHz',unixepoch()-200,unixepoch()-150)`, deviceID(b.Salt, "target"), deviceID(b.Salt, "target"), deviceID(b.Salt, "target")); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	arm := func(session string) error {
		_, err := b.dispatch(command{Action: "windows-302-once", Session: session})
		return err
	}
	st := agentapi.Station{Binding: agentapi.Binding{Account: "a", Device: deviceID(b.Salt, "target"), CredentialVersion: "k"}, Identity: gateway.Identity{Session: "before"}, Active: true, Enabled: true, Models: map[string]bool{"p/m": true}}
	check := func(path string, want int, event string) {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "www.msftconnecttest.com"
		r.RemoteAddr = "192.168.8.33:38000"
		out := httptest.NewRecorder()
		probeHandler(func(_ context.Context, _ netip.Addr, kind string) probeAction {
			return b.classifyWelcome(st, now, kind)
		}).ServeHTTP(out, r)
		if out.Code != want || b.welcomeEvents[len(b.welcomeEvents)-1].Event != event {
			t.Fatal(out.Code, event)
		}
		if want/100 == 3 && out.Header().Get("Location") != lanURL {
			t.Fatal("incorrect redirect")
		}
	}
	b.startWelcome("target", prior, now)
	if arm("unknown") == nil || arm("stale") == nil || arm("rotated") == nil || arm("before") != nil || b.nextWindows == nil {
		t.Fatal("session selection")
	}
	check("/connecttest.txt", 200, "windows-200")
	b.startWelcome("other", join{key: "k", session: "other"}, now)
	st.Identity.Session = "other"
	st.Device = deviceID(b.Salt, "other")
	check("/connecttest.txt", 200, "windows-200")
	st.Identity.Session = "next"
	st.Device = deviceID(b.Salt, "target")
	b.startWelcome("target", join{key: "k", session: "next"}, now)
	if b.nextWindows != nil {
		t.Fatal("comparison not consumed")
	}
	for range 2 {
		check("/connecttest.txt", 302, "windows-302")
	}
	check("/redirect", 307, "windows-redirect-307")
	st.Enabled = false
	check("/connecttest.txt", 404, "windows-denied")
	st.Enabled = true
	if !b.pendingWelcome(st, now, navigationStep) || b.classifyWelcome(st, now, "windows") != probeDraining {
		t.Fatal("release/recheck")
	}
	st.Identity.Session = "later"
	b.startWelcome("target", join{key: "k", session: "later"}, now)
	check("/connecttest.txt", 200, "windows-200")
	if arm("before") != nil || arm("") != nil || b.nextWindows != nil {
		t.Fatal("cancel")
	}
	if arm("before") != nil {
		t.Fatal("setup")
	}
	b.sweepWelcomes(now.Add(11 * time.Minute))
	if b.nextWindows != nil {
		t.Fatal("expired")
	}
	b.providerEnabled["p"] = false
	if arm("before") == nil {
		t.Fatal("revoked")
	}
}
