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
	"strings"
	"sync"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
)

type setupDownload struct {
	OS       string
	Path     string
	Filename string
	File     *os.File
	Size     int64
}

var setupPackageDigests string

var setupPackages = map[string]string{
	"windows-amd64":   "setup-windows.exe",
	"macos-universal": "setup-macos.zip",
	"linux-amd64":     "setup-linux-amd64.tar.gz",
	"linux-arm64":     "setup-linux-arm64.tar.gz",
}

var setupDownloads = sync.OnceValue(func() []setupDownload {
	executable, err := os.Executable()
	if err != nil {
		return nil
	}
	return loadPackages(filepath.Dir(executable), setupPackageDigests)
})

func verifiedSetup(dir, target, digest string) *setupDownload {
	name, known := setupPackages[target]
	if !known {
		return nil
	}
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
	if len(hashes) != len(setupPackages) {
		return nil
	}
	var files []setupDownload
	for target := range setupPackages {
		file := verifiedSetup(dir, target, hashes[target])
		if file == nil {
			for _, f := range files {
				f.File.Close()
			}
			return nil
		}
		files = append(files, *file)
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
	download, ok := findSetup(r.URL.EscapedPath())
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
	return download, true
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
		download, ok := setupDownloadRequest(r)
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
			http.Error(w, portalLanguage(r).T("暂时无法读取账号，请稍后重试。", "Unable to read your account. Please try again later."), http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		st, err := resolve(ctx, peer)
		if err != nil || ctx.Err() != nil {
			http.Error(w, portalLanguage(r).T("暂时无法读取账号，请稍后重试。", "Unable to read your account. Please try again later."), http.StatusServiceUnavailable)
			return
		}
		if !allowed(st) {
			http.Error(w, portalLanguage(r).T("当前连接没有可用模型。", "No models are available on this connection."), http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="`+download.Filename+`"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, download.Filename, time.Time{}, io.NewSectionReader(download.File, 0, download.Size))
	})
}
