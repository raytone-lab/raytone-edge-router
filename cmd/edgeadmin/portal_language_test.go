package main

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
)

func TestPortalLanguagePriority(t *testing.T) {
	for _, test := range []struct{ header, want string }{
		{"", "zh-CN"}, {"fr, *", "zh-CN"}, {"fr, EN-gb, zh", "en"}, {"zh-Hant-TW, en-US", "zh-CN"},
		{"zh;q=0.3, en-US;q=0.7", "en"}, {"en;q=0.7, zh;q=0.9", "zh-CN"},
		{"en;q=0, en;q=NaN, en;q=2, en;q=-1", "zh-CN"}, {"en-, en-!, en;q=oops", "zh-CN"},
	} {
		for _, preference := range []string{"", "en", "zh-CN", "zh", "en-x", "invalid"} {
			r := httptest.NewRequest("GET", lanURL, nil)
			r.Header.Set("Accept-Language", test.header)
			want := test.want
			if preference != "" {
				r.AddCookie(&http.Cookie{Name: portalLanguageCookie, Value: preference})
				if preference == "en" || preference == "zh-CN" {
					want = preference
				}
			}
			if got := string(portalLanguage(r)); got != want {
				t.Fatalf("header %q preference %q: got %q, want %q", test.header, preference, got, want)
			}
		}
	}
}

func TestPortalLanguagePreservesPrivateDataAndLimits(t *testing.T) {
	for _, lang := range []portalLocale{languageChinese, languageEnglish} {
		for _, count := range []int{0, 1, 2} {
			page := userPage{portalLocale: lang, Name: "团队 <a>&", Models: []modelRow{{ID: "my-自定义<&>"}}, Proof: "test-proof", View: "test-view", URL: lanURL + "v1"}
			page.Models[0].Requests = count
			page.Other.Requests = count
			page.Held = count
			body := renderLanding(t, page)
			for _, want := range []string{html.EscapeString(page.Name), html.EscapeString(page.Models[0].ID), page.URL, "test-proof", "test-view", "<html lang=\"" + page.Lang() + "\">",
				page.T("请核对数字签名", "Verify the digital signature"),
				fmt.Sprintf(page.T("整机最多同时处理 %d 个模型请求", "up to %d model requests"), agentapi.MaxConcurrent),
				fmt.Sprintf(page.T("每个账号最多 %d 个", "%d per account"), agentapi.MaxConcurrentPerAccount)} {
				if !strings.Contains(body, want) {
					t.Fatalf("%s missing %q", page.Lang(), want)
				}
			}
			if strings.Contains(body, page.Name) || strings.Contains(body, page.Models[0].ID) || strings.Contains(body, "1 requests") || strings.Contains(body, ">1</span> tokens") || strings.Contains(body, "ZgotmplZ") {
				t.Fatalf("%s incorrect escaping or count %d", page.Lang(), count)
			}
			if lang.English() {
				for _, data := range []string{"中文", "团队", "自定义", "图层"} {
					body = strings.ReplaceAll(body, data, "")
				}
				if pos := strings.IndexFunc(body, func(r rune) bool { return unicode.Is(unicode.Han, r) }); pos >= 0 {
					t.Fatalf("unexpected Chinese at %q", body[pos:min(len(body), pos+75)])
				}
			}
		}
	}
}

func TestPortalLanguagePreservesPlaygroundStatus(t *testing.T) {
	for code, prefix := range map[string]string{
		"edge_busy":    fmt.Sprintf("The router is already handling %d model requests", agentapi.MaxConcurrent),
		"account_busy": fmt.Sprintf("Your account already has %d model requests", agentapi.MaxConcurrentPerAccount),
		"daily_budget": "Daily quota", "rate_limited": "Too many playground requests",
	} {
		r := playgroundTestRequest("{\"model\":\"model-a\",\"prompt\":\"问题\"}")
		r.Header.Set("Accept-Language", "zh-CN")
		r.AddCookie(&http.Cookie{Name: portalLanguageCookie, Value: "en"})
		api := &fakePlayground{status: 429, code: code}
		w := servePlaygroundHTTP(playgroundVerifyStation(nil, r.Header.Get("X-Edge-Playground")), api, r)
		var message map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &message); err != nil || len(message) != 1 || !strings.HasPrefix(message["error"], prefix) || w.Code != 429 || w.Header().Get("Content-Language") != "en" || api.prompt != "问题" || api.calls != 1 {
			t.Errorf("%s returned %d %s", code, w.Code, w.Body.String())
		}
	}
}
