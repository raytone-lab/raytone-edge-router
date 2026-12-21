package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
)

func wantContains(t *testing.T, label, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Fatalf("%s missing %q", label, want)
		}
	}
}

func wantNotContains(t *testing.T, label, text string, bans ...string) {
	t.Helper()
	for _, ban := range bans {
		if strings.Contains(text, ban) {
			t.Fatalf("%s contains forbidden %q", label, ban)
		}
	}
}

func setupFixtures(t *testing.T) []setupDownload {
	t.Helper()
	dir := t.TempDir()
	var entries []string
	for _, name := range []string{"windows-amd64", "darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64"} {
		sum := sha256.Sum256([]byte(name))
		digest := hex.EncodeToString(sum[:])
		if err := os.WriteFile(filepath.Join(dir, "setup-"+digest+".bin"), []byte(name), 0444); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, name+":"+digest)
	}
	manifest := strings.Join(entries, ",")
	for _, bad := range []string{"", strings.Join(entries[1:], ","), manifest + "," + entries[0], strings.Replace(manifest, "linux-arm64", "linux-386", 1)} {
		if len(loadPackages(dir, bad)) != 0 {
			t.Fatal("accepted incomplete or ambiguous manifest")
		}
	}
	files := loadPackages(dir, manifest)
	if len(files) != 7 {
		t.Fatal("missing setup files")
	}
	prev := setupDownloads
	setupDownloads = func() []setupDownload { return files }
	t.Cleanup(func() {
		setupDownloads = prev
		for _, f := range files {
			if f.File != nil {
				f.File.Close()
			}
		}
	})
	return files
}

func TestScriptOnlyExecutesVerifiedMatchingPackageAndCleansUp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires sh")
	}
	for _, platform := range []string{"darwin", "linux"} {
		for _, cpu := range []string{"x86_64", "amd64", "arm64", "aarch64", "i686"} {
			for _, downloader := range []string{"curl", "wget", "busybox"} {
				dir := t.TempDir()
				for _, util := range []string{"rm", "mktemp", "chmod", "cp", "shasum", "sha256sum"} {
					if util == "sha256sum" && platform == "darwin" {
						if _, err := exec.LookPath("shasum"); err == nil {
							continue
						}
					}
					if target, err := exec.LookPath(util); err == nil {
						if err = os.Symlink(target, filepath.Join(dir, util)); err != nil {
							t.Fatal(err)
						}
					}
				}
				write := func(name, text string) {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0700); err != nil {
						t.Fatal(err)
					}
				}
				write("uname", "#!/bin/sh\ncase $1 in -m) echo \"$CPU\";; -s) echo \"$OS\";; esac\n")
				tool := downloader
				if tool == "busybox" {
					tool = "wget"
				}
				write(tool, `#!/bin/sh
if [ "$1" = "--help" ]; then
  if [ "$TOOL" = busybox ]; then echo BusyBox; fi
  exit 0
fi
case "$TOOL:$1" in
  busybox:-Y|wget:--no-proxy|curl:-q) ;;
  *) exit 9 ;;
esac
while [ "$1" != "-o" ] && [ "$1" != "-O" ]; do shift; done
printf '%s' "$3" >url
cp package "$2"
exit "$STATUS"
`)
				app := `#!/bin/sh
printf '%s\n' "$RAYTONE_SETUP_SCRIPT" "$@" >ran
exit 37
`
				hashes := map[string]string{}
				for _, arch := range []string{"amd64", "arm64"} {
					hash := sha256.Sum256([]byte(app + arch))
					hashes[arch] = hex.EncodeToString(hash[:])
				}
				script := shellWrapper(platform, hashes["amd64"], hashes["arm64"])
				wantNotContains(t, "script", script, "node", "bun", "base64")
				write("installer (1).sh", script)
				arch := "amd64"
				if cpu == "arm64" || cpu == "aarch64" {
					arch = "arm64"
				}
				for _, mode := range []string{"wrong-os", "corrupt", "interrupted", "success"} {
					payload, code, system := app+arch, "0", map[string]string{"darwin": "Darwin", "linux": "Linux"}[platform]
					switch mode {
					case "wrong-os":
						system = "Other"
					case "corrupt":
						payload += "x"
					case "interrupted":
						code = "5"
					}
					write("package", payload)
					cmd := exec.Command("/bin/sh", "installer (1).sh", "--restore", "backup 'dir")
					cmd.Dir = dir
					cmd.Env = []string{"PATH=" + dir, "TMPDIR=" + dir, "OS=" + system, "CPU=" + cpu, "STATUS=" + code, "TOOL=" + downloader}
					output, err := cmd.CombinedOutput()
					if err == nil {
						t.Fatal("lost child status")
					}
					ran, readErr := os.ReadFile(filepath.Join(dir, "ran"))
					if cpu != "i686" && mode == "success" {
						url, _ := os.ReadFile(filepath.Join(dir, "url"))
						if cmd.ProcessState.ExitCode() != 37 || string(ran) != "installer (1).sh\n--restore\nbackup 'dir\n" || string(url) != lanURL+"setup-"+platform+"-"+arch {
							t.Fatalf("shell mismatch %s/%s %s %s %q %s", platform, cpu, downloader, output, ran, url)
						}
					} else if !os.IsNotExist(readErr) {
						t.Fatal("unverified package ran", platform, cpu, mode)
					}
					if leftovers, _ := filepath.Glob(filepath.Join(dir, "raytone-setup.*")); len(leftovers) > 0 {
						t.Fatal("temporary file leaked")
					}
				}
			}
		}
	}
}

