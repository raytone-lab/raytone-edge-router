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
		return nil, errors.New("模型列表响应无效或过大")
	}
	models := &modelList{Details: make(map[string]modelinfo.Capabilities)}
	for _, item := range result.Data {
		if _, found := models.Details[item.ID]; modelID.MatchString(item.ID) && !found {
			models.Details[item.ID] = item.Capabilities()
			models.IDs = append(models.IDs, item.ID)
		}
	}
	if len(models.IDs) == 0 {
		return nil, errors.New("账号没有可安全配置的模型")
	}
	return models, nil
}

func (s *system) fetchModels(key string) ([]string, error) {
	conn, err := net.DialTimeout("tcp4", host, 5*time.Second)
	if err != nil {
		return nil, errors.New("无法连接路由器，请确认已连接 Wi-Fi")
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
		return nil, errors.New("无法发送模型列表请求")
	}
	res, err := http.ReadResponse(bufio.NewReader(io.LimitReader(conn, maxResponse+32768)), req)
	if err != nil {
		return nil, errors.New("路由器响应无效或连接超时")
	}
	switch res.StatusCode {
	case 200:
		return readModels(res.Body)
	case 401:
		return nil, errors.New("Wi-Fi 密码未通过校验，请重新输入个人密码")
	case 403:
		return nil, errors.New("当前设备或账号没有模型访问权限，请检查 Wi-Fi 连接")
	case 429:
		return nil, errors.New("服务繁忙，请稍后重试")
	default:
		return nil, fmt.Errorf("无法获取模型列表（HTTP %d）", res.StatusCode)
	}
}

func password() (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errors.New("请在交互式终端中运行，以便隐藏输入 Wi-Fi 密码")
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", errors.New("无法隐藏输入，请换用系统终端")
	}
	defer fmt.Println()
	defer term.Restore(fd, state)
	fmt.Print("请输入个人 Wi-Fi 密码（输入已隐藏） ")
	in := bufio.NewReader(os.Stdin)
	var key []rune
	for {
		r, _, err := in.ReadRune()
		if err != nil || r == 3 || r == 4 {
			return "", errors.New("已取消密码输入")
		}
		switch r {
		case '\n', '\r':
			if len(key) == 0 || len(key) > 512 {
				return "", errors.New("密码长度无效")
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

func configure(b *batch, plans []plan, in *bufio.Reader, out io.Writer) error {
	var count int
	for _, p := range plans {
		if p.err != nil {
			fmt.Fprintln(out, "跳过", p.name, p.err)
			continue
		}
		fmt.Fprintln(out, p.name, p.hint)
		for _, e := range p.edits {
			if e.changed() {
				count++
				fmt.Fprintln(out, "  将写入", e.path)
			}
		}
	}
	if count == 0 {
		fmt.Fprintln(out, "没有需要写入的更改。")
		return nil
	}
	fmt.Fprintf(out, "确认写入以上 %d 个文件？个人密码将以明文保存在本机配置中。[y/N] ", count)
	answer, err := in.ReadString('\n')
	answer = strings.ToLower(strings.TrimSpace(answer))
	if err != nil || answer != "y" && answer != "yes" && answer != "是" {
		fmt.Fprintln(out, "已取消，未写入文件。")
		return nil
	}
	err = applyPlans(b, plans)
	if n := len(b.index.Entries); n > 0 {
		fmt.Fprintln(out, "已写入", n, "个文件。请重启客户端或使用上方专用启动器。")
		fmt.Fprintln(out, "备份目录", b.dir)
		fmt.Fprintln(out, "恢复命令", restoreCommand(b.dir))
	}
	return err
}

func applyPlans(b *batch, plans []plan) error {
	var failures []error
	keyReady := false
	for _, p := range plans {
		if p.err != nil || p.needsKey && !keyReady {
			continue
		}
		for _, e := range p.edits {
			if err := b.apply(e); err != nil {
				failures = append(failures, fmt.Errorf("%s %w", p.name, err))
				break
			}
		}
		if p.providesKey {
			keyReady = len(failures) == 0
		}
	}
	return errors.Join(failures...)
}

func run(args []string, in *bufio.Reader) error {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return errors.New("无法定位个人目录")
	}
	s := systemFor(home, runtime.GOOS, os.Getenv)
	b := batch{root: filepath.Join(s.root, "backups")}
	if len(args) == 2 && args[0] == "--restore" {
		count, err := restore(b.root, args[1], s.allowed())
		fmt.Println("已恢复", count, "个文件。")
		return err
	}
	if (len(args) == 1 || len(args) == 2) && args[0] == "--codex-default" {
		preferred := ""
		if len(args) == 2 {
			preferred = args[1]
		}
		return s.setCodexDefault(&b, in, preferred)
	}
	if runtime.GOOS != "windows" && len(args) == 0 {
		return runDesktop(s)
	}
	if len(args) == 1 && args[0] == "--cli" {
		args = nil
	}
	if len(args) != 0 {
		return errors.New("支持直接运行、--cli、--codex-default 或 --restore 备份目录")
	}
	fmt.Println("Raytone 一键配置模型客户端")
	fmt.Println("请仅在可信 Wi-Fi 下运行。将通过局域网 HTTP 向", host, "校验密码。")
	key, err := password()
	if err != nil {
		return err
	}
	models, err := s.fetchModels(key)
	if err != nil {
		return err
	}
	fmt.Println("可用模型", strings.Join(models, "、"))
	s.detect(os.Getenv("PATH"))
	plans := s.plans(models, key)
	if len(plans) == 0 {
		fmt.Println("未检测到支持的客户端，请安装并启动客户端后重试。")
		return nil
	}
	s.offerCodexDefault(plans, models, in, os.Stdout)
	return configure(&b, plans, in, os.Stdout)
}

func main() {
	in := bufio.NewReader(os.Stdin)
	err := run(os.Args[1:], in)
	if err != nil {
		fmt.Println("配置工具提示", err)
	}
	if runtime.GOOS == "windows" && term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Print("按 Enter 键退出")
		in.ReadString('\n')
	}
	if err != nil {
		os.Exit(1)
	}
}
