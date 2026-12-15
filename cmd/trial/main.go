// Run only from pilot/run.py or pilot/live.py in a fresh, isolated trial directory.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

var magpie = "/srv/raytone-edge-router/trial-v1/magpie"

const model = "mock/edge-test"

type obj = map[string]any

var ctx context.Context
var stage = "init"
var hits, active atomic.Int32
var hold atomic.Bool
var result = obj{}
var admin string

func must(ok bool) {
	if !ok {
		panic("check failed")
	}
}
func cli(args ...string) string {
	stage = "cli " + args[0] + " " + args[1]
	b, err := exec.CommandContext(ctx, magpie, args...).Output()
	must(err == nil)
	return strings.TrimSpace(string(b))
}

func provider(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == "GET" {
		fmt.Fprint(w, `{"object":"list","data":[{"id":"edge-test","object":"model"}]}`)
		return
	}
	var input struct {
		Stream   bool
		Tools    []struct{ Function struct{ Name string } }
		Messages []struct {
			Role    string
			Content json.RawMessage
			CallID  string `json:"tool_call_id"`
		}
	}
	if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(io.LimitReader(r.Body, 100000)).Decode(&input) != nil {
		w.WriteHeader(400)
		return
	}
	id := hits.Add(1)
	head := fmt.Sprintf(`"id":"chatcmpl-edge-%d","model":"edge-test","created":%d`, id, time.Now().Unix())
	const use = `"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}`
	if len(input.Tools) == 1 && input.Tools[0].Function.Name == "edge_status" && !input.Stream {
		toolStep.Store(true)
		fmt.Fprintf(w, `{%s,"object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_edge","type":"function","function":{"name":"edge_status","arguments":"{}"}}]},"finish_reason":"tool_calls"}],%s}`, head, use)
		return
	}
	if input.Stream && len(input.Messages) > 1 {
		last := input.Messages[len(input.Messages)-1]
		if last.Role == "tool" && last.CallID == "call_edge" && string(last.Content) == `"ready"` {
			toolResult.Store(true)
		}
	}
	if !input.Stream {
		fmt.Fprintf(w, `{%s,"object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"edge-ok"},"finish_reason":"stop"}],%s}`, head, use)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	event := "data: {" + head + `,"object":"chat.completion.chunk","choices":`
	fmt.Fprint(w, event, `[{"index":0,"delta":{"role":"assistant","content":"edge-ok"},"finish_reason":null}]}`, "\n\n")
	w.(http.Flusher).Flush()
	if hold.Load() {
		active.Add(1)
		defer active.Add(-1)
		time.Sleep(2400 * time.Millisecond)
	}
	fmt.Fprint(w, event, `[{"index":0,"delta":{},"finish_reason":"stop"}]}`, "\n\n", event, "[],", use, "}\n\ndata: [DONE]\n\n")
}
func file(path string) string { b, err := os.ReadFile(path); must(err == nil); return string(b) }
func number(s string) int     { i, err := strconv.Atoi(s); must(err == nil); return i }
func metrics(pid int) map[string]int {
	p := fmt.Sprintf("/proc/%d/", pid)
	out := map[string]int{}
	for _, line := range strings.Split(file(p+"status")+"\n"+file("/proc/meminfo"), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "VmRSS:", "VmHWM:", "RssAnon:", "RssFile:", "MemAvailable:", "Uid:":
			out[strings.TrimSuffix(f[0], ":")] = number(f[1])
		}
	}
	stat := strings.Fields(file(p + "stat"))
	out["cpu_ticks"] = number(stat[13]) + number(stat[14])
	return out
}
func checkPorts(ports ...int) {
	stage = "listen"
	seen := 0
	for _, proto := range []string{"tcp", "tcp6"} {
		for _, line := range strings.Split(file("/proc/net/"+proto), "\n") {
			f := strings.Fields(line)
			if len(f) < 4 || f[3] != "0A" {
				continue
			}
			for _, p := range ports {
				suffix := fmt.Sprintf(":%04X", p)
				if strings.HasSuffix(f[1], suffix) {
					must(f[1] == "0100007F"+suffix)
					seen++
				}
			}
		}
	}
	must(seen == len(ports))
	var listeners []string
	for _, port := range ports {
		listeners = append(listeners, "127.0.0.1:"+strconv.Itoa(port))
	}
	result["listeners"] = listeners
}
func who(name string) gateway.Identity {
	return gateway.Identity{Address: netip.MustParseAddr("192.0.2.5"), Session: "demo-" + name}
}
func response(r *http.Response, e error) (int, string) {
	must(e == nil)
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	must(err == nil)
	return r.StatusCode, string(b)
}
func unpack(status int, s string) obj {
	var o obj
	must(status == 200 && json.Unmarshal([]byte(s), &o) == nil)
	return o
}
func manage(action string, body any) obj {
	stage = "admin " + action
	return unpack(response(gateway.Manage(ctx, admin, action, body)))
}
func usage(cursor string) obj {
	stage = "usage"
	return unpack(response(gateway.Usage(ctx, admin, cursor)))
}
func account(o obj) obj {
	for _, k := range o["keys"].([]any) {
		v := k.(obj)
		if v["name"] == "W-001" {
			return v
		}
	}
	panic("missing account")
}
func chat(key, name string, stream bool, status int) string {
	stage = "chat " + name
	before := hits.Load()
	code, s := response(gateway.Chat(ctx, key, who(name), model, "hello", stream))
	must(code == status)
	result[name] = code
	if code != 200 {
		must(hits.Load() == before)
		return ""
	}
	must(hits.Load() == before+1 && strings.Contains(s, "edge-ok"))
	if stream {
		must(strings.Contains(s, "[DONE]"))
		s = strings.TrimPrefix(strings.Split(s, "\n")[0], "data: ")
	}
	return unpack(code, s)["id"].(string)
}
func policy() (string, string) {
	stage = "missing admin"
	code, _ := response(gateway.Manage(ctx, "", "", nil))
	must(code == 401)
	result["missing_admin"] = code
	d := manage("add-key", obj{"name": "W-001"})
	key := d["secret"].(string)
	kid := account(d)["id"].(string)
	stage = "ordinary admin"
	code, _ = response(gateway.Manage(ctx, key, "", nil))
	must(code == 403)
	result["ordinary_admin"] = code
	allow := func(m string) { manage("models-key", obj{"key": kid, "models": []string{m}}) }
	limit := func(n int) { manage("limit-key", obj{"key": kid, "limit": obj{"period": "day", "tokens": n}}) }
	allow(model)
	limit(100000)
	manage("concurrency-key", obj{"key": kid, "maxConcurrency": 1, "noQueue": true})
	a := account(manage("", nil))
	must(a["models"].([]any)[0] == model && a["maxConcurrency"] == float64(1) && a["noQueue"] == true)
	stage = "models"
	code, _ = response(gateway.Models(ctx, "", who("none")))
	must(code == 401)
	result["missing_model_key"] = code
	code, _ = response(gateway.Models(ctx, key, who("phone")))
	must(code == 200)
	cursor := usage("now")["next_cursor"].(string)
	ids := map[string]string{"demo-phone": chat(key, "phone", false, 200), "demo-laptop": chat(key, "laptop", true, 200)}
	time.Sleep(time.Second)
	page := usage(cursor)
	seen := map[any]bool{}
	for _, item := range page["rows"].([]any) {
		row := item.(obj)
		original := row["original_ids"].(obj)
		session := original["session_id"].(string)
		must(ids[session] != "" && ids[session] == original["client_response_id"] && row["callerKeyId"] == kid && row["in"] == float64(7) && row["out"] == float64(3) && row["origin"] == "gateway")
		delete(ids, session)
		seen[row["id"]] = true
	}
	must(len(seen) == 2 && len(ids) == 0)
	for _, row := range usage(cursor)["rows"].([]any) {
		delete(seen, row.(obj)["id"])
	}
	must(len(seen) == 0)
	next := usage(page["next_cursor"].(string))
	must(next["rows"] == nil || len(next["rows"].([]any)) == 0)
	result["shared_usage"] = obj{"sessions": 2, "tokens": 20, "cursor_replay": true}
	limit(15)
	chat(key, "over_budget", false, 429)
	limit(100000)
	allow("-")
	chat(key, "model_blocked", false, 403)
	allow(model)
	manage("off-key", obj{"key": kid})
	chat(key, "disabled", false, 401)
	manage("on-key", obj{"key": kid})
	chat(key, "restored", false, 200)
	rotated := manage("rotate-key", obj{"key": kid})["secret"].(string)
	chat(key, "rotated_old", false, 401)
	chat(rotated, "rotated_new", false, 200)
	return rotated, kid
}
func ask(key string, i, size int) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	code, s := response(gateway.Chat(ctx, key, who(strconv.Itoa(i%5)), model, fmt.Sprintf("%08d", i)+strings.Repeat("a", size-8), true))
	return code == 200 && strings.Contains(s, "[DONE]") && strings.Contains(s, "edge-ok") && strings.Contains(s, "total_tokens")
}
func load(pid int, key, kid string) {
	for _, n := range []int{1, 2, 4} {
		manage("concurrency-key", obj{"key": kid, "maxConcurrency": n, "noQueue": true})
		stage = fmt.Sprintf("sse%d", n)
		hold.Store(true)
		done := make(chan bool, 4)
		for i := 0; i < n; i++ {
			go func() { done <- ask(key, i, 65536) }()
		}
		for i := 0; i < 100 && active.Load() != int32(n); i++ {
			time.Sleep(20 * time.Millisecond)
		}
		must(active.Load() == int32(n))
		time.Sleep(150 * time.Millisecond)
		result[stage] = metrics(pid)
		if n == 4 {
			result["runner"] = metrics(os.Getpid())
			result["dns_during"] = exec.CommandContext(ctx, "nslookup", "downloads.openwrt.org", "127.0.0.1").Run() == nil
			result["https_during"] = exec.CommandContext(ctx, "wget", "-T", "6", "-O", "/dev/null", "https://downloads.openwrt.org/releases/25.12.6/targets/mediatek/filogic/sha256sums").Run() == nil
		}
		for i := 0; i < n; i++ {
			must(<-done)
		}
		hold.Store(false)
	}
	stage = "ledger"
	start := time.Now()
	cpu := metrics(pid)["cpu_ticks"]
	for i := 1; i <= 2000; i++ {
		must(ask(key, i, 8192))
		if i == 100 || i == 1000 || i == 2000 {
			result[fmt.Sprintf("after%d", i)] = metrics(pid)
		}
	}
	result["duration_ms"] = time.Since(start).Milliseconds()
	result["magpie_ticks"] = metrics(pid)["cpu_ticks"] - cpu
	time.Sleep(time.Second)
	must(len(usage("start")["rows"].([]any)) == 50)
	result["after_page"] = metrics(pid)
	result["provider_requests"] = hits.Load()
	must(hits.Load() == 2011)
}
func withGateway(test func(int)) {
	stage = "serve"
	proc := exec.CommandContext(ctx, magpie, "serve")
	must(proc.Start() == nil)
	defer func() {
		proc.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { proc.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(4 * time.Second):
			proc.Process.Kill()
			<-done
		}
	}()
	for i := 0; i < 80; i++ {
		r, e := gateway.Models(ctx, "", who("start"))
		if e == nil {
			r.Body.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(time.Second)
	pid := proc.Process.Pid
	test(pid)
}
func serve(first bool) {
	withGateway(func(pid int) { synthetic(pid, first) })
}
func synthetic(pid int, first bool) {
	checkPorts(3425, 18880)
	m := metrics(pid)
	must(m["Uid"] == 65534)
	if first {
		result["startup"] = m
		key, id := policy()
		if os.Getenv("RB_AGENT_TRIAL") == "1" {
			agentTrial(key, id)
			result["gateway_after_agent"] = metrics(pid)
		} else {
			load(pid, key, id)
		}
		return
	}
	stage = "restart"
	// Check the persisted ledger, including any gateway-side rejection records.
	r, e := gateway.Total(ctx, admin)
	total := unpack(response(r, e))["total"]
	result["restart_total"] = total
	must(total.(float64) >= 2011)
	result["restart"] = metrics(pid)
	reconcile(int(total.(float64)))
	result["after_reconcile"] = metrics(pid)
}
func main() {
	defer func() {
		if recover() != nil {
			fmt.Println("stage=" + stage)
			os.Exit(1)
		}
	}()
	must(os.Getuid() == 65534 && os.Getenv("MAGPIE_ADDR") == "127.0.0.1:3425" && os.Getenv("MAGPIE_TRUST_PROXY") == "")
	var cancel context.CancelFunc
	duration := 105 * time.Second
	if os.Getenv("RB_LIVE_TRIAL") == "1" && os.Getenv("RB_WIFI_ACCESS") == "1" {
		duration = 62 * time.Minute
	}
	ctx, cancel = context.WithTimeout(context.Background(), duration)
	defer cancel()
	if os.Getenv("RB_LIVE_TRIAL") == "1" {
		liveTrial()
		json.NewEncoder(os.Stdout).Encode(result)
		return
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:18880")
	must(err == nil)
	defer ln.Close()
	srv := http.Server{Handler: http.HandlerFunc(provider), ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	defer srv.Close()
	cli("provider", "add", "mock", "id=mock", "url=http://127.0.0.1:18880/v1", "key=synthetic-local-only", "models=edge-test")
	setupAdmin()
	serve(true)
	if os.Getenv("RB_AGENT_TRIAL") != "1" {
		serve(false)
	}
	result["status"] = "PASS"
	json.NewEncoder(os.Stdout).Encode(result)
}
func setupAdmin() {
	admin = cli("gateway-key", "add", "edgeadmin")
	var aid string
	for _, line := range strings.Split(cli("gateway-key", "list"), "\n") {
		if strings.Contains(line, "edgeadmin") {
			aid = strings.Fields(line)[0]
		}
	}
	must(aid != "")
	cli("gateway-key", "admin", aid, "local")
	cli("lan", "tunnels", "on")
}

// Match every simulated response ID exactly once. Count rejection rows separately.
func reconcile(total int) {
	stage = "reconcile"
	cursor := "start"
	paid := map[int]bool{}
	rows := map[string]bool{}
	extra := []obj{}
	for pageNo := 0; pageNo < 10; pageNo++ {
		page := unpack(response(gateway.Page(ctx, admin, cursor, 500)))
		for _, raw := range page["rows"].([]any) {
			r := raw.(obj)
			id := r["id"].(string)
			must(!rows[id])
			rows[id] = true
			ids, _ := r["original_ids"].(obj)
			responseID, _ := ids["client_response_id"].(string)
			if strings.HasPrefix(responseID, "chatcmpl-edge-") {
				n := number(strings.TrimPrefix(responseID, "chatcmpl-edge-"))
				must(n > 0 && n <= int(hits.Load()) && !paid[n] && r["in"] == float64(7) && r["out"] == float64(3))
				paid[n] = true
			} else {
				extra = append(extra, obj{"status": r["status"], "session": ids["session_id"], "in": r["in"], "out": r["out"], "origin": r["origin"]})
			}
		}
		if page["has_more"] != true {
			break
		}
		cursor = page["next_cursor"].(string)
	}
	must(len(rows) == total && len(paid) == int(hits.Load()))
	result["reconciled"] = obj{"matched": len(paid), "tokens": 10 * len(paid), "unmatched": extra}
}
