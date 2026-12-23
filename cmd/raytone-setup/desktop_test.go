package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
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

func TestPartialWriteCountsOnlyCommittedFiles(t *testing.T) {
	for failed := range 3 {
		s := fixtureSystem(t, "linux")
		b := batch{root: filepath.Join(s.root, "backups")}
		p := plan{name: "Client"}
		for _, id := range []string{"key", "opencode", "codex"} {
			p.edits = append(p.edits, edit{path: s.targets[id][0], data: []byte("new"), mode: 0600})
		}
		path := p.edits[failed].path
		putFile(t, path, "later")
		out, n, err := executePlans(&b, []plan{p})
		items := outcomeClients(out)
		if err == nil || n != failed || len(b.index.Entries) != n || len(items) != 1 || items[0].Status != "失败" || len(items[0].Paths) != n || !strings.Contains(items[0].EnglishReason, path) || readFile(t, path) != "later" {
			t.Fatal(items, n, err)
		}
		for i, file := range items[0].Paths {
			if file != p.edits[i].path || readFile(t, file) != "new" {
				t.Fatal(file)
			}
		}
		if n > 0 {
			if restored, err := restore(b.root, b.dir, s.allowed()); err != nil || restored != n {
				t.Fatal(restored, err)
			}
		}
	}
}
func TestDesktopReceiptsPreservePreviewItems(t *testing.T) {
	for _, changed := range []bool{false, true} {
		d := testDesktop(t, "linux")
		path := d.system.targets["key"][0]
		plans := []plan{{name: "Codex", edits: []edit{{path: path, data: []byte("fixture"), mode: 0600}}}, {name: "Cursor", hint: "步骤", englishHint: "Steps"}, {name: "OpenCode", err: issue("冲突", "Conflict")}}
		v := d.preview(pendingChange{plans: plans})
		if changed {
			putFile(t, path, "modified")
		}
		r, err := d.handle(desktopRequest{Action: "apply", Ticket: v.Ticket})
		if (err != nil) != changed || len(r.Results) != len(plans) || v.Count != 1 {
			t.Fatal(r, err)
		}
		for i, item := range r.Results {
			if item.Name != v.Clients[i].Name || item.EnglishHint != v.Clients[i].EnglishHint || i > 0 && item.Status != v.Clients[i].Status {
				t.Fatal("lost preview item", item)
			}
		}
		if changed {
			if r.Count != 0 || r.Results[0].Status != "失败" || !strings.Contains(r.Results[0].EnglishReason, path) || readFile(t, path) != "modified" {
				t.Fatal(r)
			}
		} else if r.Count != v.Count || r.Results[0].Status != "已写入" || r.Backup == "" || readFile(t, path) != "fixture" {
			t.Fatal(r)
		}
	}
}

func TestRestoreReceiptsRespectPreviewScope(t *testing.T) {
	for _, action := range []string{"absent", "reappeared", "modified", "removed"} {
		d := testDesktop(t, "linux")
		run := func(q desktopRequest) desktopView {
			v, err := d.handle(q)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		v := run(desktopRequest{Action: "preview", Password: demoPassword})
		written := run(desktopRequest{Action: "apply", Ticket: v.Ticket})
		key := d.system.targets["key"][0]
		if action != "removed" {
			if err := os.Remove(key); err != nil {
				t.Fatal(err)
			}
		}
		preview := run(desktopRequest{Action: "restore", Backup: filepath.Base(written.Backup)})
		if len(preview.Clients) != written.Count || preview.Count != written.Count-1 && action != "removed" {
			t.Fatal(preview)
		}
		if action == "reappeared" {
			putFile(t, key, demoPassword)
		}
		if action == "modified" {
			putFile(t, d.system.targets["opencode"][0], "changed")
		}
		r, err := d.handle(desktopRequest{Action: "apply", Ticket: preview.Ticket})
		blocked := action == "modified" || action == "reappeared"
		if (err != nil) != blocked || len(r.Results) != len(preview.Clients) || blocked && r.Count != 0 || !blocked && r.Count != preview.Count {
			t.Fatal(r, err)
		}
		failed := 0
		for i, item := range r.Results {
			if item.Hint != preview.Clients[i].Hint {
				t.Fatal(item)
			}
			if blocked {
				if item.Status == "失败" {
					failed++
				} else if item.Status != "已跳过" && item.Status != "无需修改" {
					t.Fatal(item)
				}
				if item.Reason == "" || item.EnglishReason == "" {
					t.Fatal(item)
				}
			} else if item.Status != map[string]string{"恢复原文件": "已还原", "移除新增文件": "已移除", "无需修改": "无需修改"}[preview.Clients[i].Status] {
				t.Fatal(item)
			}
		}
		if blocked && failed != 1 || exists(key) != (action == "reappeared") {
			t.Fatal(r)
		}
	}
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
