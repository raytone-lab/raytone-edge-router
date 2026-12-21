package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
)

type setupDownload struct {
	OS       string
	Path     string
	Filename string
	Content  string
	File     *os.File
	Size     int64
}

var setupPackageDigests string

var setupDownloads = sync.OnceValue(func() []setupDownload {
	executable, err := os.Executable()
	if err != nil {
		return nil
	}
	return loadPackages(filepath.Dir(executable), setupPackageDigests)
})

func verifiedSetup(dir, target, digest string) *setupDownload {
	expected, err := hex.DecodeString(digest)
	if err != nil || len(expected) != sha256.Size {
		return nil
	}
	path := filepath.Join(dir, "setup-"+digest+".bin")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 16<<20 || info.Mode().Perm()&0222 != 0 {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		file.Close()
		return nil
	}
	hash := sha256.New()
	n, err := io.Copy(hash, file)
	if err != nil || n != info.Size() || hex.EncodeToString(hash.Sum(nil)) != digest {
		file.Close()
		return nil
	}
	name := "setup-" + target
	if target == "windows-amd64" {
		name = "setup-windows.exe"
	}
	return &setupDownload{OS: target, Path: "/" + name, Filename: "raytone-" + name, File: file, Size: n}
}

func loadPackages(dir, manifest string) []setupDownload {
	hashes := map[string]string{}
	for _, entry := range strings.Split(manifest, ",") {
		name, digest, ok := strings.Cut(entry, ":")
		if _, exists := hashes[name]; !ok || exists {
			return nil
		}
		hashes[name] = digest
	}
	targets := []string{"windows-amd64", "darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64"}
	if len(hashes) != len(targets) {
		return nil
	}
	var files []setupDownload
	for _, target := range targets {
		file := verifiedSetup(dir, target, hashes[target])
		if file == nil {
			for _, f := range files {
				f.File.Close()
			}
			return nil
		}
		files = append(files, *file)
	}
	for _, platform := range []string{"macos", "linux"} {
		osName := "linux"
		if platform == "macos" {
			osName = "darwin"
		}
		name := "setup-" + platform + ".sh"
		files = append(files, setupDownload{OS: platform, Path: "/" + name, Filename: "raytone-" + name, Content: shellWrapper(osName, hashes[osName+"-amd64"], hashes[osName+"-arm64"])})
	}
	return files
}

func findSetup(path string) (setupDownload, bool) {
	for _, download := range setupDownloads() {
		if download.Path == path {
			return download, true
		}
	}
	return setupDownload{}, false
}

func shellWrapper(platform, amd64, arm64 string) string {
	return strings.NewReplacer("@OS@", platform, "@AMD@", amd64, "@ARM@", arm64, "@URL@", lanURL).Replace(`#!/bin/sh
set -eu
umask 077
fail() { printf '%s\n' "$1" >&2; exit 1; }
case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) fail '请在 macOS 或 Linux 上运行。' ;;
esac
[ "$os" = '@OS@' ] || fail '系统不匹配，请在配置页面重新选择系统。'
case "$(uname -m)" in
  amd64|x86_64) arch=amd64; expected='@AMD@' ;;
  arm64|aarch64) arch=arm64; expected='@ARM@' ;;
  *) fail '仅支持 x86_64 和 ARM64。' ;;
esac
dir=$(mktemp -d "${TMPDIR:-/tmp}/raytone-setup.XXXXXXXX") || fail '无法创建临时目录。'
trap 'rm -rf -- "$dir"' EXIT
trap 'exit 1' HUP INT TERM
app="$dir/setup"
url="@URL@setup-$os-$arch"
printf '%s\n' '正在从路由器下载并校验配置工具…'
if command -v curl >/dev/null 2>&1; then
  curl -q --noproxy '*' -fsS --connect-timeout 5 --max-time 60 -o "$app" "$url" || fail '下载失败，请确认 Wi-Fi 连接或重新下载脚本。'
elif command -v wget >/dev/null 2>&1; then
  case "$(wget --help 2>&1)" in
    *BusyBox*) wget -Y off -T 60 -O "$app" "$url" ;;
    *) wget --no-proxy --max-redirect=0 -T 60 -t 1 -O "$app" "$url" ;;
  esac || fail '下载失败，请确认 Wi-Fi 连接或重新下载脚本。'
else
  fail '需要 curl 或 wget。'
fi
if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum <"$app")
elif command -v shasum >/dev/null 2>&1; then
  actual=$(shasum -a 256 <"$app")
else
  fail '需要 sha256sum 或 shasum。'
fi
[ "${actual%% *}" = "$expected" ] || fail '文件校验失败，请从配置页面重新下载脚本。'
chmod 700 "$app"
RAYTONE_SETUP_SCRIPT="$0" "$app" "$@"
`)
}

