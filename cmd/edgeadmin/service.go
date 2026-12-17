package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
	"io"
	"log"
	"maps"
	"math/big"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
)

const root = "/srv/raytone-edge-router/edge/work/"
const socket = root + "control.sock"
const lanAddress = "192.168.8.1:18885"
const address = "192.168.8.1:18884"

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
		return r, e
	case "status":
		r, _, e := b.collect(nil)
		if e != nil {
			return nil, e
		}
		date := day(time.Now())
		accounts := []object{}
		for _, a := range b.Owners {
			u, e := b.totals(a.ID, date)
			if e != nil {
				return nil, e
			}
			accounts = append(accounts, object{"policy": a.policy, "requests": u.Requests, "used": u.Used, "held": u.Held, "synced": b.synced[a.ID] && (len(a.Models) == 0 || b.gatewayOK)})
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
		return object{"id": a.ID, "pass": pass, "wireless": b.wirelessOK, "synced": b.synced[a.ID] && (len(a.Models) == 0 || b.gatewayOK)}, nil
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
		for _, m := range b.aps {
			for mac, j := range m.stations {
				if j.session == c.Session && m.command("DEAUTHENTICATE "+mac) {
					b.end(m, mac)
					return object{"ok": true}, nil
				}
			}
		}
	}
	return nil, errors.New("invalid")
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
func cert() error {
	if _, e := os.Stat(root + "edge.pem"); e == nil {
		return nil
	}
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		return e
	}
	n, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if e != nil {
		return e
	}
	leaf := x509.Certificate{SerialNumber: n, Subject: pkix.Name{CommonName: "Raytone Edge Router"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.ParseIP("192.168.8.1")}, BasicConstraintsValid: true}
	der, e := x509.CreateCertificate(rand.Reader, &leaf, &leaf, &key.PublicKey, key)
	if e != nil {
		return e
	}
	raw, e := x509.MarshalECPrivateKey(key)
	if e != nil {
		return e
	}
	if e = os.WriteFile(root+"edge.key", pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw}), 0600); e != nil {
		return e
	}
	return os.WriteFile(root+"edge.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600)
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
	if e != nil || len(raw) < 10 || cert() != nil {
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
		if dns, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(192, 168, 8, 1), Port: 18887}); err == nil {
			go b.serveProbeDNS(dns)
		}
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
			time.Sleep(5 * time.Second)
		}
	}()
	api := agentapi.NewAccounts(func(ctx context.Context) (agentapi.Snapshot, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		_, s, e := b.collect(ctx)
		return s, e
	}, lanAddress)
	api.Reserve = b.reserve
	api.RateLimited = b.rateLimited
	serve := func(addr string, handler http.Handler) {
		srv := http.Server{Addr: addr, Handler: handler, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 12 * time.Second, WriteTimeout: 130 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192, ErrorLog: log.New(io.Discard, "", 0)}
		if addr == lanAddress {
			if srv.ListenAndServe() != nil {
				os.Exit(6)
			}
			return
		}
		if srv.ListenAndServeTLS(root+"edge.pem", root+"edge.key") != nil {
			os.Exit(6)
		}
	}
	go serve(management, &consoleHandler{service: b, sessions: map[string]time.Time{}, verify: checkAdmin})
	public := b.public(api)
	go serve(address, public)
	serve(lanAddress, public)
}
