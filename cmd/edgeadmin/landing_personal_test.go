package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
)

func TestPersonalQuotaBalanceAndTrialBlocking(t *testing.T) {
	b := newSetupService(t)
	defer b.db.Close()
	st := validSetupStation()
	rng := rand.New(rand.NewSource(17))
	today := day(time.Now())
	for i := 0; i < 120; i++ {
		limit := 1 + rng.Intn(100000)
		used := rng.Intn(limit * 2)
		held := rng.Intn(limit * 2)
		gross := used + held
		if _, err := b.db.Exec(`DELETE FROM calls WHERE account=?`, "private-account"); err != nil {
			t.Fatal(err)
		}
		b.Owners[0].Limit = limit
		if err := insertCall(b, "u1", "p/a", today, used, 0); err != nil {
			t.Fatal(err)
		}
		if err := insertCall(b, "u2", "p/b", today, 0, held); err != nil {
			t.Fatal(err)
		}
		page, err := b.overview(t.Context(), st, false)
		if err != nil {
			t.Fatal(err)
		}
		left := max(0, limit-gross)
		if page.Left != left || page.Used != used || page.Held != held {
			t.Fatalf("balance mismatch limit=%d used=%d held=%d got left=%d used=%d held=%d", limit, used, held, page.Left, page.Used, page.Held)
		}
		exhausted := used >= limit
		pending := left == 0 && used < limit && held > 0
		if page.QuotaExhausted() != exhausted || page.QuotaPending() != pending || page.QuotaBlocked() != (exhausted || pending) {
			t.Fatalf("quota state mismatch limit=%d used=%d held=%d left=%d", limit, used, held, left)
		}
	}
	pendingPage := userPage{Limit: 100000, Left: 0, usage: usage{Used: 16500, Held: 83500}, Models: []modelRow{{ID: "deepseek-chat"}}, Proof: "proof-token", View: "view-test"}
	html := renderLanding(t, pendingPage)
	wantContains(t, "pending quota", html, "当前可用 0 · ", `data-tokens="83500" title="83,500 Token">83,500</span> 待结算`, "请求结算后可刷新查看", "data-refresh", `id="playground-send" disabled`)
	wantNotContains(t, "pending quota", html, "今日额度已用完", "全额", "全部返还", "refund")
	exhaustedPage := userPage{Limit: 100000, Left: 0, usage: usage{Used: 100000, Held: 0}, Models: []modelRow{{ID: "deepseek-chat"}}, Proof: "proof-token", View: "view-test"}
	exhaustedHTML := renderLanding(t, exhaustedPage)
	wantContains(t, "exhausted quota", exhaustedHTML, "今日额度已用完 · 上海时间 00:00 重置", `id="playground-send" disabled`, "data-refresh")
	wantNotContains(t, "exhausted quota", exhaustedHTML, "当前可用 0 · ", "待结算")
	healthyPage := userPage{Limit: 100000, Left: 50000, usage: usage{Used: 20000, Held: 30000}, Models: []modelRow{{ID: "deepseek-chat"}}, Proof: "proof-token", View: "view-test"}
	healthyHTML := renderLanding(t, healthyPage)
	wantContains(t, "healthy quota", healthyHTML, "待结算预留 ", "data-tokens=\"30000\"")
	wantNotContains(t, "healthy quota", healthyHTML, "今日额度已用完", "当前可用 0 ·")
	if strings.Contains(strings.Split(healthyHTML, `id="playground-send"`)[1][:20], "disabled") {
		t.Fatal("healthy playground send disabled")
	}
	englishPending := renderLanding(t, userPage{Limit: 100000, Left: 0, usage: usage{Used: 16500, Held: 83500}, Models: []modelRow{{ID: "deepseek-chat"}}, portalLocale: languageEnglish})
	wantContains(t, "english pending", englishPending, "0 available now · ", "pending", "Refresh after requests settle to check again", "Daily tokens are shared by devices under the account.")
	englishExhausted := renderLanding(t, userPage{Limit: 100000, Left: 0, usage: usage{Used: 100000}, Models: []modelRow{{ID: "deepseek-chat"}}, portalLocale: languageEnglish})
	wantContains(t, "english exhausted", englishExhausted, "Daily quota used up · Resets at 00:00 Shanghai time")
}