func requestPlatform(ua string) string {
	lower := strings.ToLower(ua)
	for _, token := range []string{"android", "iphone", "ipad", "ipod", "iemobile", "opera mini", "windows phone", "mobile"} {
		if strings.Contains(lower, token) {
			return "mobile"
		}
	}
	if strings.Contains(lower, "cros") {
		return ""
	}
	switch {
	case strings.Contains(lower, "windows"):
		return "windows"
	case strings.Contains(lower, "macintosh") || strings.Contains(lower, "mac os x"):
		return "macos"
	case strings.Contains(lower, "linux") || strings.Contains(lower, "x11"):
		return "linux"
	}
	return ""
}

func lanPeer(r *http.Request) (netip.Addr, bool) {
	if r.URL == nil {
		return netip.Addr{}, false
	}
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !lanSubnet.Contains(peer.Addr().Unmap()) || r.TLS != nil || r.Host != lanAddress || r.URL.IsAbs() || (r.Header.Get("Origin") != "" && r.Header.Get("Origin")+"/" != lanURL) {
		return netip.Addr{}, false
	}
	return peer.Addr().Unmap(), true
}

func setupDownloadRequest(r *http.Request) (setupDownload, bool) {
	if r.Method != http.MethodGet || r.URL == nil || r.URL.IsAbs() || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.Fragment != "" {
		return setupDownload{}, false
	}
	script, ok := findSetup(r.URL.EscapedPath())
	if !ok {
		return setupDownload{}, false
	}
	if r.Header.Get("Purpose") != "" || r.Header.Get("Sec-Purpose") != "" {
		return setupDownload{}, false
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin+"/" != lanURL {
		return setupDownload{}, false
	}
	site := r.Header.Get("Sec-Fetch-Site")
	if site != "" && site != "same-origin" && site != "none" {
		return setupDownload{}, false
	}
	switch mode := r.Header.Get("Sec-Fetch-Mode"); mode {
	case "", "navigate":
	case "no-cors":
		dest := r.Header.Get("Sec-Fetch-Dest")
		if site != "same-origin" || (dest != "" && dest != "empty") {
			return setupDownload{}, false
		}
	default:
		return setupDownload{}, false
	}
	if user := r.Header.Get("Sec-Fetch-User"); user != "" && user != "?1" {
		return setupDownload{}, false
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		u, err := url.Parse(ref)
		if err != nil || u.Scheme != "http" || u.Host != lanAddress || u.User != nil || u.Opaque != "" {
			return setupDownload{}, false
		}
	}
	return script, true
}

func (b *service) setupAllowed(st agentapi.Station) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.account(st.Account)
	if !st.Active || !st.Enabled || st.Device == "" || st.Identity.Session == "" || a == nil || a.KeyID != st.CredentialVersion || !a.WiFi || len(a.Models) == 0 || !b.synced[a.ID] || !b.gatewayOK || !b.wirelessOK {
		return false
	}
	for _, route := range a.Models {
		if b.routeEnabled(route) {
			return true
		}
	}
	return false
}

type setupResolve func(context.Context, netip.Addr) (agentapi.Station, error)

func setupHandler(resolve setupResolve, allowed func(agentapi.Station) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, ok := lanPeer(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		script, ok := setupDownloadRequest(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		if resolve == nil || allowed == nil {
			http.Error(w, "暂时无法读取账号，请稍后重试。", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		st, err := resolve(ctx, peer)
		if err != nil || ctx.Err() != nil {
			http.Error(w, "暂时无法读取账号，请稍后重试。", http.StatusServiceUnavailable)
			return
		}
		if !allowed(st) {
			http.Error(w, "当前连接没有可用模型。", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="`+script.Filename+`"`)
		if script.File != nil {
			w.Header().Set("Content-Type", "application/octet-stream")
			http.ServeContent(w, r, script.Filename, time.Time{}, io.NewSectionReader(script.File, 0, script.Size))
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(script.Content)))
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, script.Content)
	})
}
