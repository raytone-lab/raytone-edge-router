package main

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/raytone-lab/raytone-edge-router/pilot/console"
)

func TestPortalUsesConsoleThemeAndSelfContainedAssets(t *testing.T) {
	tokens, err := console.Assets.ReadFile("tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"--color-brand-navy:#182649", "--color-brand-gold:#dfae39", "--color-text-secondary:#606a7d", "--color-border-subtle:#263d6314", "--gradient-page:linear-gradient(145deg,#faf5ef 0%,#f0f5fd 40%,#edf2fa 62%,#f7f8fb)", "--color-overlay:#13244240", "--radius-16:16px"} {
		if !strings.Contains(string(tokens), rule) {
			t.Fatalf("tokens.css missing %s", rule)
		}
	}
	admin, err := console.Assets.ReadFile("app.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"var(--color-brand-navy)", "var(--radius-16)"} {
		if !strings.Contains(string(admin), rule) || !strings.Contains(userTemplate, rule) {
			t.Fatalf("console and portal do not consume token %s", rule)
		}
	}
	tags := regexp.MustCompile(`<(?:style|script)\b[^>]*>`)
	for _, state := range []userPage{{}, {Models: []modelRow{{ID: "example"}}, SetupUnavailable: true}, {Models: []modelRow{{ID: "example"}}, Welcome: true}} {
		state.Nonce = "portal-test"
		html := renderLanding(t, state)
		wantContains(t, "design tokens", html, "--color-brand-navy:#182649", "--gradient-page:linear-gradient(145deg,#faf5ef 0%,#f0f5fd 40%,#edf2fa 62%,#f7f8fb)", "--radius-16:16px")
		wantContains(t, "brand", html, `aria-label="Raytone"`, `viewBox="0 0 234.97 53.61"`)
		wantNotContains(t, "portal assets", html, ` src=`, ` style=`, `<?xml`, `href="/logos/`, `href="/app.css"`)
		for _, tag := range tags.FindAllString(html, -1) {
			if !strings.Contains(tag, `nonce="portal-test"`) {
				t.Fatal("style or script blocked by the portal CSP", tag)
			}
		}
		allowed := len(state.Models) > 0 && !state.SetupUnavailable
		for _, control := range []string{`data-copy="setup-link"`, `data-copy="setup-address"`, `id="setup-dialog"`} {
			if strings.Contains(html, control) != allowed {
				t.Fatalf("unexpected setup visibility for %s", control)
			}
		}
	}
}

func TestPortalModelMarksNeverAlterPublicCopyTargets(t *testing.T) {
	cases := map[string]string{"deepseek-v4": "deepseek", "GLM-5.4": "glm", "kimi-k3": "kimi", "k3-256k": "kimi", "k3.1-pro": "kimi", "qwen3.6-35b": "qwen", "gpt-5": "gpt", "claude-3": "claude", "custom": "", "qwenother": "", "k30": "", "local-glm": ""}
	for _, prefix := range []string{"", "org/", "group/Org/"} {
		var models []modelRow
		for id, mark := range cases {
			m := modelRow{ID: prefix + id}
			if m.Mark() != mark {
				t.Fatalf("%q got %q, want %q", m.ID, m.Mark(), mark)
			}
			models = append(models, m)
		}
		html := renderLanding(t, userPage{Models: models})
		for i, m := range models {
			id := fmt.Sprintf("model-%d", i)
			if strings.Count(html, `data-copy="`+id+`"`) != 1 || strings.Count(html, `<code id="`+id+`">`+m.ID+`</code>`) != 1 {
				t.Fatalf("wrong copy target for %q", m.ID)
			}
			if mark := m.Mark(); mark != "" {
				if strings.Count(html, `id="mark-`+mark+`"`) != 1 || !strings.Contains(html, `href="#mark-`+mark+`"`) {
					t.Fatal("missing or duplicated symbol", mark)
				}
			}
		}
	}
}