func insertCall(b *service, id, model, dayValue string, used, held int) error {
	_, err := b.db.Exec(`INSERT INTO calls(id,account,device,model,day,used,reserved) VALUES(?,?,?,?,?,?,?)`, id, "private-account", "device-1", model, dayValue, used, held)
	return err
}

func TestPersonalCopyTargetsAndFeedback(t *testing.T) {
	models := []string{"deepseek-chat", "gpt-image-1"}
	rows := []modelRow{{ID: models[0]}, {ID: models[1]}}
	html := renderLanding(t, userPage{Models: rows, Proof: "proof-token", View: "view-test"})
	manualStart := strings.Index(html, "手动接入客户端")
	manualEnd := strings.Index(html, `class="setup-url"`)
	if manualStart < 0 || manualEnd <= manualStart {
		t.Fatal("manual and automatic setup sections missing")
	}
	manual := html[manualStart:manualEnd]
	base := strings.Index(manual, `data-copy="endpoint"`)
	apiKey := strings.Index(manual, "API Key")
	passwordLabel := strings.Index(manual, "使用个人 Wi-Fi 密码")
	modelID := strings.Index(manual, "模型 ID")
	modelCopy := strings.Index(manual, "选择并复制模型 ID")
	if base < 0 || apiKey < 0 || passwordLabel < 0 || modelID < 0 || modelCopy < 0 || !(base < apiKey && apiKey < modelID && passwordLabel < modelCopy) {
		t.Fatal("manual setup steps out of order")
	}
	wantContains(t, "manual labels", manual, "复制接口地址", "Base URL", `id="endpoint">`+lanURL+`v1</code>`, "API Key", "使用个人 Wi-Fi 密码", "模型 ID", "选择并复制模型 ID", `href="#models"`)
	wantContains(t, "auto labels", html[manualEnd:], "复制电脑配置链接", `id="setup-link">http://192.168.8.1:18885/#setup</code>`)
	for _, id := range models {
		wantContains(t, "row copy labels", html, `aria-label="复制 `+id+` 模型 ID"`)
	}
	wantNotContains(t, "old labels", html, "已复制地址", "Address copied", "Agent 接入", "Agent access")
	wantNotContains(t, "no password input", html, `type="password"`, `id="password"`, `value="secret"`)
}