func newSetupService(t *testing.T) *service {
	t.Helper()
	b, err := openService(filepath.Join(t.TempDir(), "edge.db"))
	if err != nil {
		t.Fatal(err)
	}
	b.wirelessOK, b.gatewayOK = true, true
	b.synced = map[string]bool{"private-account": true}
	b.providerEnabled = map[string]bool{"p": true}
	b.Owners = []owner{{KeyID: "internal-key", Secret: "private-key", policy: policy{ID: "private-account", Name: "laptop", WiFi: true, Limit: defaultDailyTokens, Models: []string{"p/a", "p/b"}}}}
	return b
}

func validSetupStation() agentapi.Station {
	st := agentapi.Station{Binding: agentapi.Binding{Account: "private-account", Device: "device-1", CredentialVersion: "internal-key"}, Active: true, Enabled: true, Models: map[string]bool{"p/a": true, "p/b": true}}
	st.Identity.Session = "session-1"
	return st
}

func TestSetupAuthorizationMatchesOverviewInvariant(t *testing.T) {
	mutations := map[string]func(*service, *agentapi.Station){
		"inactive":         func(_ *service, st *agentapi.Station) { st.Active = false },
		"disabled":         func(_ *service, st *agentapi.Station) { st.Enabled = false },
		"missing-device":   func(_ *service, st *agentapi.Station) { st.Device = "" },
		"missing-session":  func(_ *service, st *agentapi.Station) { st.Identity.Session = "" },
		"unknown-account":  func(_ *service, st *agentapi.Station) { st.Account = "someone-else" },
		"stale-credential": func(_ *service, st *agentapi.Station) { st.CredentialVersion = "old-key" },
		"wifi-disabled":    func(b *service, _ *agentapi.Station) { b.Owners[0].WiFi = false },
		"no-models":        func(b *service, _ *agentapi.Station) { b.Owners[0].Models = nil },
		"unsynced":         func(b *service, _ *agentapi.Station) { b.synced["private-account"] = false },
		"gateway-down":     func(b *service, _ *agentapi.Station) { b.gatewayOK = false },
		"wireless-down":    func(b *service, _ *agentapi.Station) { b.wirelessOK = false },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			b := newSetupService(t)
			defer b.db.Close()
			st := validSetupStation()
			mutate(b, &st)
			if b.setupAllowed(st) {
				t.Fatal("unauthorized setup download allowed")
			}
			if name == "missing-device" || name == "missing-session" {
				return
			}
			page, err := b.overview(context.Background(), st, false)
			if err != nil || len(page.Models) != 0 {
				t.Fatal("setup and overview authorization diverged")
			}
		})
	}
	b := newSetupService(t)
	defer b.db.Close()
	st := validSetupStation()
	if !b.setupAllowed(st) {
		t.Fatal("valid setup download denied")
	}
	b.providerEnabled["p"], b.providerEnabled["q"], b.Owners[0].Models = false, true, []string{"p/a", "q/b"}
	page, err := b.overview(context.Background(), st, false)
	if err != nil || !b.setupAllowed(st) || len(page.Models) != 1 || page.Models[0].ID != "b" {
		t.Fatal("one enabled model must allow setup and match overview")
	}
}

