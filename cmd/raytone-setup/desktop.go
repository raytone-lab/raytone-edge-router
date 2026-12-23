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
	Name, Hint, Status    string
	EnglishName           string `json:",omitempty"`
	EnglishHint           string `json:",omitempty"`
	Reason, EnglishReason string `json:",omitempty"`
	Paths                 []string
}

type backupChoice struct {
	Name                    string
	Clients, EnglishClients []string
}

type desktopView struct {
	Models, Backups       []string
	BackupChoices         []backupChoice `json:",omitempty"`
	Clients, Results      []clientPreview
	Ticket, Error, Backup string
	EnglishError          string `json:",omitempty"`
	Count                 int
	Codex                 bool
	CodexDefault          *codexChoice `json:",omitempty"`
}

type pendingChange struct {
	ticket string
	plans  []plan
	models []string
	folder string
	backup manifest
	absent map[string]bool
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

func previewClient(p plan) clientPreview {
	client := clientPreview{Name: p.name, Hint: p.hint, EnglishHint: p.englishHint, Status: "无需修改"}
	if p.providesKey {
		client.Name = "专用启动器的密码文件"
		client.EnglishName = "Launcher credential file"
	}
	switch {
	case p.err != nil:
		client.Status = "已跳过"
		client.Hint, client.EnglishHint = p.err.Error(), english.describe(p.err)
	case len(p.edits) == 0:
		client.Status = "手动配置"
	default:
		for _, file := range p.edits {
			if file.changed() {
				client.Paths = append(client.Paths, file.path)
			}
		}
		if len(client.Paths) > 0 {
			client.Status = "待写入"
		}
		if p.codex != nil && p.codex.Required {
			client.Status = "需选择"
		}
	}
	return client
}

func outcomeClients(outcomes []planOutcome) []clientPreview {
	clients := make([]clientPreview, 0, len(outcomes))
	for _, outcome := range outcomes {
		client := previewClient(outcome.plan)
		client.Status = outcome.status
		client.Paths = outcome.paths
		if outcome.reason != nil && (outcome.status == "失败" || outcome.plan.err == nil) {
			client.Reason = outcome.reason.Error()
			client.EnglishReason = english.describe(outcome.reason)
		}
		clients = append(clients, client)
	}
	return clients
}

func preflightClients(plans []plan, failed int, reason error) []clientPreview {
	clients := make([]clientPreview, 0, len(plans))
	skip := issue("未执行：其他文件在预览后发生变化", "Not applied because another file changed after preview")
	for i, p := range plans {
		client := previewClient(p)
		switch {
		case i == failed:
			client.Status = "失败"
			client.Paths = nil
			client.Reason = reason.Error()
			client.EnglishReason = english.describe(reason)
		case client.Status == "待写入":
			client.Status = "已跳过"
			client.Paths = nil
			client.Reason = skip.Error()
			client.EnglishReason = english.describe(skip)
		}
		clients = append(clients, client)
	}
	return clients
}

func restoreResultClients(outcomes []restoreOutcome) []clientPreview {
	clients := make([]clientPreview, 0, len(outcomes))
	for i := len(outcomes) - 1; i >= 0; i-- {
		outcome := outcomes[i]
		client := clientPreview{Name: filepath.Base(outcome.path), Hint: outcome.path, Status: outcome.status}
		if outcome.reason != nil {
			client.Reason = outcome.reason.Error()
			client.EnglishReason = english.describe(outcome.reason)
		}
		clients = append(clients, client)
	}
	return clients
}

func (d *desktopSession) preview(p pendingChange) desktopView {
	v := desktopView{Models: p.models}
	for _, item := range p.plans {
		client := previewClient(item)
		if item.name == "Codex" && item.err == nil && len(item.edits) > 0 {
			v.Codex = true
			if item.codex != nil {
				v.CodexDefault = item.codex
			}
		}
		v.Count += len(client.Paths)
		v.Clients = append(v.Clients, client)
	}
	p.ticket = desktopToken()
	d.pending = p
	v.Ticket = p.ticket
	return v
}

func (s system) pathOwners() map[string][2]string {
	owners := map[string][2]string{}
	for _, item := range []struct{ id, zh, en string }{
		{"opencode", "OpenCode", "OpenCode"},
		{"openclaw", "OpenClaw", "OpenClaw"},
		{"pi", "Pi", "Pi"},
		{"omp", "OMP", "OMP"},
		{"continue", "Continue", "Continue"},
		{"crush", "Crush", "Crush"},
		{"codex", "Codex", "Codex"},
		{"codexCatalog", "Codex", "Codex"},
		{"codexBase", "Codex", "Codex"},
		{"codexOriginal", "Codex", "Codex"},
		{"codexSnapshot", "Codex", "Codex"},
		{"claude", "Claude Code", "Claude Code"},
		{"key", "专用启动器的密码文件", "Launcher credential file"},
	} {
		for _, path := range s.targets[item.id] {
			owners[path] = [2]string{item.zh, item.en}
		}
	}
	for _, item := range []struct{ id, zh, en string }{
		{"codex", "Codex", "Codex"},
		{"claude", "Claude Code", "Claude Code"},
		{"aider", "Aider", "Aider"},
		{"qwen", "Qwen Code", "Qwen Code"},
		{"hermes", "Hermes Agent", "Hermes Agent"},
		{"goose", "Goose", "Goose"},
	} {
		owners[s.launcher(item.id)] = [2]string{item.zh, item.en}
	}
	return owners
}

func (s system) backupClients(m manifest) ([]string, []string) {
	owners := s.pathOwners()
	var zh, en []string
	seen := map[string]bool{}
	for _, item := range m.Entries {
		pair, ok := owners[item.Path]
		if !ok {
			continue
		}
		key := pair[0] + "\x00" + pair[1]
		if seen[key] {
			continue
		}
		seen[key] = true
		zh = append(zh, pair[0])
		en = append(en, pair[1])
	}
	return zh, en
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
				choice := backupChoice{Name: dir.Name()}
				if _, m, readErr := readBackup(root, filepath.Join(root, dir.Name())); readErr == nil {
					choice.Clients, choice.EnglishClients = d.system.backupClients(m)
				}
				v.BackupChoices = append(v.BackupChoices, choice)
			}
		}
		slices.Reverse(v.Backups)
		slices.Reverse(v.BackupChoices)
	case "restore":
		d.pending = pendingChange{}
		if !backupName.MatchString(q.Backup) {
			return v, issue("请选择本机备份", "Please choose a local backup")
		}
		dir, m, err := readBackup(root, filepath.Join(root, q.Backup))
		if err != nil {
			return v, err
		}
		outcomes, count, err := restoreFilesOutcomes(dir, m, d.system.allowed(), true, false)
		v.Clients = restoreResultClients(outcomes)
		if err != nil {
			return v, err
		}
		absent := make(map[string]bool)
		for _, out := range outcomes {
			if out.status == "无需修改" {
				absent[out.path] = true
			}
		}
		v.Count = count
		v.Ticket = desktopToken()
		d.pending = pendingChange{ticket: v.Ticket, folder: dir, backup: m, absent: absent}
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
			checks, _, err := restoreFilesOutcomes(p.folder, p.backup, allowed, true, false)
			for i, out := range checks {
				if p.absent[out.path] && out.status == "移除新增文件" {
					err = issue("预览后文件重新出现，请重新检查备份", "A file reappeared after preview. Review the backup again.")
					checks[i].status, checks[i].reason = "失败", err
				}
			}
			if err != nil {
				for i, out := range checks {
					if out.status == "恢复原文件" || out.status == "移除新增文件" {
						checks[i].status = "已跳过"
						checks[i].reason = issue("本批次校验失败，未执行恢复", "Restore was cancelled because batch validation failed")
					}
				}
				v.Results = restoreResultClients(checks)
				return v, err
			}
			outcomes, count, err := restoreFilesOutcomes(p.folder, p.backup, allowed, false, true)
			v.Count = count
			v.Results = restoreResultClients(outcomes)
			return v, err
		}
		if err := checkCodexChoice(p.plans); err != nil {
			return v, err
		}
		for i, item := range p.plans {
			if item.err != nil {
				continue
			}
			for _, file := range item.edits {
				if err := file.verify(); err != nil {
					fileErr := fileIssue(file.path, err)
					v.Results = preflightClients(p.plans, i, fileErr)
					return v, item.failure(fileErr)
				}
			}
		}
		b := batch{root: root}
		outcomes, written, err := executePlans(&b, p.plans)
		v.Results = outcomeClients(outcomes)
		v.Count = written
		if b.dir != "" {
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
