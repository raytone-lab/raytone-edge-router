package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
	"github.com/raytone-lab/raytone-edge-router/internal/wireless"
)

const root = "/srv/raytone-edge-router/edge/work/"
const socket = root + "control.sock"
const lanAddress = "192.168.8.1:18885"

func (b *service) dispatch(c command) (any, error) {
	timeout := 10 * time.Second
	if c.Action == "fetch-models" {
		timeout = 100 * time.Second
	} else if c.Action == "providers" {
		timeout = 35 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if c.Action == "fetch-models" {
		return b.fetchModels(ctx, c.Provider)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	switch c.Action {
	case "windows-302-once":
		// Only the local control socket exposes this experiment. Resolve an
		// existing session; never accept a target address or URL from callers.
		if c.Session == "" {
			b.nextWindows = nil
			return object{"armed": false}, nil
		}
		var account, device string
		var version int
		err := b.db.QueryRowContext(ctx, `SELECT account,version,device FROM sessions WHERE id=? AND (ended IS NULL OR ended >= unixepoch()-86400)`, c.Session).Scan(&account, &version, &device)
		a := b.account(account)
		if err != nil || a == nil || a.Version != version || device == "" || !b.canWelcome(a.KeyID) {
			return nil, errors.New("invalid")
		}
		b.nextWindows = &windowsTrial{device, a.KeyID, time.Now().Add(10 * time.Minute)}
		return object{"armed": true}, nil
	case "welcome-diagnostics":
		return object{"events": slices.Clone(b.welcomeEvents)}, nil
	case "snapshot":
		r, _, e := b.collect(nil)
		for _, ap := range r.AP {
			for i := range ap.Devices {
				d := &ap.Devices[i]
				d.AdminMAC = d.MAC
			}
		}
		r.Setup = &setupSummary{Accounts: len(b.Owners), Providers: len(b.Providers)}
		return r, e
	case "status":
		r, _, e := b.collect(nil)
		if e != nil {
			return nil, e
		}
		date := day(time.Now())
		accounts := []object{}
		for i := range b.Owners {
			a := &b.Owners[i]
			row, e := b.accountRow(a, date)
			if e != nil {
				return nil, e
			}
			accounts = append(accounts, row)
		}
		return object{"defaultLimit": defaultDailyTokens, "maxProviderModels": gateway.MaxProviderModels, "accounts": accounts, "ap": r.AP, "catalog": b.catalog(), "presets": slices.Sorted(maps.Keys(gateway.Catalog())), "wireless": b.wirelessOK, "day": date, "providerEnabled": b.providerEnabled, "providers": b.Providers, "keyPools": b.poolViews(), "models": b.models(), "url": lanURL + "v1"}, nil
	case "create", "edit", "rotate":
		pass, e := b.update(c)
		if e != nil {
			return nil, e
		}
		b.syncWiFi()
		a := b.account(c.ID)
		if c.Action == "create" {
			a = &b.Owners[len(b.Owners)-1]
		}
		b.synced[a.ID] = b.provision(ctx, a)
		return object{"id": a.ID, "pass": pass, "wireless": b.wirelessOK, "synced": b.accountSynced(a)}, nil
	case "restore-provider":
		return object{"ok": true}, b.restoreProvider(c.Provider)
	case "restore-pass":
		return object{"ok": true}, b.restorePassword(c)
	case "remove":
		return object{"ok": true}, b.remove(c)
	case "provider-switch":
		return b.switchProvider(ctx, c.Provider)
	case "providers":
		return b.provider(ctx, c.Provider)
	case "audit":
		return b.audit(c)
	case "sessions":
		rows, e := b.db.Query(`SELECT s.id,s.device,s.band,s.started,coalesce(s.ended,0),coalesce(sum(c.used),0) FROM sessions s LEFT JOIN calls c ON s.id=c.session WHERE s.account=? GROUP BY s.id ORDER BY s.started DESC LIMIT 100`, c.ID)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		items := []object{}
		for rows.Next() {
			var id, device, band string
			var start, end, used int
			if e = rows.Scan(&id, &device, &band, &start, &end, &used); e != nil {
				return nil, e
			}
			items = append(items, object{"id": id, "device": device, "band": band, "start": start, "end": end, "used": used})
		}
		return object{"sessions": items}, rows.Err()
	case "disconnect":
		m, mac := b.disconnectTarget(c)
		if m != nil && m.command("DEAUTHENTICATE "+mac) {
			b.end(m, mac)
			return object{"ok": true}, nil
		}
	}
	return nil, errors.New("invalid")
}

func (b *service) disconnectTarget(c command) (*monitor, string) {
	if c.Session == "" {
		return nil, ""
	}
	var account, device string
	var version int
	err := b.db.QueryRow(`SELECT account,version,device FROM sessions WHERE id=? AND ended IS NULL`, c.Session).Scan(&account, &version, &device)
	if err != nil || account == "" || (c.ID != "" && c.ID != account) || (c.Device != "" && c.Device != device) {
		return nil, ""
	}
	a := b.account(account)
	if a == nil || a.Version != version || a.KeyID == "" {
		return nil, ""
	}
	var target *monitor
	var mac string
	for _, m := range b.aps {
		if m == nil {
			continue
		}
		for candidate, j := range m.stations {
			if j.session != c.Session {
				continue
			}
			if target != nil || j.key != a.KeyID || deviceID(b.Salt, candidate) != device {
				return nil, ""
			}
			target, mac = m, candidate
		}
	}
	return target, mac
}

func (b *service) accountRow(a *owner, date string) (object, error) {
	u, err := b.totals(a.ID, date)
	if err != nil {
		return nil, err
	}
	return object{"policy": a.policy, "requests": u.Requests, "used": u.Used, "held": u.Held, "synced": b.accountSynced(a), "removable": b.removable(a) == nil}, nil
}

func (b *service) control(conn net.Conn) {
	defer conn.Close()
	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		var c command
		if json.Unmarshal(scanner.Bytes(), &c) != nil {
			return
		}
		out, e := b.dispatch(c)
		if e != nil {
			out = safeError(e)
		}
		if json.NewEncoder(conn).Encode(out) != nil {
			return
		}
	}
}
func main() {
	if len(os.Args) == 2 && os.Args[1] == "ctl" {
		c, e := net.Dial("unix", socket)
		if e != nil {
			os.Exit(1)
		}
		defer c.Close()
		go func() { io.Copy(os.Stdout, c); os.Exit(0) }()
		s := bufio.NewScanner(os.Stdin)
		for s.Scan() {
			if _, e = c.Write(append(s.Bytes(), '\n')); e != nil {
				return
			}
		}
		return
	}
	if len(os.Args) != 2 || os.Args[1] != "serve" {
		os.Exit(2)
	}
	syscall.Umask(0077)
	raw, e := os.ReadFile(root + "admin")
	if e != nil || len(raw) < 10 {
		os.Exit(3)
	}
	b, e := openService(root + "edge.db")
	if e != nil {
		os.Exit(4)
	}
	defer b.db.Close()
	b.admin = strings.TrimSpace(string(raw))
	// The optional prompt must not take the account service down on a port conflict.
	if listener, err := net.Listen("tcp4", probeAddress); err == nil {
		b.notify = notifyWelcome
		probes := http.Server{Handler: probeHandler(b.welcomeRequest), ReadTimeout: 3 * time.Second, WriteTimeout: 4 * time.Second, MaxHeaderBytes: 4096, ErrorLog: log.New(io.Discard, "", 0)}
		go probes.Serve(listener)
		b.startProbeDNS()
	}
	for i, name := range []string{"phy0-ap0", "phy1-ap0"} {
		b.aps[i] = &monitor{iface: name, stations: map[string]join{}}
		go b.listen(b.aps[i])
	}
	os.Remove(socket)
	ln, e := net.Listen("unix", socket)
	if e != nil {
		os.Exit(5)
	}
	defer ln.Close()
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go b.control(c)
		}
	}()
	go func() {
		for {
			b.mu.Lock()
			b.syncWiFi()
			b.collect(nil)
			b.sweepWelcomes(time.Now())
			b.mu.Unlock()
			time.Sleep(3 * time.Second)
		}
	}()
	go func() {
		for {
			b.reconcile()
			time.Sleep(time.Second)
		}
	}()
	api := agentapi.NewAccounts(batchSnapshots(func(ctx context.Context) (agentapi.Snapshot, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		_, s, e := b.collect(ctx)
		return s, e
	}), lanAddress)
	api.Reserve = b.reserve
	api.RateLimited = b.rateLimited
	api.PlaygroundRelease = b.playgroundRelease
	serve := func(addr string, handler http.Handler) {
		srv := http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 12 * time.Second, WriteTimeout: 130 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192, ErrorLog: log.New(io.Discard, "", 0)}
		// The management bridge may come up late or have no active AP.
		if addr == adminWiFi {
			for {
				_ = srv.ListenAndServe()
				time.Sleep(5 * time.Second)
			}
		}
		if srv.ListenAndServe() != nil {
			os.Exit(6)
		}
	}
	console := &consoleHandler{service: b, sessions: map[string]consoleSession{}, verify: checkAdmin, wiredMAC: wireless.ManagementMAC, wifiMAC: wireless.AdminWiFiMAC}
	go serve(management, console)
	go serve(adminWiFi, http.HandlerFunc(console.wireless))
	serve(lanAddress, b.public(api))
}
