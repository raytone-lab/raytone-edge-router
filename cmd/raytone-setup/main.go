package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/raytone-lab/raytone-edge-router/internal/modelinfo"
)

const maxResponse = 512 << 10

var modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/@+-]{0,127}$`)

type modelList struct {
	IDs     []string
	Details map[string]modelinfo.Capabilities
}

func readModels(r io.Reader) (*modelList, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxResponse+1))
	var result struct{ Data []modelinfo.Source }
	if err != nil || len(body) > maxResponse || json.Unmarshal(body, &result) != nil {
		return nil, issue("模型列表响应无效或过大", "Model list response is invalid or too large")
	}
	models := &modelList{Details: make(map[string]modelinfo.Capabilities)}
	for _, item := range result.Data {
		if _, found := models.Details[item.ID]; modelID.MatchString(item.ID) && !found {
			models.Details[item.ID] = item.Capabilities()
			models.IDs = append(models.IDs, item.ID)
		}
	}
	if len(models.IDs) == 0 {
		return nil, issue("账号没有可安全配置的模型", "No models can be safely configured for this account")
	}
	return models, nil
}

func (s *system) fetchModels(key string) ([]string, error) {
	conn, err := net.DialTimeout("tcp4", host, 5*time.Second)
	if err != nil {
		return nil, issue("无法连接路由器，请确认已连接 Wi-Fi", "Could not connect to the router. Check your Wi-Fi connection.")
	}
	defer conn.Close()
	list, err := requestModels(conn, key)
	if err != nil {
		return nil, err
	}
	s.details = list.Details
	return list.IDs, nil
}

func requestModels(conn net.Conn, key string) (*modelList, error) {
	req, err := http.NewRequest("GET", baseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Close = true
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "identity")
	if conn.SetDeadline(time.Now().Add(10*time.Second)) != nil || req.Write(conn) != nil {
		return nil, issue("无法发送模型列表请求", "Unable to send model list request")
	}
	res, err := http.ReadResponse(bufio.NewReader(io.LimitReader(conn, maxResponse+32768)), req)
	if err != nil {
		return nil, issue("路由器响应无效或连接超时", "Invalid router response or connection timed out")
	}
	switch res.StatusCode {
	case 200:
		return readModels(res.Body)
	case 401:
		return nil, issue("Wi-Fi 密码未通过校验，请重新输入个人密码", "Incorrect Wi-Fi password. Enter your personal password again.")
	case 403:
		return nil, issue("当前设备或账号没有模型访问权限，请检查 Wi-Fi 连接", "This device or account has no model access. Check your Wi-Fi connection.")
	case 429:
		return nil, issue("服务繁忙，请稍后重试", "The service is busy. Try again later.")
	default:
		return nil, issue(fmt.Sprintf("无法获取模型列表（HTTP %d）", res.StatusCode), fmt.Sprintf("Unable to fetch model list (HTTP %d)", res.StatusCode))
	}
}

func (lang language) password() (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", issue("请在交互式终端中运行，以便隐藏输入 Wi-Fi 密码", "Run in an interactive terminal so the Wi-Fi password can be hidden")
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", issue("无法隐藏输入，请换用系统终端", "Could not hide input. Use the system terminal.")
	}
	defer fmt.Println()
	defer term.Restore(fd, state)
	fmt.Print(lang.text("请输入个人 Wi-Fi 密码（输入已隐藏） ", "Enter your personal Wi-Fi password (input hidden) "))
	in := bufio.NewReader(os.Stdin)
	var key []rune
	for {
		r, _, err := in.ReadRune()
		if err != nil || r == 3 || r == 4 {
			return "", issue("已取消密码输入", "Password entry cancelled")
		}
		switch r {
		case '\n', '\r':
			if len(key) == 0 || len(key) > 512 {
				return "", issue("密码长度无效", "Invalid password length")
			}
			return string(key), nil
		case '\b', 127:
			if len(key) > 0 {
				key = key[:len(key)-1]
			}
		default:
			if r >= 32 && len(key) <= 512 {
				key = append(key, r)
			}
		}
	}
}

func restoreCommand(dir string) string {
	exe, _ := os.Executable()
	if runtime.GOOS == "windows" {
		quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
		return "& " + quote(exe) + " --restore " + quote(dir)
	}
	return shellQuote(exe) + " --restore " + shellQuote(dir)
}

func (lang language) configure(b *batch, plans []plan, in *bufio.Reader, out io.Writer) error {
	if err := checkCodexChoice(plans); err != nil {
		return err
	}
	var count int
	for _, p := range plans {
		if p.err != nil {
			fmt.Fprintln(out, lang.text("跳过", "Skipped"), p.label(lang), lang.describe(p.err))
			continue
		}
		fmt.Fprintln(out, p.label(lang), lang.text(p.hint, p.englishHint))
		for _, e := range p.edits {
			if e.changed() {
				count++
				fmt.Fprintln(out, lang.text("  将写入", "  Will write"), e.path)
			}
		}
	}
	if count == 0 {
		fmt.Fprintln(out, lang.text("没有需要写入的更改。", "No changes are needed."))
		return nil
	}
	fmt.Fprintf(out, lang.text("确认写入以上 %s？个人密码将以明文保存在本机配置中。[y/N] ", "Write %s? Your Wi-Fi password will be stored in plain text on this computer. [y/N] "), lang.files(count))
	answer, err := in.ReadString('\n')
	answer = strings.ToLower(strings.TrimSpace(answer))
	if err != nil || answer != "y" && answer != "yes" && answer != "是" {
		fmt.Fprintln(out, lang.text("已取消，未写入文件。", "Cancelled. No files were written."))
		return nil
	}
	_, n, err := executePlans(b, plans)
	if n > 0 {
		fmt.Fprintf(out, lang.text("已写入 %s。请重启客户端或使用上方专用启动器。\n", "Wrote %s. Restart your clients or use the dedicated launchers above.\n"), lang.files(n))
		fmt.Fprintln(out, lang.text("备份目录", "Backup directory"), b.dir)
		fmt.Fprintln(out, lang.text("恢复命令", "Restore command"), restoreCommand(b.dir))
	}
	return err
}

type planOutcome struct {
	plan   plan
	status string
	paths  []string
	reason error
}

func checkCodexChoice(plans []plan) error {
	for _, p := range plans {
		if p.codex != nil && p.codex.Required {
			return issue("原默认模型已不可用，请指定替代模型", "The original default model is unavailable. Specify a replacement model.")
		}
	}
	return nil
}

func fileIssue(path string, err error) error {
	return issue(path+"："+err.Error(), path+": "+english.describe(err))
}

func executePlans(b *batch, plans []plan) ([]planOutcome, int, error) {
	if err := checkCodexChoice(plans); err != nil {
		return nil, 0, err
	}
	var outcomes []planOutcome
	var failures []error
	keyReady := false
	written := 0
	for _, p := range plans {
		out := planOutcome{plan: p, status: "无需修改"}
		if p.err != nil {
			out.status = "已跳过"
			out.reason = p.err
			outcomes = append(outcomes, out)
			continue
		}
		if p.needsKey && !keyReady {
			out.status = "已跳过"
			out.reason = issue("启动器共享凭据未保存，未写入", "Launcher credentials were not saved; nothing was written")
			outcomes = append(outcomes, out)
			continue
		}
		if len(p.edits) == 0 {
			if p.providesKey {
				keyReady = true
				out.status = "无需修改"
			} else {
				out.status = "手动配置"
			}
			outcomes = append(outcomes, out)
			continue
		}
		var failure error
		for _, e := range p.edits {
			changed := e.changed()
			if err := b.apply(e); err != nil {
				fileErr := fileIssue(e.path, err)
				failure = p.failure(fileErr)
				break
			}
			if changed {
				written++
				out.paths = append(out.paths, e.path)
			}
		}
		if failure != nil {
			out.status = "失败"
			out.reason = failure
			failures = append(failures, failure)
		} else if len(out.paths) > 0 {
			out.status = "已写入"
		}
		if p.providesKey {
			keyReady = failure == nil
		}
		outcomes = append(outcomes, out)
	}
	return outcomes, written, errors.Join(failures...)
}

func applyPlans(b *batch, plans []plan) error {
	_, _, err := executePlans(b, plans)
	return err
}

func (lang language) run(args []string, in *bufio.Reader) error {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return issue("无法定位个人目录", "Unable to locate home directory")
	}
	s := systemFor(home, runtime.GOOS, os.Getenv)
	b := batch{root: filepath.Join(s.root, "backups")}
	if len(args) == 2 && args[0] == "--restore" {
		count, err := restore(b.root, args[1], s.allowed())
		fmt.Fprintf(os.Stdout, lang.text("已恢复 %s。\n", "Restored %s.\n"), lang.files(count))
		return err
	}
	if (len(args) == 1 || len(args) == 2) && args[0] == "--codex-default" {
		preferred := ""
		if len(args) == 2 {
			preferred = args[1]
		}
		return s.setCodexDefault(lang, &b, in, preferred)
	}
	if runtime.GOOS != "windows" && len(args) == 0 {
		return runDesktop(s)
	}
	if len(args) == 1 && args[0] == "--cli" {
		args = nil
	}
	if len(args) != 0 {
		return issue("支持直接运行、--cli、--codex-default 或 --restore 备份目录", "Run without arguments or use --cli, --codex-default or --restore BACKUP_DIR.")
	}
	fmt.Println(lang.text("Raytone 一键配置模型客户端", "Raytone model client setup"))
	fmt.Printf(lang.text("请仅在可信 Wi-Fi 下运行。将通过局域网 HTTP 向 %s 校验密码。\n", "Use only on trusted Wi-Fi. Your password will be verified over HTTP at %s on your local network.\n"), host)
	key, err := lang.password()
	if err != nil {
		return err
	}
	models, err := s.fetchModels(key)
	if err != nil {
		return err
	}
	fmt.Println(lang.text("可用模型", "Available models"), strings.Join(models, lang.text("、", ", ")))
	s.detect(os.Getenv("PATH"))
	plans := s.plans(models, key)
	if len(plans) == 0 {
		fmt.Println(lang.text("未检测到支持的客户端，请安装并启动客户端后重试。", "No supported clients found. Install and launch a client, then try again."))
		return nil
	}
	s.offerCodexDefault(lang, plans, models, in, os.Stdout)
	return lang.configure(&b, plans, in, os.Stdout)
}

func main() {
	in := bufio.NewReader(os.Stdin)
	lang := terminalLanguage(os.Getenv, systemLanguages)
	err := lang.run(os.Args[1:], in)
	if err != nil {
		fmt.Println(lang.text("配置工具提示", "Setup error"), lang.describe(err))
	}
	if runtime.GOOS == "windows" && term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Print(lang.text("按 Enter 键退出", "Press Enter to exit"))
		in.ReadString('\n')
	}
	if err != nil {
		os.Exit(1)
	}
}