func TestPortalHasExactlyOneGuideForEachPlatform(t *testing.T) {
	for platform, guide := range map[string]string{"windows": "windows", "macos": "macos", "linux": "linux", "mobile": "manual", "": "manual"} {
		for _, welcome := range []bool{true, false} {
			html := renderLanding(t, userPage{Models: []modelRow{{ID: "test"}}, Platform: platform, Welcome: welcome})
			dialog, _ := renderDialog(t, html)
			if strings.Count(dialog, `aria-hidden="false"`) != 1 || !strings.Contains(dialog, `data-guide="`+guide+`" aria-hidden="false"`) {
				t.Fatalf("%q expected only %s", platform, guide)
			}
		}
	}
}

func TestPortalTokenAmountsKeepExactValues(t *testing.T) {
	for _, limit := range []int{1, 999, 1_000, 1_000_000, 100_000_000, 1_000_000_000} {
		for _, left := range []int{0, 1, limit / 2, limit - 1, limit} {
			held := (limit - left) / 3
			used := limit - left - held
			row := modelRow{ID: "test", usage: usage{Requests: 1234, Used: used}}
			page := userPage{Limit: limit, Left: left, Models: []modelRow{row}, usage: usage{Requests: 1234, Used: used, Held: held}}
			html := renderLanding(t, page)
			values := []int{left, used, limit, used}
			if held > 0 {
				values = append(values, held)
			}
			if page.QuotaPending() {
				values = append(values, held)
			}
			if got := strings.Count(html, "data-tokens="); got != len(values) {
				t.Fatalf("data-tokens count %d != expected %d (limit=%d left=%d used=%d held=%d)", got, len(values), limit, left, used, held)
			}
			for _, value := range values {
				wantContains(t, "exact token fallback", html, fmt.Sprintf(`data-tokens="%d" title="%s Token">%s</span>`, value, number(value), number(value)))
			}
			wantContains(t, "exact units", html, `class="model-requests">1,234<`, fmt.Sprintf(`<progress max="%d" value="%d"`, limit, left))
		}
	}
}

func TestPortalSwitchKeepsGuideArchitectureAndDownloadInSync(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	html := renderLanding(t, userPage{Models: []modelRow{{ID: "demo"}}})
	js := regexp.MustCompile(`(?s)<script nonce="test-nonce">(.*?)</script>`).FindStringSubmatch(html)[1]
	run := exec.Command(node, "-e", `
const assert=require('node:assert/strict');
const js=require('node:fs').readFileSync(0,'utf8');
const platforms=['windows','macos','linux'];
const guides=[...platforms,'manual'].map(guide=>({dataset:{guide},setAttribute(name,value){this[name]=value}}));
const downloads=platforms.map(setupDownload=>({dataset:{setupDownload}}));
const cpu={};
const option={},link=downloads[2];
const groups={'[data-guide]':guides,'[data-setup-download]':downloads,'[data-setup-os="linux"],[data-setup-download="linux"]':[option,link]};
let change;
const main={addEventListener(k,fn){if(k==='change')change=fn},querySelectorAll:name=>groups[name]||[],querySelector:name=>name==='#linux-cpu'?cpu:null};
for(const platform of ['Linux x86_64','Linux aarch64','Linux arm64','']){
 const ctx={window:{},document:{querySelector:()=>main,getElementById:()=>null},location:{protocol:'file:'},navigator:{platform}};
 require('node:vm').runInNewContext(js,ctx);
 assert.equal(cpu.value,/arm64|aarch64/.test(platform)?'arm64':'amd64');
 const modes=[...platforms,'mobile',''];
 for(const value of ['arm64','amd64','other','arm64']) for(const previous of modes) for(const next of modes){
   ctx.applySetup(previous);
   change({target:{id:'linux-cpu',value}});
   ctx.applySetup(next);
   const active=platforms.includes(next);
   assert.deepEqual(guides.filter(g=>g['aria-hidden']==='false').map(g=>g.dataset.guide),[active?next:'manual']);
   assert.deepEqual(downloads.filter(d=>!d.hidden).map(d=>d.dataset.setupDownload),active?[next]:[]);
   const arch=value==='arm64'?'arm64':'amd64';
   assert.equal(cpu.value,arch);
   for(const item of [option,link]){
     assert.equal(item.href,'/setup-linux-'+arch+'.tar.gz');
     assert.equal(item.download,'raytone-setup-linux-'+arch+'.tar.gz');
   }
 }
}
`)
	run.Stdin = strings.NewReader(js)
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("switching systems: %v %s", err, out)
	}
}