func setupTestRequest(method, target string) *http.Request {
	r := httptest.NewRequest(method, target, nil)
	r.Host = lanAddress
	r.RemoteAddr = "192.168.8.33:40200"
	return r
}

func serveSetup(resolve setupResolve, allowed func(agentapi.Station) bool, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	setupHandler(resolve, allowed).ServeHTTP(w, r)
	return w
}

func TestSetupHandlerDownloadsStaticScriptsWithSecurityHeaders(t *testing.T) {
	valid := validSetupStation()
	allowed := func(st agentapi.Station) bool {
		return st.Active && st.Enabled && st.Account == valid.Account && st.CredentialVersion == valid.CredentialVersion
	}
	resolve := func(_ context.Context, ip netip.Addr) (agentapi.Station, error) {
		if ip != netip.MustParseAddr("192.168.8.33") {
			t.Fatal("wrong peer resolved", ip)
		}
		return valid, nil
	}
	for _, script := range setupFixtures(t) {
		req := setupTestRequest(http.MethodGet, script.Path)
		req.Header.Set("Origin", "http://"+lanAddress)
		req.Header.Set("Referer", lanURL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Sec-Fetch-User", "?1")
		req.Header.Set("X-Test-Private", "request-secret-value")
		w := serveSetup(resolve, allowed, req)
		body, contentType := script.Content, "text/plain"
		if script.File != nil {
			body, contentType = script.OS, "application/octet-stream"
		}
		if w.Code != http.StatusOK || w.Body.String() != body {
			t.Fatal("authorized download failed", script.OS, w.Code)
		}
		wantContains(t, "headers", w.Header().Get("Content-Disposition"), `attachment; filename="`+script.Filename+`"`)
		wantContains(t, "headers", w.Header().Get("Content-Type"), contentType)
		if w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
			t.Fatal("missing download security headers", script.OS)
		}
		wantNotContains(t, "script body", w.Body.String(), "request-secret-value", "private-key")
	}
	other := valid
	other.Device, other.Identity.Session = "device-2", "another-session"
	first := serveSetup(func(context.Context, netip.Addr) (agentapi.Station, error) { return valid, nil }, allowed, setupTestRequest(http.MethodGet, "/setup-macos.sh"))
	second := serveSetup(func(context.Context, netip.Addr) (agentapi.Station, error) { return other, nil }, allowed, setupTestRequest(http.MethodGet, "/setup-macos.sh"))
	denied := serveSetup(func(context.Context, netip.Addr) (agentapi.Station, error) { return valid, nil }, func(agentapi.Station) bool { return false }, setupTestRequest(http.MethodGet, "/setup-linux.sh"))
	failed := serveSetup(func(context.Context, netip.Addr) (agentapi.Station, error) {
		return agentapi.Station{}, errors.New("unavailable")
	}, allowed, setupTestRequest(http.MethodGet, "/setup-windows.exe"))
	unavailable := serveSetup(nil, nil, setupTestRequest(http.MethodGet, "/setup-windows.exe"))
	if first.Code != http.StatusOK || second.Code != http.StatusOK || first.Body.String() != second.Body.String() || denied.Code != http.StatusForbidden || denied.Header().Get("Content-Disposition") != "" || failed.Code != http.StatusServiceUnavailable || unavailable.Code != http.StatusServiceUnavailable {
		t.Fatal("download auth/failure status wrong")
	}
	wantNotContains(t, "denied body", denied.Body.String(), "runSetup", "payload")
	wantNotContains(t, "failed body", failed.Body.String(), "runSetup", "payload")
	notCalled := false
	rejectResolve := func(context.Context, netip.Addr) (agentapi.Station, error) {
		notCalled = true
		return valid, nil
	}
	for _, mutate := range []func(*http.Request){
		func(r *http.Request) { r.URL.RawQuery = "download=1" },
		func(r *http.Request) { r.Method = http.MethodPost },
		func(r *http.Request) { r.RemoteAddr = "8.8.8.8:1234" },
		func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") },
	} {
		r := setupTestRequest(http.MethodGet, "/setup-windows.exe")
		mutate(r)
		out := serveSetup(rejectResolve, allowed, r)
		if out.Code != http.StatusNotFound {
			t.Fatal("invalid download request not denied", out.Code)
		}
		wantNotContains(t, "rejected body", out.Body.String(), "runSetup")
	}
	if notCalled {
		t.Fatal("resolver invoked for rejected request")
	}
}

