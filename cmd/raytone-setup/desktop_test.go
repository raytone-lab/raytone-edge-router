package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

const demoPassword = "only-in-tests-8p3!"

func testDesktop(t *testing.T, platform string) *desktopSession {
	t.Helper()
	t.Setenv("PATH", "")
	s := fixtureSystem(t, platform)
	putFile(t, s.targets["opencode"][0], `{"theme":"keep"}`)
	putFile(t, s.targets["codexBase"][0], "model = \"original-model\"\n")
	putFile(t, filepath.Join(s.codex, "models_cache.json"), `{"models":[{"slug":"original-model","visibility":"list"}]}`)
	return &desktopSession{system: s, secret: desktopToken(), address: "127.0.0.1:28005", done: make(chan struct{}), fetch: func(_ *system, key string) ([]string, error) {
		if key != demoPassword {
			return nil, errors.New("unauthorized")
		}
		return []string{"glm-local", "qwen-test"}, nil
	}}
}

func TestDesktopConsentIsBoundToTheLastUnchangedPreview(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		for _, action := range []string{"cancel", "wrong-ticket", "rejected-password", "replaced", "edited", "apply", "codex", "restore-edited"} {
			t.Run(platform+"/"+action, func(t *testing.T) {
				d := testDesktop(t, platform)
				path := d.system.targets["opencode"][0]
				original := readFile(t, path)
				run := func(q desktopRequest) desktopView {
					t.Helper()
					v, err := d.handle(q)
					if err != nil {
						t.Fatal(err)
					}
					data, err := json.Marshal(v)
					if err != nil || strings.Contains(string(data), demoPassword) {
						t.Fatal("credential in output")
					}
					return v
				}
				preview := desktopRequest{Action: "preview", Password: demoPassword}
				v := run(preview)
				if !v.Codex || v.Ticket == "" || v.Count == 0 || exists(d.system.root) || readFile(t, path) != original {
					t.Fatal("preview must be read-only")
				}
				apply := desktopRequest{Action: "apply", Ticket: v.Ticket}
				switch action {
				case "cancel":
					run(desktopRequest{Action: "reset"})
				case "wrong-ticket":
					apply.Ticket = desktopToken()
				case "rejected-password":
					if _, err := d.handle(desktopRequest{Action: "preview", Password: "invalid"}); err == nil {
						t.Fatal("bad password")
					}
				case "replaced":
					run(preview)
				case "edited":
					original = `{"later":true}`
					putFile(t, path, original)
				default:
					if action == "codex" {
						v = run(desktopRequest{Action: "codex", Ticket: v.Ticket, Model: "qwen-test"})
						if _, err := d.handle(apply); err == nil {
							t.Fatal("previous consent reused")
						}
						apply.Ticket = v.Ticket
					}
					result := run(apply)
					if result.Count != v.Count || result.Backup == "" || !strings.Contains(readFile(t, path), demoPassword) {
						t.Fatal("applied changes diverge from preview")
					}
					base := readFile(t, d.system.targets["codexBase"][0])
					if strings.Contains(base, wifiProvider) != (action == "codex") {
						t.Fatal("Codex default changed without explicit selection")
					}
					if _, err := d.handle(apply); err == nil {
						t.Fatal("reused ticket")
					}
					if run(preview).Count != 0 {
						t.Fatal("repeat must not rewrite files")
					}
					backups := run(desktopRequest{Action: "backups"}).Backups
					if len(backups) != 1 || backups[0] != filepath.Base(result.Backup) {
						t.Fatal("incorrect backup list")
					}
					d.fetch = nil
					r := run(desktopRequest{Action: "restore", Backup: backups[0]})
					if r.Count != result.Count || !strings.Contains(readFile(t, path), demoPassword) {
						t.Fatal("restore preview changed files")
					}
					confirm := desktopRequest{Action: "apply", Ticket: r.Ticket}
					if action == "restore-edited" {
						putFile(t, path, "updated")
						if _, err := d.handle(confirm); err == nil || readFile(t, path) != "updated" || !exists(d.system.targets["key"][0]) {
							t.Fatal("changed files must prevent restoration")
						}
						return
					}
					if run(confirm).Count != result.Count || readFile(t, path) != original || exists(d.system.targets["key"][0]) {
						t.Fatal("restore must return the original files")
					}
					return
				}
				if _, err := d.handle(apply); err == nil || exists(d.system.root) || readFile(t, path) != original {
					t.Fatal("unexpected write")
				}
			})
		}
	}
}

func TestDesktopSessionRejectsUntrustedRequestsBeforeActions(t *testing.T) {
	d := testDesktop(t, "linux")
	hits := 0
	d.fetch = func(_ *system, key string) ([]string, error) { hits++; return nil, errors.New("no models") }
	for _, host := range []string{d.address, "localhost:28005", "foreign.example"} {
		for _, origin := range []string{"http://" + d.address, "", "null", "http://127.0.0.1:28006"} {
			for _, session := range []string{d.secret, "", desktopToken()} {
				for _, method := range []string{"POST", "GET", "OPTIONS"} {
					for _, content := range []string{"application/json", "text/plain"} {
						r := httptest.NewRequest(method, "/action", strings.NewReader(`{"Action":"preview","Password":"test"}`))
						r.Host = host
						r.Header.Set("Content-Type", content)
						r.Header.Set("Origin", origin)
						r.Header.Set("X-Raytone-Session", session)
						w := httptest.NewRecorder()
						d.ServeHTTP(w, r)
						valid := host == d.address && origin == "http://"+d.address && session == d.secret && method == "POST" && content == "application/json"
						if (w.Code == 200) != valid || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Access-Control-Allow-Origin") != "" {
							t.Fatal("request guard mismatch")
						}
					}
				}
			}
		}
	}
	if hits != 1 {
		t.Fatal("untrusted request reached the router")
	}
	for _, path := range []string{"/", "/app.js"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", path, nil)
		r.Host = d.address
		d.ServeHTTP(w, r)
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), d.secret) || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Fatal("unsafe page", path)
		}
	}
	for _, bad := range []string{"../other", "/tmp", "20251101T103040Z-0123456789abcdef/../x", ""} {
		if _, err := d.handle(desktopRequest{Action: "restore", Backup: bad}); err == nil {
			t.Fatal("invalid backup accepted")
		}
	}
}