func TestPersonalUnverifiedAndNoAccessStates(t *testing.T) {
	unverified := renderLanding(t, userPage{Unverified: true})
	wantContains(t, "unverified", unverified, "暂时无法核验连接，正在重试", "立即重试", `href="/" data-retry`, "仅上网可关闭此页")
	wantNotContains(t, "unverified", strings.Split(unverified, "<script")[0], "当前连接没有可用模型", `data-proof=`, `href="/setup-`, `id="setup-dialog"`, `id="playground-dialog"`)
	unverifiedEnglish := renderLanding(t, userPage{Unverified: true, portalLocale: languageEnglish})
	wantContains(t, "english unverified", unverifiedEnglish, "Unable to verify your connection right now. Retrying.", "Retry now", "If you only need internet access, you can close this page.")

	noAccess := renderLanding(t, userPage{Name: "secret-account", URL: lanURL + "v1"})
	wantContains(t, "no access", noAccess, "当前连接没有可用模型", "确认已连用户 Wi-Fi → 请管理员核对模型授权和供应商", "仅上网可关闭此页")
	wantNotContains(t, "no access privacy", strings.Split(noAccess, "<script")[0], "secret-account", "secret", `data-proof=`, `href="/setup-`)
	noAccessEnglish := renderLanding(t, userPage{portalLocale: languageEnglish})
	wantContains(t, "english no access", noAccessEnglish, "No models available on this connection", "Confirm you are connected to the user Wi-Fi → Ask your administrator to check model access and providers", "If you only need internet access, you can close this page.")

	station := validSetupStation()
	for _, tc := range []struct {
		name       string
		mutate     func(*service, *agentapi.Station)
		unverified bool
	}{
		{"unsynced", func(b *service, _ *agentapi.Station) { b.synced["private-account"] = false }, true},
		{"gateway-down", func(b *service, _ *agentapi.Station) { b.gatewayOK = false }, true},
		{"wireless-down", func(b *service, _ *agentapi.Station) { b.wirelessOK = false }, true},
		{"inactive", func(_ *service, st *agentapi.Station) { st.Active = false }, false},
		{"disabled", func(_ *service, st *agentapi.Station) { st.Enabled = false }, false},
		{"stale-credential", func(_ *service, st *agentapi.Station) { st.CredentialVersion = "old" }, false},
		{"wifi-disabled", func(b *service, _ *agentapi.Station) { b.Owners[0].WiFi = false }, false},
		{"no-models", func(b *service, _ *agentapi.Station) { b.Owners[0].Models = nil }, false},
		{"all-providers-paused", func(b *service, _ *agentapi.Station) { b.providerEnabled["p"] = false }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newSetupService(t)
			defer svc.db.Close()
			candidate := station
			tc.mutate(svc, &candidate)
			page, err := svc.overview(t.Context(), candidate, false)
			if err != nil {
				t.Fatal(err)
			}
			wantNotContains(t, "private data", renderLanding(t, page), `id="owner"`, `id="playground-dialog"`, `id="models"`)
			if page.Unverified != tc.unverified || len(page.Models) != 0 || page.Proof != "" {
				t.Fatalf("wrong state unverified=%v models=%d name=%q", page.Unverified, len(page.Models), page.Name)
			}
		})
	}
	authorizedUnavailable := renderLanding(t, userPage{Models: []modelRow{{ID: "deepseek-chat"}}, SetupUnavailable: true, Proof: "proof-token", View: "view-test"})
	wantContains(t, "authorized without packages", authorizedUnavailable, "手动接入客户端", "复制接口地址", "电脑配置工具当前不可用，请按上方手动接入客户端。")
	wantNotContains(t, "authorized without packages", authorizedUnavailable, `href="/setup-`, `id="setup-dialog"`, `data-setup-entry`, `data-copy="setup-link"`)
}

func TestPersonalSetupGuidesExposePublisherAndArchitecture(t *testing.T) {
	previous := windowsSetupPublisher
	t.Cleanup(func() { windowsSetupPublisher = previous })
	windowsSetupPublisher = "Example Software Ltd"
	for _, platform := range []string{"windows", "macos", "linux", "mobile", ""} {
		for _, lang := range []portalLocale{languageChinese, languageEnglish} {
			html := renderLanding(t, userPage{Models: []modelRow{{ID: "deepseek-chat"}}, Platform: platform, portalLocale: lang})
			if lang.English() {
				wantContains(t, "english guides", html, "Verify the digital signature. Expected publisher: Example Software Ltd.", "type y to confirm or press Enter to cancel", "preview and confirm the configuration in your browser", "Download Linux x64 setup tool")
			} else {
				wantContains(t, "chinese guides", html, "运行前请核对数字签名。预期发布者：Example Software Ltd。", "窗口中预览后输入 y 确认，直接回车取消", "在浏览器中预览并确认配置", "下载 Linux x64 工具")
			}
		}
	}
	windowsSetupPublisher = ""
	for _, lang := range []portalLocale{languageChinese, languageEnglish} {
		html := renderLanding(t, userPage{Models: []modelRow{{ID: "deepseek-chat"}}, Platform: "windows", portalLocale: lang})
		if lang.English() {
			wantContains(t, "english default signature", html, "Verify the digital signature.")
			wantNotContains(t, "english default publisher", html, "Expected publisher", "Example Software Ltd")
		} else {
			wantContains(t, "chinese default signature", html, "运行前请核对数字签名。")
			wantNotContains(t, "chinese default publisher", html, "预期发布者", "Example Software Ltd")
		}
	}
}