func TestSetupRequestGuardsAndDownloadClickCompatibility(t *testing.T) {
	setupFixtures(t)
	for _, path := range []string{"/setup-windows.exe", "/setup-macos.sh", "/setup-linux.sh"} {
		for _, headers := range []map[string]string{
			{},
			{"Origin": "http://" + lanAddress, "Referer": lanURL, "Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-User": "?1"},
			{"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "empty", "Referer": lanURL},
			{"Origin": "http://" + lanAddress, "Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "no-cors"},
			{"Sec-Fetch-Site": "none"},
		} {
			r := setupTestRequest(http.MethodGet, path)
			for key, value := range headers {
				r.Header.Set(key, value)
			}
			if _, ok := setupDownloadRequest(r); !ok {
				t.Fatal("valid download request rejected", path)
			}
		}
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodHead, http.MethodOptions} {
		if _, ok := setupDownloadRequest(setupTestRequest(method, "/setup-windows.exe")); ok {
			t.Fatal("method allowed", method)
		}
	}
	for _, target := range []string{"/setup-windows.exe?x=1", "/setup-windows.exe?", "/setup-windows.exe/", "/setup-windows.exe/extra", "/setup-windows.ex%65", "/setup%2Dwindows.exe", "/setup-windows.EXE", "/setup-unknown.exe", "/setup-windows.cjs", "/setup-windows.ps1", "/setup/", "/setup-windows.exe#x"} {
		if _, ok := setupDownloadRequest(setupTestRequest(http.MethodGet, target)); ok {
			t.Fatal("illegal target allowed", target)
		}
	}
	abs := setupTestRequest(http.MethodGet, "/setup-windows.exe")
	abs.URL = &url.URL{Scheme: "http", Host: "example.org", Path: "/setup-windows.exe"}
	if _, ok := setupDownloadRequest(abs); ok {
		t.Fatal("absolute url allowed")
	}
	rejected := []struct{ name, key, value string }{
		{"cross-origin", "Origin", "http://evil.example"},
		{"same-site-origin", "Origin", "http://192.168.8.1:18882"},
		{"cross-site", "Sec-Fetch-Site", "cross-site"},
		{"same-site", "Sec-Fetch-Site", "same-site"},
		{"cors-mode", "Sec-Fetch-Mode", "cors"},
		{"no-cors-without-site", "Sec-Fetch-Mode", "no-cors"},
		{"no-cors-wrong-dest", "Sec-Fetch-Dest", "document"},
		{"not-user", "Sec-Fetch-User", "?0"},
		{"purpose", "Purpose", "prefetch"},
		{"sec-purpose", "Sec-Purpose", "prefetch"},
		{"evil-referer", "Referer", "http://evil.example/"},
		{"evil-referer-port", "Referer", "http://192.168.8.1:18885.evil/"},
		{"https-referer", "Referer", "https://" + lanAddress + "/"},
		{"userinfo-referer", "Referer", "http://user@192.168.8.1:18885/"},
	}
	for _, tc := range rejected {
		r := setupTestRequest(http.MethodGet, "/setup-windows.exe")
		r.Header.Set(tc.key, tc.value)
		if tc.name == "no-cors-wrong-dest" {
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("Sec-Fetch-Mode", "no-cors")
		}
		if _, ok := setupDownloadRequest(r); ok {
			t.Fatal("header allowed", tc.name)
		}
	}
	peerCases := map[string]func(*http.Request){
		"public-ip":         func(r *http.Request) { r.RemoteAddr = "8.8.8.8:1234" },
		"other-subnet":      func(r *http.Request) { r.RemoteAddr = "192.168.9.10:1234" },
		"ipv6":              func(r *http.Request) { r.RemoteAddr = "[::1]:1234" },
		"bad-remote":        func(r *http.Request) { r.RemoteAddr = "bad" },
		"tls":               func(r *http.Request) { r.TLS = &tls.ConnectionState{} },
		"wrong-host":        func(r *http.Request) { r.Host = "evil.example" },
		"host-with-port":    func(r *http.Request) { r.Host = "192.168.8.1:18885.evil" },
		"absolute-url":      func(r *http.Request) { r.URL = &url.URL{Scheme: "http", Host: lanAddress, Path: "/"} },
		"cross-origin":      func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") },
		"cross-port-origin": func(r *http.Request) { r.Header.Set("Origin", "http://192.168.8.1:18882") },
	}
	for name, mutate := range peerCases {
		r := setupTestRequest(http.MethodGet, "/")
		mutate(r)
		if _, ok := lanPeer(r); ok {
			t.Fatal("unsafe lan request allowed", name)
		}
	}
	if _, ok := lanPeer(setupTestRequest(http.MethodGet, "http://evil.example/")); ok {
		t.Fatal("absolute request target allowed")
	}
}

func TestSetupPlatformDetectionProperties(t *testing.T) {
	cases := []struct{ ua, want string }{
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120.0 Safari/537.36", "windows"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Version/17.0 Safari/605.1.15", "macos"},
		{"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/120.0 Safari/537.36", "linux"},
		{"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 Chrome/120.0 Mobile Safari/537.36", "mobile"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Version/17.0 Mobile/15E148 Safari/604.1", "mobile"},
		{"Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Version/17.0 Mobile/15E148 Safari/604.1", "mobile"},
		{"Mozilla/5.0 (Windows Phone 10.0; Android 6.0; Microsoft Lumia 950) AppleWebKit/537.36 Mobile Safari/537.36", "mobile"},
		{"Mozilla/5.0 (X11; CrOS x86_64 14541.0.0) AppleWebKit/537.36 Chrome/120.0 Safari/537.36", ""},
		{"", ""},
		{"curl/8.4.0", ""},
	}
	for _, tc := range cases {
		if got := requestPlatform(tc.ua); got != tc.want {
			t.Fatalf("platform for %q = %q, want %q", tc.ua, got, tc.want)
		}
	}
	allowed := map[string]bool{"": true, "windows": true, "macos": true, "linux": true, "mobile": true}
	rng := rand.New(rand.NewSource(11))
	for i := 0; i < 200; i++ {
		var b strings.Builder
		for j := 0; j < rng.Intn(32); j++ {
			b.WriteByte(byte(32 + rng.Intn(95)))
		}
		ua := b.String()
		got := requestPlatform(ua)
		lower := strings.ToLower(ua)
		if !allowed[got] || ((strings.Contains(lower, "android") || strings.Contains(lower, "iphone") || strings.Contains(lower, "mobile")) && got != "mobile") {
			t.Fatal("platform invariant broken", ua, got)
		}
	}
}

func renderLanding(t *testing.T, page userPage) string {
	t.Helper()
	if page.Nonce == "" {
		page.Nonce = "test-nonce"
	}
	if page.URL == "" {
		page.URL = lanURL + "v1"
	}
	if page.Name == "" {
		page.Name = "测试账号"
	}
	if page.Limit == 0 {
		page.Limit, page.Left = 100, 100
	}
	var buf bytes.Buffer
	if err := landing.Execute(&buf, page); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

var dialogRe = regexp.MustCompile(`(?s)<dialog\b[^>]*id="setup-dialog".*?</dialog>`)

func renderDialog(t *testing.T, html string) (string, string) {
	t.Helper()
	match := dialogRe.FindString(html)
	if match == "" {
		t.Fatal("setup dialog missing")
	}
	return match, strings.Replace(html, match, "", 1)
}

func hiddenStates(dialog, pattern string) map[string]bool {
	states := map[string]bool{}
	for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(dialog, -1) {
		states[m[1]] = strings.Contains(m[0], " hidden")
	}
	return states
}

func allHidden(states map[string]bool, n int) bool {
	if len(states) != n {
		return false
	}
	for _, hidden := range states {
		if !hidden {
			return false
		}
	}
	return true
}

func TestLandingCompactEntryAndSingleDialogInvariants(t *testing.T) {
	model := []modelRow{{ID: "org/model"}}
	const (
		downloadPattern = `<a[^>]*data-setup-download="([^"]+)"[^>]*>`
		commandPattern  = `<div[^>]*data-setup-command="([^"]+)"[^>]*>`
	)
	for _, tc := range []struct{ platform, href, command string }{
		{"windows", "/setup-windows.exe", "下载后双击运行"},
		{"macos", "/setup-macos.sh", "sh ./raytone-setup-macos.sh"},
		{"linux", "/setup-linux.sh", "sh ./raytone-setup-linux.sh"},
	} {
		html := renderLanding(t, userPage{Welcome: true, Platform: tc.platform, Models: model})
		if strings.Count(html, "<dialog") != 1 || strings.Count(html, `id="setup-dialog"`) != 1 || strings.Count(html, `data-setup-entry`) != 1 {
			t.Fatal("expected one compact entry and one dialog", tc.platform)
		}
		dialog, outside := renderDialog(t, html)
		wantContains(t, "compact entry", outside, `data-setup-entry`, `data-setup-open`, `http://192.168.8.1:18885/`)
		visibleOutside := regexp.MustCompile(`(?s)<script\b[^>]*>.*?</script>`).ReplaceAllString(regexp.MustCompile(`(?s)<style\b[^>]*>.*?</style>`).ReplaceAllString(outside, ""), "")
		wantNotContains(t, "outside dialog", visibleOutside, "Node.js 18+", "下载目录", "可信 Wi-Fi", "确认一次", "Claude Code", "node.exe", "sh ./")
		wantContains(t, "dialog", dialog, "可信 Wi-Fi", "Wi-Fi 密码", "确认一次", "本机配置", "Claude Code", "Codex", "OpenCode", "OpenClaw", "/v1/models", tc.href, tc.command, "稍后配置")
		if size := len([]rune(strings.TrimSpace(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(dialog, "")))); size > 480 {
			t.Fatal("dialog text not compact", tc.platform, size)
		}
		downloads, commands := hiddenStates(dialog, downloadPattern), hiddenStates(dialog, commandPattern)
		if len(downloads) != 3 || len(commands) != 2 || downloads["windows"] != (tc.platform != "windows") || downloads["macos"] != (tc.platform != "macos") || downloads["linux"] != (tc.platform != "linux") || commands["macos"] != (tc.platform != "macos") || commands["linux"] != (tc.platform != "linux") {
			t.Fatal("download/command visibility wrong", tc.platform)
		}
		tag := regexp.MustCompile(`<a[^>]*data-setup-download="` + tc.platform + `"[^>]*>`).FindString(dialog)
		wantContains(t, "primary download", tag, `href="`+tc.href+`"`, `download="raytone-setup-`)
		wantContains(t, "dialog wiring", dialog, `class="os-option matched" data-setup-os="`+tc.platform+`"`, `data-auto-open="true"`)
		if tc.platform != "windows" {
			wantContains(t, "copy", dialog, "下载目录", `id="setup-cmd-`+tc.platform+`"`, `data-copy="setup-cmd-`+tc.platform+`"`)
		}
		if strings.Count(dialog, `aria-current="true"`) != 1 {
			t.Fatal("expected single matched system", tc.platform)
		}
	}
	for _, platform := range []string{"", "mobile", "unknown-platform"} {
		html := renderLanding(t, userPage{Welcome: true, Platform: platform, Models: model})
		dialog, _ := renderDialog(t, html)
		wantNotContains(t, "unknown/mobile selection", dialog, `class="os-option matched"`, `aria-current="true"`)
		if !allHidden(hiddenStates(dialog, downloadPattern), 3) || !allHidden(hiddenStates(dialog, commandPattern), 2) {
			t.Fatal("unknown/mobile platform exposed download or command", platform)
		}
		wantContains(t, "choose prompt", dialog, `data-setup-choose>请选择电脑系统</span>`)
		if platform == "mobile" {
			wantContains(t, "mobile hint", dialog, `data-auto-open="false"`, "检测到移动端")
			wantContains(t, "mobile script", html, `os==='mobile'`)
		} else {
			wantContains(t, "unknown hint", dialog, "未能识别当前系统")
		}
	}
	daily := renderLanding(t, userPage{Welcome: false, Platform: "macos", Models: model})
	wantContains(t, "daily page", daily, `data-auto-open="false"`, `class="os-option matched" data-setup-os="macos"`)
	html := renderLanding(t, userPage{Welcome: true, Platform: "windows", Models: model})
	wantContains(t, "page", html, `<noscript><p class="note setup-url">直接下载：`, `href="/setup-macos.sh"`, `<input type="search"`, `function filter()`, `setInterval(update,15000)`, `fetch('/',{cache:'no-store'`, `window.addEventListener('pageshow'`, `document.addEventListener('visibilitychange',update)`, `fetch('/welcome/seen'`, `keepalive:true`, `style nonce="test-nonce"`, `script nonce="test-nonce"`)
	wantNotContains(t, "unsafe markup", html, `.click()`, `location.href=`, `<!--`, `href="http://`, `href="https://`, `href="//`, `<form`, "up/")
	for _, id := range []string{`id="setup-dialog"`, `id="setup-dialog-title"`, `id="endpoint"`, `id="setup-cmd-macos"`, `id="setup-cmd-linux"`} {
		if strings.Count(html, id) != 1 {
			t.Fatal("duplicate or missing id", id)
		}
	}
	none := renderLanding(t, userPage{Welcome: true, Platform: "windows"})
	wantNotContains(t, "no models", none, `href="/setup-`, `<dialog`, `data-setup-entry`, `data-auto-open=`)
	wantContains(t, "no models", none, `当前连接没有可用模型`)
	escaped := renderLanding(t, userPage{Name: `<script>alert(1)</script>`, Models: []modelRow{{ID: `<img src=x>`}}})
	wantNotContains(t, "escaping", escaped, `<script>alert(1)</script>`, `<img src=x>`)
	wantContains(t, "escaping", escaped, `&lt;script&gt;alert(1)&lt;/script&gt;`)
}

func TestLandingScriptSyntax(t *testing.T) {
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	html := renderLanding(t, userPage{Welcome: true, Platform: "windows", Models: []modelRow{{ID: "org/model"}}})
	m := regexp.MustCompile(`(?s)<script nonce="test-nonce">(.*?)</script>`).FindStringSubmatch(html)
	if len(m) != 2 {
		t.Fatal("inline script missing")
	}
	path := filepath.Join(t.TempDir(), "landing.js")
	if err := os.WriteFile(path, []byte(m[1]), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(nodePath, "--check", path).CombinedOutput(); err != nil {
		t.Fatalf("javascript syntax error: %v %s", err, out)
	}
}

func TestSetupEntryProperties(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	for _, welcome := range []bool{false, true} {
		html := renderLanding(t, userPage{Welcome: welcome, Platform: "windows", Models: []modelRow{{ID: "demo"}}})
		js := regexp.MustCompile(`(?s)<script nonce="test-nonce">(.*?)</script>`).FindStringSubmatch(html)[1]
		run := exec.Command(node, "-e", `
const vm=require('node:vm');
const assert=require('node:assert/strict');
const js=require('node:fs').readFileSync(0,'utf8');
const welcome=process.argv[1]==='true';
for (const hash of ['', '#setup', '#other']) for(const mobile of [true,false]) for(const allowed of [true,false]){
 let opens=0;
 const listeners={};
 const dialog={open:false,dataset:{autoOpen:String(welcome),platform:'windows'},showModal(){opens++;this.open=true}};
 const main={addEventListener(){},querySelectorAll(){return []},querySelector(){return null}};
 const ctx={
  document:{querySelector:()=>main,getElementById:id=>id==='setup-dialog'&&allowed?dialog:null,addEventListener(){},visibilityState:'hidden'},
  window:{addEventListener(name,fn){listeners[name]=fn}},
  location:{hash,protocol:'http:'},
  navigator:{userAgent:mobile?'Android Mobile':'Windows NT 10.0'},
  requestAnimationFrame:fn=>fn(),setInterval(){}
 };
 vm.runInNewContext(js,ctx);
 assert.equal(opens,Number(allowed&&!mobile&&(welcome||hash==='#setup')),JSON.stringify({hash,welcome,allowed,mobile}));
 if (!mobile&&allowed){
  ctx.location.hash='#setup';
  listeners.hashchange();
  listeners.hashchange();
  assert.equal(opens,1);
 }
}
`, strconv.FormatBool(welcome))
		run.Stdin = strings.NewReader(js)
		if out, err := run.CombinedOutput(); err != nil {
			t.Fatalf("initial and direct entry: %v %s", err, out)
		}
	}
}

func TestWindowsSetupPackageInvariants(t *testing.T) {
	dir := t.TempDir()
	for _, bad := range []string{"", "../", strings.Repeat("a", 63), strings.Repeat("x", 64)} {
		if verifiedSetup(dir, "windows-amd64", bad) != nil {
			t.Fatal("invalid digest allowed")
		}
	}
	rng := rand.New(rand.NewSource(673))
	for i := 0; i < 12; i++ {
		data := make([]byte, 1024+rng.Intn(50000))
		rng.Read(data)
		sum := sha256.Sum256(data)
		digest := hex.EncodeToString(sum[:])
		path := filepath.Join(dir, "setup-"+digest+".bin")
		if verifiedSetup(dir, "windows-amd64", digest) != nil {
			t.Fatal("accepted missing app")
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if verifiedSetup(dir, "windows-amd64", digest) != nil {
			t.Fatal("accepted writable app")
		}
		if err := os.Chmod(path, 0444); err != nil {
			t.Fatal(err)
		}
		app := verifiedSetup(dir, "windows-amd64", digest)
		if app == nil || app.Size != int64(len(data)) {
			t.Fatal("valid package rejected")
		}
		if err := os.Rename(path, path+".original"); err != nil {
			t.Fatal(err)
		}
		altered := bytes.Clone(data)
		altered[rng.Intn(len(data))] ^= 1
		if err := os.WriteFile(path, altered, 0444); err != nil {
			t.Fatal(err)
		}
		if verifiedSetup(dir, "windows-amd64", digest) != nil {
			t.Fatal("accepted modified app")
		}
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			defer app.File.Close()
			prev := setupDownloads
			defer func() { setupDownloads = prev }()
			setupDownloads = func() []setupDownload { return []setupDownload{*app} }
			resolve := func(context.Context, netip.Addr) (agentapi.Station, error) { return validSetupStation(), nil }
			for _, authorized := range []bool{false, true} {
				for _, site := range []string{"same-origin", "cross-site"} {
					for _, part := range []bool{false, true} {
						r := setupTestRequest("GET", "/setup-windows.exe")
						r.Header.Set("Sec-Fetch-Site", site)
						if part {
							r.Header.Set("Range", "bytes=8-27")
						}
						res := serveSetup(resolve, func(agentapi.Station) bool { return authorized }, r)
						if site != "same-origin" || !authorized {
							want := 403
							if site != "same-origin" {
								want = 404
							}
							if res.Code != want || res.Header().Get("Content-Disposition") != "" || bytes.Contains(res.Body.Bytes(), data[8:28]) {
								t.Fatal("unauthorized package bytes")
							}
							continue
						}
						code, body := 200, data
						if part {
							code, body = 206, data[8:28]
						}
						if res.Code != code || !bytes.Equal(body, res.Body.Bytes()) || res.Header().Get("Content-Type") != "application/octet-stream" || res.Header().Get("Content-Disposition") != "attachment; filename=\"raytone-setup-windows.exe\"" || res.Header().Get("Cache-Control") != "private, no-store" {
							t.Fatal("wrong package response", res.Code)
						}
					}
				}
			}
		})
	}
}

func TestSetupAvailabilityMatchesEveryEntry(t *testing.T) {
	for _, welcome := range []bool{true, false} {
		for _, platform := range []string{"windows", "macos", "linux", "mobile", ""} {
			page := userPage{Platform: platform, Welcome: welcome, Models: []modelRow{{ID: "demo"}}}
			html := renderLanding(t, page)
			for _, filename := range []string{"windows.exe", "macos.sh", "linux.sh"} {
				if strings.Count(html, `href="/setup-`+filename+`"`) != 3 {
					t.Fatal("download mismatch", platform, filename)
				}
			}
			wantNotContains(t, "runtime dependency", html, ".ps1", ".cjs", "node.exe", "Node.js", "PowerShell", "Bun")
			page.SetupUnavailable = true
			wantNotContains(t, "missing files", renderLanding(t, page), `href="/setup-`, `<dialog`, `data-setup-entry`)
		}
	}
}
