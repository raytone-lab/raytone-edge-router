package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

type desktopRequest struct {
	Action, Password, Ticket, Backup, Model string
}

type clientPreview struct {
	Name, Hint, Status string
	EnglishName        string `json:",omitempty"`
	EnglishHint        string `json:",omitempty"`
	Paths              []string
}

type desktopView struct {
	Models, Backups       []string
	Clients               []clientPreview
	Ticket, Error, Backup string
	EnglishError          string `json:",omitempty"`
	Count                 int
	Codex                 bool
}

type pendingChange struct {
	ticket string
	plans  []plan
	models []string
	folder string
	backup manifest
}

type desktopSession struct {
	mu              sync.Mutex
	address, secret string
	system          system
	pending         pendingChange
	done            chan struct{}
	fetch           func(*system, string) ([]string, error)
}

func desktopToken() string {
	var token [32]byte
	rand.Read(token[:])
	return hex.EncodeToString(token[:])
}

func (s system) desktopPath() string {
	dirs := []string{os.Getenv("PATH"), "/usr/local/bin"}
	if s.platform == "darwin" {
		dirs = append(dirs, "/opt/homebrew/bin")
	}
	for _, dir := range []string{".local", ".opencode", ".bun"} {
		dirs = append(dirs, filepath.Join(s.home, dir, "bin"))
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}

var backupName = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{16}$`)

func (d *desktopSession) preview(p pendingChange) desktopView {
	v := desktopView{Models: p.models}
	for _, item := range p.plans {
		client := clientPreview{Name: item.name, Hint: item.hint, EnglishHint: item.englishHint, Status: "无需修改"}
		if item.providesKey {
			client.Name = "专用启动器的密码文件"
			client.EnglishName = "Launcher credential file"
		}
		switch {
		case item.err != nil:
			client.Status, client.Hint = "已跳过", item.err.Error()
			client.EnglishHint = english.describe(item.err)
		case len(item.edits) == 0:
			client.Status = "手动配置"
		default:
			if item.name == "Codex" {
				v.Codex = true
			}
			for _, file := range item.edits {
				if file.changed() {
					client.Paths = append(client.Paths, file.path)
					v.Count++
				}
			}
			if len(client.Paths) > 0 {
				client.Status = "待写入"
			}
		}
		v.Clients = append(v.Clients, client)
	}
	p.ticket = desktopToken()
	d.pending = p
	v.Ticket = p.ticket
	return v
}

func (d *desktopSession) handle(q desktopRequest) (desktopView, error) {
	var v desktopView
	root := filepath.Join(d.system.root, "backups")
	p := d.pending
	switch q.Action {
	case "close":
		d.pending = pendingChange{}
		close(d.done)
	case "reset":
		d.pending = pendingChange{}
	case "backups":
		d.pending = pendingChange{}
		if err := safePath(root); err != nil {
			return v, err
		}
		dirs, err := os.ReadDir(root)
		if err != nil && !os.IsNotExist(err) {
			return v, err
		}
		for _, dir := range dirs {
			if dir.IsDir() && backupName.MatchString(dir.Name()) {
				v.Backups = append(v.Backups, dir.Name())
			}
		}
		slices.Reverse(v.Backups)
	case "restore":
		d.pending = pendingChange{}
		if !backupName.MatchString(q.Backup) {
			return v, issue("请选择本机备份", "Please choose a local backup")
		}
		dir, m, err := readBackup(root, filepath.Join(root, q.Backup))
		if err != nil {
			return v, err
		}
		if _, err = restoreFiles(dir, m, d.system.allowed(), true, false); err != nil {
			return v, err
		}
		for _, f := range m.Entries {
			status := "恢复原文件"
			if !*f.Existed {
				status = "移除新增文件"
			}
			v.Clients = append(v.Clients, clientPreview{Name: filepath.Base(f.Path), Hint: f.Path, Status: status})
		}
		v.Count = len(m.Entries)
		v.Ticket = desktopToken()
		d.pending = pendingChange{ticket: v.Ticket, folder: dir, backup: m}
	case "preview":
		d.pending = pendingChange{}
		if len(q.Password) == 0 || len(q.Password) > 2048 || len([]rune(q.Password)) > 512 || strings.IndexFunc(q.Password, func(r rune) bool { return r < 32 || r == 127 }) >= 0 {
			return v, issue("请输入个人 Wi-Fi 密码", "Please enter your personal Wi-Fi password")
		}
		ids, err := d.fetch(&d.system, q.Password)
		if err != nil {
			return v, err
		}
		d.system.binaries = map[string]bool{}
		d.system.extensions = map[string]bool{}
		d.system.detect(d.system.desktopPath())
		return d.preview(pendingChange{plans: d.system.plans(ids, q.Password), models: ids}), nil
	case "codex":
		if q.Ticket == "" || q.Ticket != p.ticket || p.folder != "" {
			return v, issue("请重新检测客户端", "Scan for clients again.")
		}
		for i, item := range p.plans {
			if item.name != "Codex" || item.err != nil {
				continue
			}
			choice, err := d.system.codexPlan(p.models, q.Model != "", q.Model)
			if err != nil {
				return v, err
			}
			p.plans[i] = choice
			return d.preview(p), nil
		}
		return v, issue("未检测到可配置的 Codex", "No configurable Codex installation was found.")
	case "apply":
		if q.Ticket == "" || q.Ticket != p.ticket {
			return v, issue("预览已失效，请重新检测", "This preview has expired. Scan for clients again.")
		}
		d.pending = pendingChange{}
		if p.folder != "" {
			allowed := d.system.allowed()
			if _, err := restoreFiles(p.folder, p.backup, allowed, true, false); err != nil {
				return v, err
			}
			count, err := restoreFiles(p.folder, p.backup, allowed, false, true)
			v.Count = count
			return v, err
		}
		for _, item := range p.plans {
			for _, file := range item.edits {
				if err := file.verify(); err != nil {
					return v, item.failure(err)
				}
			}
		}
		b := batch{root: root}
		err := applyPlans(&b, p.plans)
		v.Count = len(b.index.Entries)
		if v.Count > 0 {
			v.Backup = b.dir
		}
		return v, err
	default:
		return v, issue("不支持此操作", "This operation is not supported")
	}
	return v, nil
}

func (d *desktopSession) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if r.Host != d.address || r.URL.IsAbs() {
		http.NotFound(w, r)
		return
	}
	switch {
	case r.Method == "GET" && r.RequestURI == "/":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, desktopPage)
		return
	case r.Method == "GET" && r.RequestURI == "/app.js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		io.WriteString(w, desktopJS)
		return
	case r.Method != "POST" || r.RequestURI != "/action" || r.Header.Get("Origin") != "http://"+d.address || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Raytone-Session") != d.secret:
		http.NotFound(w, r)
		return
	}
	var q desktopRequest
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil || json.Unmarshal(raw, &q) != nil {
		http.Error(w, "请求无效 / Invalid request", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	select {
	case <-d.done:
		http.NotFound(w, r)
		return
	default:
	}
	v, err := d.handle(q)
	if err != nil {
		v.Error = err.Error()
		v.EnglishError = english.describe(err)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func openDesktop(url string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("/usr/bin/open", url).Run()
	}
	for _, args := range [][]string{{"xdg-open", url}, {"gio", "open", url}} {
		if err := exec.Command(args[0], args[1:]...).Run(); err == nil {
			return nil
		}
	}
	return issue("请在安装了默认浏览器和 xdg-open 或 gio 的 Linux 桌面上运行", "Run on a Linux desktop with a default browser and xdg-open or gio installed")
}

func runDesktop(s system) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	d := &desktopSession{address: listener.Addr().String(), secret: desktopToken(), system: s, done: make(chan struct{}), fetch: (*system).fetchModels}
	server := &http.Server{Handler: d, ReadTimeout: 10 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	stop := make(chan error, 1)
	go func() { stop <- server.Serve(listener) }()
	launch := make(chan error, 1)
	go func() { launch <- openDesktop("http://" + d.address + "/#" + d.secret) }()
	timeout := time.NewTimer(15 * time.Minute)
	defer timeout.Stop()
	for {
		select {
		case err := <-launch:
			if err != nil {
				server.Close()
				return err
			}
			continue
		case err := <-stop:
			return err
		case <-d.done:
		case <-timeout.C:
		}
		return server.Shutdown(context.Background())
	}
}
