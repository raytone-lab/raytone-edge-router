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
	"strings"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

// This path never starts the mock, pressure tests, or automatic client retries.
const liveDir = "/tmp/rb-live-v1"

func liveTrial() {
	stage = "live init"
	exe, err := os.Executable()
	must(err == nil && exe == liveDir+"/trial" && os.Getenv("XDG_CONFIG_HOME") == liveDir+"/state/config")
	magpie = liveDir + "/magpie"
	input := json.NewDecoder(io.LimitReader(os.Stdin, 16384))
	var selected map[string]gateway.Selection
	must(input.Decode(&selected) == nil)
	setupAdmin()
	withGateway(func(pid int) {
		checkPorts(3425)
		models, err := gateway.SyncProviders(ctx, admin, selected)
		if err != nil {
			stage = err.Error()
			panic("sync")
		}
		result["provider_readback"] = models
		m := metrics(pid)
		must(m["Uid"] == 65534)
		result["startup"] = m
		d := manage("add-key", obj{"name": "W-001"})
		key, kid := d["secret"].(string), account(d)["id"].(string)
		manage("models-key", obj{"key": kid, "models": models})
		manage("concurrency-key", obj{"key": kid, "maxConcurrency": 1, "noQueue": true})
		manage("limit-key", obj{"key": kid, "limit": obj{"period": "day", "tokens": 4096}})
		if os.Getenv("RB_WIFI_ACCESS") == "1" {
			wifiAccess(input, key, kid, models)
			result["after_requests"] = metrics(pid)
			return
		}
		cursor := usage("now")["next_cursor"].(string)
		ids := liveAgent(input, key, models)
		result["after_requests"] = metrics(pid)
		liveLedger(cursor, kid, ids, models)
		result["after_ledger"] = metrics(pid)
		result["runner"] = metrics(os.Getpid())
	})
}

// The synthetic binding is reachable only through a pinned SSH tunnel. The Mac
// sends the response IDs back privately, so they need not appear in evidence.
func liveAgent(input *json.Decoder, key string, models []string) map[string]string {
	stage = "live agent"
	token, digest, err := agentapi.IssueProbeToken()
	must(err == nil)
	binding := agentapi.Binding{Account: "W-001", CredentialVersion: "live-test", Device: "synthetic-mac"}
	allowed := map[string]bool{}
	for _, m := range models {
		allowed[m] = true
	}
	expires := time.Now().Add(65 * time.Second)
	api := agentapi.NewProbe(func(_ context.Context, peer netip.Addr, d agentapi.Digest) (agentapi.Station, agentapi.Grant) {
		if !peer.IsLoopback() || d != digest {
			return agentapi.Station{}, agentapi.Grant{}
		}
		return agentapi.Station{Binding: binding, Active: true, Enabled: true, Identity: who("live-mac"), GatewayKey: key, Models: allowed}, agentapi.Grant{Binding: binding, Expires: expires}
	})
	ln, err := net.Listen("tcp4", "127.0.0.1:18881")
	must(err == nil)
	srv := http.Server{Handler: api, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	defer srv.Close()
	go srv.Serve(ln)
	checkPorts(3425, 18881)
	fmt.Println("RB_READY", token)
	stage = "client results"
	done := make(chan map[string]string, 1)
	go func() {
		var ids map[string]string
		if input.Decode(&ids) != nil {
			ids = nil
		}
		done <- ids
	}()
	select {
	case ids := <-done:
		must(ids != nil)
		for m := range ids {
			must(allowed[m])
		}
		return ids
	case <-time.After(time.Until(expires)):
		panic("agent expired")
	case <-ctx.Done():
		panic("trial expired")
	}
}

func liveLedger(cursor, kid string, ids map[string]string, models []string) {
	var rows []any
	deadline := time.Now().Add(15 * time.Second)
	for {
		rows, _ = usage(cursor)["rows"].([]any)
		if len(rows) >= len(ids) || time.Now().After(deadline) {
			break
		}
		time.Sleep(400 * time.Millisecond)
	}
	records := []obj{}
	for _, raw := range rows {
		row := raw.(obj)
		orig, _ := row["original_ids"].(obj)
		rid, _ := orig["client_response_id"].(string)
		entry := obj{"account_match": row["callerKeyId"] == kid, "session_match": orig["session_id"] == "demo-live-mac", "gateway": row["origin"] == "gateway"}
		for _, full := range models {
			provider, model, _ := strings.Cut(full, "/")
			if rid != "" && ids[full] == rid {
				entry["matched"] = full
				delete(ids, full)
			}
			if row["model"] == model || row["model"] == full {
				entry["model"] = model
			}
			if row["provider"] == provider || row["providerId"] == provider {
				entry["provider"] = provider
			}
		}
		for _, k := range []string{"in", "out", "cacheRead", "cacheWrite", "cache_read", "cache_write", "reasoning", "status"} {
			if n, ok := row[k].(float64); ok {
				entry[k] = n
			}
		}
		records = append(records, entry)
	}
	result["ledger"] = records
	result["unmatched"] = len(ids)
}
