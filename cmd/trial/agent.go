package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sync/atomic"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
)

var toolStep atomic.Bool
var toolResult atomic.Bool

func agentTrial(key, kid string) {
	stage = "agent setup"

	baseline := hits.Load()
	token, digest, err := agentapi.IssueProbeToken()
	must(err == nil)
	binding := agentapi.Binding{Account: "W-001", CredentialVersion: "wa3", Device: "mock-mac"}
	expires := time.Now().Add(35 * time.Second)
	// A fixture only for the pinned Mac over SSH. Never bind the test API to a LAN address.
	api := agentapi.NewProbe(func(_ context.Context, peer netip.Addr, d agentapi.Digest) (agentapi.Station, agentapi.Grant) {
		if !peer.IsLoopback() || d != digest {
			return agentapi.Station{}, agentapi.Grant{}
		}
		return agentapi.Station{Binding: binding, Active: true, Enabled: true, Identity: who("mac-agent"), GatewayKey: key, Models: map[string]bool{model: true}}, agentapi.Grant{Binding: binding, Expires: expires}
	})
	ln, err := net.Listen("tcp4", "127.0.0.1:18881")
	must(err == nil)
	srv := http.Server{Handler: api, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
	defer srv.Close()
	go srv.Serve(ln)
	// Consumed exclusively by the parent's private SSH pipe. Never included in evidence.
	fmt.Println("RB_READY", token)
	stage = "agent waiting for tool result"
	for time.Now().Before(expires) && !toolResult.Load() {
		time.Sleep(100 * time.Millisecond)
	}
	must(toolResult.Load() && toolStep.Load() && hits.Load() == baseline+2)
	stage = "agent ledger"
	// Wait for the two Agent requests and the preceding policy smoke test
	// (four completions and one budget rejection) to reach the usage feed.
	var rows []any
	for i := 0; i < 24; i++ {
		time.Sleep(500 * time.Millisecond)
		rows, _ = usage("start")["rows"].([]any)
		if len(rows) >= int(baseline)+3 {
			break
		}
	}
	stage = fmt.Sprintf("agent ledger %d total rows", len(rows))
	ids := map[string]bool{}
	for _, raw := range rows {
		row := raw.(obj)
		orig := row["original_ids"].(obj)
		id, _ := orig["client_response_id"].(string)
		if id != fmt.Sprintf("chatcmpl-edge-%d", baseline+1) && id != fmt.Sprintf("chatcmpl-edge-%d", baseline+2) {
			must(orig["session_id"] != "demo-mac-agent")
			continue
		}
		stage = fmt.Sprintf("agent ledger key=%t session=%t input=%v output=%v", row["callerKeyId"] == kid, orig["session_id"] == "demo-mac-agent", row["in"], row["out"])
		must(id != "" && !ids[id] && orig["session_id"] == "demo-mac-agent" && row["callerKeyId"] == kid && row["in"] == float64(7) && row["out"] == float64(3))
		ids[id] = true
	}
	stage = fmt.Sprintf("matched %d agent usage rows of %d, base=%d", len(ids), len(rows), baseline)
	must(len(ids) == 2)
	result["agent"] = obj{"listener": ln.Addr().String(), "binding": "synthetic", "provider": "mock", "requests": hits.Load() - baseline, "tool_call": toolStep.Load(), "tool_result": toolResult.Load(), "ledger_rows": len(ids), "tokens": 20, "session_match": true, "account_match": true, "runner": metrics(os.Getpid())}
}
