package main

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"unicode"
)

func TestTerminalLanguagePrefersExplicitChoiceThenLocaleThenSystem(t *testing.T) {
	keys := []string{"RAYTONE_SETUP_LANG", "LC_ALL", "LC_MESSAGES", "LANG"}
	for _, tc := range []struct {
		tag  string
		want language
	}{
		{"en", english}, {"EN_us.UTF-8", english}, {"en-GB", english},
		{"zh", chinese}, {"zh_CN.UTF-8", chinese}, {"zh-Hant", chinese},
		{"fr_FR", chinese}, {"C", chinese}, {"english", chinese},
	} {
		for i, key := range keys {
			env := map[string]string{key: tc.tag}
			other := tc.want.text("en", "zh")
			for _, k := range keys[i+1:] {
				env[k] = other
			}
			if got := terminalLanguage(func(k string) string { return env[k] }, []string{other}); got != tc.want {
				t.Fatalf("%s=%q produced %v", key, tc.tag, got)
			}
		}
	}
	for _, tc := range []struct {
		tags []string
		want language
	}{
		{nil, chinese}, {[]string{"fr", "en-GB", "zh-CN"}, english}, {[]string{"zh-HK", "en"}, chinese},
	} {
		if got := terminalLanguage(func(string) string { return "" }, tc.tags); got != tc.want {
			t.Fatalf("system languages %v produced %v", tc.tags, got)
		}
	}
}

func TestLocalizedErrorsPreserveCausesAndVerbatimPaths(t *testing.T) {
	for _, path := range []string{"测试/文件已变化", "C:\\user's data\\work", "100%/config.json"} {
		cause := errors.New(path)
		nested := wrapIssue("无法读取 ", "Cannot read ", cause)
		err := errors.Join(wrapIssue("跳过 ", "Skipped ", nested), issue("已取消", "Cancelled"))
		if !errors.Is(err, cause) || chinese.describe(err) != "跳过 无法读取 "+path+"\n已取消" || english.describe(err) != "Skipped Cannot read "+path+"\nCancelled" {
			t.Fatal("lost error context", path)
		}
	}
}

func TestRejectedDesktopActionsHaveBothLanguagesAndNoSideEffects(t *testing.T) {
	d := testDesktop(t, "linux")
	hasHan := func(s string) bool {
		return strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0
	}
	for _, action := range []string{"preview", "codex", "apply", "restore", "other"} {
		for _, bad := range []string{"", "../" + demoPassword, desktopToken()} {
			body, err := json.Marshal(desktopRequest{Action: action, Ticket: bad, Backup: bad, Password: demoPassword + "\n"})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("POST", "/action", strings.NewReader(string(body)))
			r.Host = d.address
			r.Header.Set("Origin", "http://"+d.address)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Raytone-Session", d.secret)
			w := httptest.NewRecorder()
			d.ServeHTTP(w, r)
			var v desktopView
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || !hasHan(v.Error) || v.EnglishError == "" || hasHan(v.EnglishError) {
				t.Fatalf("%s did not return a bilingual error", action)
			}
			if strings.Contains(w.Body.String(), demoPassword) || v.Ticket != "" || exists(d.system.root) {
				t.Fatal("rejected action exposed credentials or changed state", action)
			}
		}
	}
}

func TestWizardLanguageSwitchPreservesPendingActions(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is required to run the embedded wizard script")
	}
	cmd := exec.Command(node, "testdata/language.cjs")
	cmd.Stdin = strings.NewReader(desktopJS)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