func TestPersonalConcurrencyAndQuotaMessages(t *testing.T) {
	for _, lang := range []portalLocale{languageChinese, languageEnglish} {
		html := renderLanding(t, userPage{Models: []modelRow{{ID: "deepseek-chat"}}, portalLocale: lang})
		if lang.English() {
			wantContains(t, "english limits", html,
				fmt.Sprintf("The router handles up to %d model requests at once, with a limit of %d per device.", agentapi.MaxConcurrent, agentapi.MaxConcurrentPerDevice),
				"Concurrent requests are limited by the router and this device, and the playground and API share these slots.",
				"Daily tokens are shared by devices under the account.",
				"try again later")
			wantNotContains(t, "english limits", html, "up to 8 model requests", "2 per account", "per account")
		} else {
			wantContains(t, "chinese limits", html,
				fmt.Sprintf("整机最多同时处理 %d 个模型请求，每台终端最多 %d 个。", agentapi.MaxConcurrent, agentapi.MaxConcurrentPerDevice),
				"同时请求受整机和本设备限制，网页试用与 API 共用名额。",
				"每日 Token 由账号下的设备共享。",
				"请稍后重试")
			wantNotContains(t, "chinese limits", html, "整机最多同时处理 8", "每个账号最多 2 个")
		}
		for _, code := range []string{"edge_busy", "device_busy", "rate_limited"} {
			if zh := playgroundMessage(languageChinese, code); !strings.Contains(zh, "稍后") {
				t.Fatalf("%s Chinese message lacks retry hint: %s", code, zh)
			}
			if en := playgroundMessage(languageEnglish, code); !strings.Contains(en, "later") {
				t.Fatalf("%s English message lacks retry hint: %s", code, en)
			}
		}
		if zh := playgroundMessage(languageChinese, "daily_budget"); !strings.Contains(zh, "当前可用 Token") {
			t.Fatalf("Chinese budget message lacks balance guidance: %s", zh)
		}
		if en := playgroundMessage(languageEnglish, "daily_budget"); !strings.Contains(en, "available tokens") {
			t.Fatalf("English budget message lacks balance guidance: %s", en)
		}
	}
}

func TestPersonalQuotaStatusHasSingleCanonicalBlock(t *testing.T) {
	base := userPage{Name: "研发组", URL: lanURL + "v1", Models: []modelRow{{ID: "deepseek-chat"}}}
	for _, locale := range []portalLocale{languageChinese, languageEnglish} {
		for _, limit := range []int{0, 1, 100000} {
			for _, used := range []int{0, 1, limit / 2, max(0, limit-1), limit, limit + 1} {
				for _, held := range []int{0, 1, 50000} {
					page := base
					page.portalLocale = locale
					page.Limit, page.Used, page.Held = limit, used, held
					page.Left = max(0, limit-used-held)
					html := renderLanding(t, page)
					wantNotContains(t, "no duplicate header quota", html, "mobile-quota")
					if n := strings.Count(html, `class="held`); n > 1 {
						t.Fatalf("at most one held/quota state block, got %d (limit=%d used=%d held=%d)", n, limit, used, held)
					}
					summaryStart := strings.Index(html, `class="summary"`)
					accessStart := strings.Index(html, `<section class="access"`)
					if summaryStart < 0 || accessStart < summaryStart {
						t.Fatal("summary/access structure missing")
					}
					beforeSummary := html[:summaryStart]
					summary := html[summaryStart:accessStart]
					if n := strings.Count(beforeSummary, "data-refresh"); n != 0 {
						t.Fatalf("title/actions area must not duplicate refresh action, got %d", n)
					}
					if page.QuotaBlocked() {
						if strings.Count(summary, "data-refresh") != 1 || strings.Count(summary, `id="quota-status"`) != 1 {
							t.Fatalf("blocked quota must have exactly one status and refresh in summary (limit=%d used=%d held=%d)", limit, used, held)
						}
						idx := strings.Index(html, `id="quota-status"`)
						if idx < summaryStart || idx > accessStart {
							t.Fatal("quota status must live in usage summary section")
						}
						block := html[idx:min(len(html), idx+700)]
						if page.QuotaExhausted() {
							if locale.English() {
								wantContains(t, "exhausted status", block, "Daily quota used up")
							} else {
								wantContains(t, "exhausted status", block, "今日额度已用完")
							}
						} else if locale.English() {
							wantContains(t, "pending status", block, "pending")
						} else {
							wantContains(t, "pending status", block, "待结算")
						}
					} else if strings.Contains(summary, `id="quota-status"`) || strings.Contains(summary, "data-refresh") {
						t.Fatalf("healthy/unblocked quota must not render blocked status or refresh (limit=%d used=%d held=%d left=%d)", limit, used, held, page.Left)
					}
				}
			}
		}
	}
}

