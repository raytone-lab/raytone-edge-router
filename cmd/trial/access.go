package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
	"github.com/raytone-lab/raytone-edge-router/internal/wireless"
)

const localIP = "192.168.8.1"

func wifiAccess(input *json.Decoder, gatewayKey, kid string, models []string) {
	stage = "wireless client"
	var peer wireless.Peer
	must(input.Decode(&peer) == nil)
	ap := peer.AccessPoint(ctx, peer.IP)
	must(ap != "")
	ttl := time.Now().Add(time.Hour)
	device, digest, e := agentapi.IssueProbeToken()
	must(e == nil)
	session, _, e := agentapi.IssueProbeToken()
	must(e == nil)
	binding := agentapi.Binding{Account: "W-001", CredentialVersion: "single-station-trial", Device: session}
	grant := agentapi.Grant{Binding: binding, Expires: ttl}
	allowed := map[string]bool{}
	for _, model := range models {
		allowed[model] = true
	}
	api := agentapi.NewProbe(func(c context.Context, remote netip.Addr, d agentapi.Digest) (agentapi.Station, agentapi.Grant) {
		if d != digest {
			return agentapi.Station{}, agentapi.Grant{}
		}
		if peer.AccessPoint(c, remote) == "" {
			return agentapi.Station{}, grant
		}
		return agentapi.Station{Binding: binding, Active: true, Enabled: true, GatewayKey: gatewayKey, Identity: gateway.Identity{Address: remote, Session: session}, Models: allowed}, grant
	})
	stage = "wireless HTTP"
	ln, e := net.Listen("tcp4", localIP+":18883")
	must(e == nil)
	srv := http.Server{Handler: api, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 130 * time.Second, IdleTimeout: 20 * time.Second, MaxHeaderBytes: 8192, ErrorLog: log.New(io.Discard, "", 0)}
	defer srv.Close()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	// Only the local router backend can read this line from its private pipe.
	must(json.NewEncoder(os.Stdout).Encode(obj{"token": device, "expires": ttl.Unix(), "ap": ap, "models": models}) == nil)
	device = ""
	stop := make(chan struct{})
	go func() { var end string; input.Decode(&end); close(stop) }()
	select {
	case <-stop:
	case <-time.After(time.Until(ttl)):
	case <-ctx.Done():
	case <-done:
		panic("serve")
	}
	srv.Close()
	totals := obj{"requests": 0, "matched": 0, "tokens": 0}
	for _, entry := range usage("start")["rows"].([]any) {
		row := entry.(obj)
		totals["requests"] = totals["requests"].(int) + 1
		ids, _ := row["original_ids"].(obj)
		if ids["session_id"] == session && row["callerKeyId"] == kid {
			totals["matched"] = totals["matched"].(int) + 1
			for _, k := range []string{"in", "out"} {
				n, _ := row[k].(float64)
				totals["tokens"] = totals["tokens"].(int) + int(n)
			}
		}
	}
	result["wifi"] = totals
}
