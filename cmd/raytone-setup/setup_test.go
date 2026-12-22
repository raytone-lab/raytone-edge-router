package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func fixtureSystem(t *testing.T, platform string) system {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "user's 测试 (1)")
	env := map[string]string{"CODEX_HOME": filepath.Join(home, "my codex"), "CLAUDE_CONFIG_DIR": filepath.Join(home, "my claude"), "XDG_CONFIG_HOME": filepath.Join(home, "config")}
	return systemFor(home, platform, func(k string) string { return env[k] })
}
func putFile(t *testing.T, path, content string) {
	t.Helper()
	if err := writeAtomic(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
func TestAllClientsConsentIdempotenceAndExactRestore(t *testing.T) {
	for _, lang := range []language{chinese, english} {
		t.Run(string(lang), func(t *testing.T) {
			checkAllClientPlans(t, lang)
		})
	}
}

func checkAllClientPlans(t *testing.T, lang language) {
	t.Helper()
	for _, platform := range []string{"darwin", "linux", "windows"} {
		t.Run(platform, func(t *testing.T) {
			s := fixtureSystem(t, platform)
			b := batch{root: filepath.Join(s.root, "backups")}
			bin := filepath.Join(s.home, "bin")
			for _, name := range strings.Fields("opencode openclaw pi omp continue crush codex claude aider goose hermes qwen") {
				if platform == "windows" {
					name += ".cmd"
				}
				putFile(t, filepath.Join(bin, name), "")
			}
			for _, id := range []string{"saoudrizwan.claude-dev", "rooveterinaryinc.roo-cline", "kilocode.kilo-code", "github.copilot-chat"} {
				putFile(t, filepath.Join(s.home, ".vscode", "extensions", id+"-4.0", "manifest"), "")
			}
			for _, dir := range []string{".cursor", ".windsurf", ".jan", ".cherrystudio", ".chatbox"} {
				putFile(t, filepath.Join(s.home, dir, "private"), "keep")
			}
			originals := map[string]string{
				filepath.Join(s.codex, "config.toml"):    "model = \"mine\"\n",
				filepath.Join(s.claude, "settings.json"): `{"env":{"ANTHROPIC_API_KEY":"keep"}}`,
				s.targets["opencode"][0]:                 `{"theme":"keep","provider":{"personal":{"limit":922337203685477580795}}}`,
				s.targets["openclaw"][0]:                 `{"agents":{"defaults":{"models":["keep"]}}}`,
				s.targets["omp"][1]:                      `{"providers":{"personal":{"apiKey":"keep"}}}`,
				s.targets["continue"][0]:                 "name: keep\nmodels: []\n",
			}
			for path, value := range originals {
				putFile(t, path, value)
			}
			models := []string{"org/demo", "other-id"}
			key := "local-only!&%$'word"
			s.detect(bin)
			plans := s.plans(models, key)
			if len(plans) != 22 {
				t.Fatalf("expected key + 12 automatic + 9 manual, got %d", len(plans))
			}
			for _, p := range plans {
				if p.err != nil {
					t.Fatal(p.name, p.err)
				}
				if (p.hint == "") != (p.englishHint == "") {
					t.Fatal("incomplete client instructions", p.name)
				}
				if len(p.edits) == 0 && (!strings.Contains(p.hint, "手动配置") || !strings.Contains(p.englishHint, "Manual setup")) {
					t.Fatal(p.name)
				}
			}
			var output bytes.Buffer
			for _, answer := range []string{"", "\n", "N\n", "y", "yes no\n"} {
				if err := lang.configure(&b, plans, bufio.NewReader(strings.NewReader(answer)), &output); err != nil || b.dir != "" || exists(s.root) {
					t.Fatal("changed without consent")
				}
				for p, v := range originals {
					if readFile(t, p) != v {
						t.Fatal("changed before confirmation")
					}
				}
			}
			if err := lang.configure(&b, plans, bufio.NewReader(strings.NewReader("y\n")), &output); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(output.String(), key) || len(b.index.Entries) != 16 {
				t.Fatal("incorrect change count or credential leak")
			}
			for _, r := range b.index.Entries {
				file := readFile(t, r.Path)
				if !s.allowed()[r.Path] || checksum([]byte(file)) != r.WrittenHash {
					t.Fatal("unexpected write", r.Path)
				}
				if _, ok := originals[r.Path]; ok && !strings.Contains(file, "keep") {
					t.Fatal("user data lost", r.Path)
				}
				if filepath.Dir(r.Path) == filepath.Join(s.root, "bin") {
					if strings.Contains(file, key) || !strings.Contains(file, "api-key") || strings.HasSuffix(r.Path, ".cmd") != (platform == "windows") {
						t.Fatal("unsafe launcher")
					}
					if platform == "windows" && (!strings.Contains(file, "!RAYTONE_KEY!") || strings.Contains(file, "%RAYTONE_KEY%")) {
						t.Fatal("unsafe substitution")
					}
				}
			}
			if !strings.Contains(readFile(t, s.targets["opencode"][0]), "922337203685477580795") {
				t.Fatal("large integer changed")
			}
			if platform != "windows" && runtime.GOOS != "windows" {
				fake := filepath.Join(bin, "qwen")
				if err := writeAtomic(fake, []byte("#!/bin/sh\nprintf '%s' \"$OPENAI_API_KEY|$OPENAI_MODEL|$1\"\n"), 0700); err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command(s.launcher("qwen"), "my argument")
				cmd.Env = []string{"PATH=" + bin + ":/bin:/usr/bin"}
				if got, err := cmd.Output(); err != nil || string(got) != key+"|org/demo|my argument" {
					t.Fatal("launcher did not forward arguments and key", err)
				}
			}
			again := s.plans(models, key)
			for _, p := range again {
				if p.err != nil {
					t.Fatal(p.err)
				}
				for _, e := range p.edits {
					if e.changed() {
						t.Fatal("non-idempotent", e.path)
					}
				}
			}
			next := batch{root: b.root}
			if err := lang.configure(&next, s.plans([]string{"changed"}, "different"), bufio.NewReader(strings.NewReader("yes\n")), io.Discard); err != nil {
				t.Fatal(err)
			}
			for _, run := range []*batch{&next, &b} {
				n, err := restore(run.root, run.dir, s.allowed())
				if err != nil || n != len(run.index.Entries) {
					t.Fatal("restore count", n, err)
				}
			}
			for p, v := range originals {
				if readFile(t, p) != v {
					t.Fatal("original changed", p)
				}
			}
			for _, r := range b.index.Entries {
				if !*r.Existed && exists(r.Path) {
					t.Fatal("new file remained", r.Path)
				}
			}
		})
	}
}

func TestEditedTargetsAndTamperedBackupsAreNeverOverwritten(t *testing.T) {
	for _, change := range []string{"after-preview", "after-install", "backup", "outside", "manifest", "symlink", "parent-link", "none"} {
		t.Run(change, func(t *testing.T) {
			s := fixtureSystem(t, "linux")
			path := s.targets["pi"][0]
			b := batch{root: filepath.Join(s.root, "backups")}
			putFile(t, path, "{}")
			old, err := inspect(path)
			if err != nil {
				t.Fatal(err)
			}
			e := edit{path, old, []byte("new"), 0600}
			if change == "after-preview" {
				putFile(t, path, "edited")
				if b.apply(e) == nil || readFile(t, path) != "edited" || b.dir != "" {
					t.Fatal("overwrote stale target")
				}
				return
			}
			if err = b.apply(e); err != nil {
				t.Fatal(err)
			}
			expected := "new"
			outside := filepath.Join(s.home, "outside")
			putFile(t, outside, "new")
			root := b.root
			switch change {
			case "after-install":
				putFile(t, path, "edited")
				expected = "edited"
			case "backup":
				putFile(t, filepath.Join(b.dir, "files", "0"), "tampered")
			case "outside":
				root = s.root
			case "manifest":
				b.index.Entries[0].Path = outside
				if err = b.save(); err != nil {
					t.Fatal(err)
				}
			case "symlink", "parent-link":
				victim, dest := path, outside
				if change == "parent-link" {
					victim = filepath.Dir(path)
					dest = filepath.Join(s.home, "elsewhere")
					putFile(t, filepath.Join(dest, filepath.Base(path)), "new")
				}
				if err = os.Rename(victim, victim+"-saved"); err != nil {
					t.Fatal(err)
				}
				if err = os.Symlink(dest, victim); err != nil {
					t.Skip(err)
				}
			case "none":
				expected = "{}"
				legacy := object{"version": 2, "entries": []object{{"path": path, "mode": 0100600, "existed": true, "originalHash": checksum(old.data), "writtenHash": checksum(e.data), "backup": "files/0"}}}
				data, _ := json.Marshal(legacy)
				putFile(t, filepath.Join(b.dir, "manifest.json"), string(data))
			}
			_, err = restore(root, b.dir, s.allowed())
			if (err == nil) != (change == "none") || readFile(t, path) != expected || readFile(t, outside) != "new" {
				t.Fatal("restore safety", err)
			}
		})
	}
}

func TestConflictsDoNotCreateEdits(t *testing.T) {
	for id, contents := range map[string][]string{
		"opencode": {`{"provider":{"raytone":{"options":{"baseURL":"elsewhere"}}}}`, `{"theme":"a","theme":"b"}`, `{"provider":[]}`},
		"openclaw": {`{"agents":{"defaults":{"models":"bad"}}}`},
		"pi":       {`{"providers":{"raytone":{"baseUrl":"other"}}}`},
		"claude":   {`{"env":{"ANTHROPIC_API_KEY":"keep"}}`, `{"env":{"CLAUDE_CODE_USE_VERTEX":true}}`},
		"codex":    {"personal"},
	} {
		s := fixtureSystem(t, "linux")
		for _, text := range contents {
			putFile(t, s.targets[id][0], text)
			for _, p := range s.plans([]string{"demo"}, "secret") {
				if len(p.edits) > 0 {
					t.Fatal("conflict accepted", id)
				}
			}
		}
	}
	s := fixtureSystem(t, "linux")
	putFile(t, s.targets["opencode"][0]+"c", "{}")
	if _, err := s.client("opencode", "OpenCode", []string{"demo"}, "secret"); err == nil {
		t.Fatal("ignored JSONC")
	}
}

func TestModelRequestIsDirectBoundedAndNeverFollowsRedirects(t *testing.T) {
	for _, code := range []int{200, 301, 302, 307, 401, 403, 429, 500} {
		client, server := net.Pipe()
		done := make(chan bool, 1)
		go func() {
			defer server.Close()
			r, err := http.ReadRequest(bufio.NewReader(server))
			done <- err == nil && r.Method == "GET" && r.URL.String() == "/v1/models" && r.Host == host && r.Header.Get("Authorization") == "Bearer test-only"
			fmt.Fprintf(server, "HTTP/1.1 %d status\r\nLocation: http://example.invalid/\r\nConnection: close\r\n\r\n", code)
			fmt.Fprint(server, `{"data":[{"id":"abc"},{"id":"abc"},{"id":"a&b"},{"id":"../bad"},{"id":"a\nbad"},{"id":"a/@+_-.9"}]}`)
		}()
		models, err := requestModels(client, "test-only")
		client.Close()
		if !<-done {
			t.Fatal("request target or identity changed")
		}
		if code == 200 {
			if err != nil || !slices.Equal(models.IDs, []string{"abc", "a/@+_-.9"}) {
				t.Fatal(models, err)
			}
		} else if err == nil || strings.Contains(err.Error(), "test-only") {
			t.Fatal("unsafe status", code)
		}
	}
	for _, payload := range []string{"null", "{", `{"data":[]}`, `{"data":[{"id":"@unsafe"}]}`, `{"data":[{"id":"x"}]}` + strings.Repeat(" ", maxResponse)} {
		if _, err := readModels(strings.NewReader(payload)); err == nil {
			t.Fatal("invalid payload accepted")
		}
	}
}