func TestModelInitialComesFromUnprefixedName(t *testing.T) {
	for _, tc := range []struct{ id, want string }{
		{"openai/text-embedding-3-small", "T"},
		{"org/sub/Custom-Model", "C"},
		{"local-glm", "L"},
		{"", "?"},
		{"trailing/", "?"},
		{"a/b/模型-1", "模"},
	} {
		if got := (modelRow{ID: tc.id}).Initial(); got != tc.want {
			t.Fatalf("Initial(%q) = %q, want %q", tc.id, got, tc.want)
		}
	}
	for _, prefix := range []string{"", "org/", "group/sub/"} {
		for _, name := range []string{"text-embedding-3-small", "custom-model", "bge-m3"} {
			m := modelRow{ID: prefix + name}
			if m.Mark() != "" {
				t.Fatalf("expected fallback mark for %s", m.ID)
			}
			html := renderLanding(t, userPage{Models: []modelRow{m}})
			wantContains(t, "fallback badge", html, `<span class="badge" aria-hidden="true">`+m.Initial()+`</span>`)
		}
	}
}

func TestPersonalBrowserProperties(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil || exec.Command("node", "-e", "require.resolve(process.env.PLAYWRIGHT_CORE || 'playwright-core')").Run() != nil {
		t.Skip("set NODE_PATH to the directory containing playwright-core for browser checks")
	}
	base := userPage{Name: "Private owner", View: "same", Proof: "test-proof", Platform: "windows", Models: []modelRow{{ID: "deepseek-chat"}, {ID: "glm-5.3"}, {ID: "gpt-image-1"}, {ID: "text-embedding-3-small"}, {ID: "qwen-plus"}, {ID: "kimi-k2"}}}
	pages := map[string]string{"ready": renderLanding(t, base), "denied": renderLanding(t, userPage{})}
	for _, locale := range []portalLocale{languageChinese, languageEnglish} {
		catalog := base
		catalog.portalLocale = locale
		catalog.Name = strings.Repeat("Design-", 5)
		catalog.Models = make([]modelRow, 32)
		for i := range catalog.Models {
			catalog.Models[i] = modelRow{ID: fmt.Sprintf("deepseek-%s%d", strings.Repeat("longname", i%4*4), i), usage: usage{Requests: i * 1001, Used: i * 123456}}
		}
		pages["catalog-"+locale.Lang()] = renderLanding(t, catalog)
	}
	for name, rows := range map[string][]modelRow{"images": base.Models[2:3], "embeddings": base.Models[3:4], "changed": base.Models[2:]} {
		page := base
		page.Models = rows
		pages[name] = renderLanding(t, page)
	}
	for name, used := range map[string]int{"pending": 16500, "spent": 100000} {
		page := base
		page.Limit, page.Used, page.Held = 100000, used, 100000-used
		pages[name] = renderLanding(t, page)
	}
	heldPage := base
	heldPage.Limit, heldPage.Left, heldPage.Used, heldPage.Held = 100000, 40000, 50000, 10000
	pages["held"] = renderLanding(t, heldPage)
	page := base
	page.SetupUnavailable = true
	pages["manual"] = renderLanding(t, page)
	base.Welcome = true
	pages["welcome"] = renderLanding(t, base)
	base.Platform = "mobile"
	pages["phone"] = renderLanding(t, base)
	base.Welcome, base.portalLocale = false, languageEnglish
	pages["english"] = renderLanding(t, base)
	data, err := json.Marshal(pages)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "node", "landing_personal_test.cjs")
	cmd.Stdin = strings.NewReader(string(data))
	cmd.Env = append(os.Environ(), "PORTAL_URL="+lanURL)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("browser checks: %v\n%s", err, out)
	}
}