func TestPortalModelLimits(t *testing.T) {
	for _, platform := range []string{"windows", "macos", "mobile", "linux", ""} {
		for _, unavailable := range []bool{true, false} {
			html := renderLanding(t, userPage{Models: []modelRow{{ID: "demo"}}, Platform: platform, SetupUnavailable: unavailable})
			wantContains(t, "model limits", html, "整机最多同时处理 128 个模型请求", "每台终端最多 4 个", "超出限制的请求不排队", "可信局域网", "相应的模型供应商")
		}
	}
}

func TestStylesUseCanonicalTokensAndProductiveMotion(t *testing.T) {
	tokens, err := console.Assets.ReadFile("tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"--color-text-link:#182649", "--color-text-inverse:#ffffff", "--color-text-secondary:#606a7d", "--color-support-error:#b6441f", "--color-support-error-bg:#fff2ed", "--ease-productive:cubic-bezier(0.2,0,0.38,0.9)", "--duration-moderate-02:240ms", "--size-icon-sm:16px", "--radius-04:4px", "--font-size-label-sm:12px", "--line-height-label-sm:16px"} {
		if !strings.Contains(string(tokens), token) {
			t.Fatalf("tokens.css missing %s", token)
		}
	}
	appCSS, err := console.Assets.ReadFile("app.css")
	if err != nil {
		t.Fatal(err)
	}
	appJS, err := console.Assets.ReadFile("app.js")
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{"app.css": string(appCSS), "app.js": string(appJS), "landing": userTemplate}
	for name, src := range sources {
		wantNotContains(t, name, src, "font-weight:500", "font-weight:550", "font-weight:650", "font-weight:700", "font-size:11px", "clamp(12px", "cubic-bezier(", "#a34227")
	}
	wantNotContains(t, "portal hover copies", userTemplate, ".mobile-try circle{display:none}", ".mobile-try{border-radius:var(--radius-max)", ".action:not(:hover,:focus,[data-copied]) .icon{opacity:0}", "mobile-quota")
	wantContains(t, "portal primary copy always visible", userTemplate, ".row:not(:hover,:focus-within) .row-action:not([data-copied]){opacity:0}")
	if strings.Contains(string(appCSS), ".supplierDetails>.line,#editor>.item):not(:hover,:focus-within)") {
		t.Fatal("supplier settings must not be hidden behind hover")
	}
	if !strings.Contains(string(appCSS), "input[type=checkbox]{appearance:none") || strings.Contains(string(appCSS), ":not(.modelList input)") || strings.Contains(string(appCSS), "border-radius:5px") {
		t.Fatal("all checkboxes must share token radius and appearance")
	}
	wantNotContains(t, "chevrons", string(appCSS)+"\n"+userTemplate, "border-width:1.5px")
}

func TestPortalMobileAccessLayoutUsesTwoRowTokenGrid(t *testing.T) {
	styleStart := strings.Index(userTemplate, "<style nonce=")
	styleEnd := strings.Index(userTemplate, "</style>")
	if styleStart < 0 || styleEnd < styleStart {
		t.Fatal("missing landing style block")
	}
	style := userTemplate[styleStart:styleEnd]
	mobileStart := strings.Index(style, "@media(max-width:640px)")
	if mobileStart < 0 {
		t.Fatal("missing max-width:640px block")
	}
	mobile := style[mobileStart:]
	for _, rule := range []string{".action code{grid-area:value;text-align:left}", ".action .key{grid-area:key}", ".action .icon{grid-area:icon}"} {
		if !strings.Contains(mobile, rule) {
			t.Fatalf("mobile access rule missing %s", rule)
		}
	}
}
