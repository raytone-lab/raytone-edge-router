package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

// Only standard, single-question IN A requests for the dedicated probe
// names can reach this relay. No general DNS forwarding or client-supplied
// names, IP addresses or rules on the privileged helper's control channel.
type probeName struct {
	name    string
	code    string
	mu      sync.Mutex
	pending *probeRefresh
}

type probeRefresh struct {
	done chan struct{}
	ok   bool
}

var probeNames = []*probeName{
	{name: "ping.omacom.io", code: "omarchy"},
	{name: "ping.archlinux.org", code: "arch"},
	{name: "captive.apple.com", code: "apple"},
	{name: "www.msftconnecttest.com", code: "windows"},
	{name: "www.msftncsi.com", code: "legacy"},
	{name: "connectivitycheck.gstatic.com", code: "android"},
	{name: "connectivitycheck.platform.hicloud.com", code: "huawei"},
	{name: "connect.rom.miui.com", code: "xiaomi"},
	{name: "wifi.vivo.com.cn", code: "vivo"},
}

func probeQuestion(q []byte) *probeName {
	if len(q) < 17 || q[2]&0xfe != 0 || q[3]&0xcf != 0 || binary.BigEndian.Uint16(q[4:]) != 1 || binary.BigEndian.Uint32(q[6:]) != 0 || binary.BigEndian.Uint16(q[10:]) > 1 {
		return nil
	}
	for _, p := range probeNames {
		end := 12 + len(p.name) + 2
		if len(q) < end+4 || !bytes.Equal(q[end-1:end+4], []byte{0, 0, 1, 0, 1}) {
			continue
		}
		i := 12
		for _, label := range strings.Split(p.name, ".") {
			if int(q[i]) != len(label) || !strings.EqualFold(string(q[i+1:i+1+len(label)]), label) {
				break
			}
			i += 1 + len(label)
		}
		if i != end-1 {
			continue
		}
		extra := q[end+4:]
		if q[11] == 0 && len(extra) == 0 || q[11] == 1 && len(extra) >= 11 && bytes.Equal(extra[:3], []byte{0, 0, 41}) && int(binary.BigEndian.Uint16(extra[9:])) == len(extra)-11 {
			return p
		}
	}
	return nil
}

// The local resolver has just filled its cache. Give the helper a short,
// bounded chance to register that RRset before the client opens TCP. Always
// send the resolver's original packet even if the helper misses the deadline.
func (p *probeName) refresh() bool {
	p.mu.Lock()
	if f := p.pending; f != nil {
		p.mu.Unlock()
		<-f.done
		return f.ok
	}
	f := &probeRefresh{done: make(chan struct{})}
	p.pending = f
	p.mu.Unlock()
	f.ok = p.signalRefresh()
	p.mu.Lock()
	p.pending = nil
	close(f.done)
	p.mu.Unlock()
	return f.ok
}

func (p *probeName) signalRefresh() bool {
	nonce := token(8)
	if !signalWelcome("?" + p.code + " " + nonce) {
		return false
	}
	until := time.Now().Add(120 * time.Millisecond)
	for time.Now().Before(until) {
		data, err := os.ReadFile("/var/run/raytone-welcome/" + p.code)
		if err == nil && string(data) == nonce {
			return true
		}
		time.Sleep(4 * time.Millisecond)
	}
	return false
}

// Only a Windows A lookup on an authorized new Wi-Fi session may use the
// local HTTP listener when the resolver cannot supply an address. Never
// replace actual records, truncated answers or signed DNS. The test-net
// address is only routed inside the visitor rule. LuCI keeps its own IP.
func windowsLocalAnswer(q, answer []byte) []byte {
	p := probeQuestion(q)
	if p == nil || (p.code != "windows" && p.code != "legacy") || q[2] != 1 || q[3] != 0 {
		return nil
	}
	end := 12 + len(p.name) + 6
	if len(q) != end && (len(q) != end+11 || binary.BigEndian.Uint32(q[end+5:]) != 0) {
		return nil
	}
	if answer != nil {
		if len(answer) < end || !bytes.Equal(answer[:2], q[:2]) || answer[2]&0xfa != 0x80 ||
			answer[3]&0x70 != 0 || binary.BigEndian.Uint32(answer[4:]) != 1<<16 ||
			!bytes.Equal(answer[12:end], q[12:end]) {
			return nil
		}
		switch answer[3] & 15 {
		case 0, 2, 5: // No data, SERVFAIL, or dnsmasq without an upstream.
		default:
			return nil
		}
	}
	out := bytes.Clone(q[:end])
	out[2], out[3], out[7], out[11] = 0x81, 0x80, 1, 0
	return append(out, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 0, 0, 4, 192, 0, 2, 1)
}

func probeReply(q []byte, resolver *net.UDPAddr, refresh func() bool) ([]byte, bool) {
	c, err := net.DialUDP("udp4", nil, resolver)
	if err != nil {
		return nil, false
	}
	defer c.Close()
	wait := 3 * time.Second
	if p := probeQuestion(q); p != nil && (p.code == "windows" || p.code == "legacy") {
		wait = 900 * time.Millisecond
	}
	c.SetDeadline(time.Now().Add(wait))
	if _, err = c.Write(q); err != nil {
		return nil, false
	}
	var buf [4097]byte
	n, err := c.Read(buf[:])
	if err != nil {
		return nil, false
	}
	if n < 12 || n == len(buf) || !bytes.Equal(q[:2], buf[:2]) || buf[2]&0x80 == 0 {
		return []byte{}, false
	}
	if buf[3]&15 != 0 || buf[2]&2 != 0 || binary.BigEndian.Uint16(buf[6:]) == 0 {
		return buf[:n], false
	}
	return buf[:n], refresh()
}

// A lease is only a diagnostic hint. HTTP and the user page independently
// revalidate the live wireless binding before granting any access.
func (b *service) probeEvent(ip netip.Addr, event string) {
	f, err := os.Open("/tmp/dhcp.leases")
	if err != nil {
		return
	}
	defer f.Close()
	for mac, hint := range leases(f, time.Now().Unix()) {
		if hint.IP != ip.String() {
			continue
		}
		b.mu.Lock()
		if w, ok := b.welcomes[mac]; ok && w.armed && !w.released && time.Now().Before(w.until) {
			b.recordWelcome(deviceID(b.Salt, mac), event)
		}
		b.mu.Unlock()
		return
	}
}

// Bind only the router's private LAN addresses. IPv6 here carries an IPv4 (A) question.
func probeLAN(ip netip.Addr) bool {
	return lanSubnet.Contains(ip) || ip.Is6() && !ip.Is4In6() && (ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

func (b *service) startProbeDNS() {
	slots := make(chan struct{}, 8)
	listen := func(network string, addr *net.UDPAddr) {
		if c, err := net.ListenUDP(network, addr); err == nil {
			go b.serveProbeDNS(c, slots)
		}
	}
	listen("udp4", &net.UDPAddr{IP: net.IPv4(192, 168, 8, 1), Port: 18887})
	lan, err := net.InterfaceByName("br-lan")
	if err != nil {
		return
	}
	addrs, err := lan.Addrs()
	if err != nil {
		return
	}
	for _, addr := range addrs {
		prefix, err := netip.ParsePrefix(addr.String())
		ip := prefix.Addr()
		if err != nil || !ip.Is6() || !probeLAN(ip) {
			continue
		}
		a := &net.UDPAddr{IP: ip.AsSlice(), Port: 18887}
		if ip.IsLinkLocalUnicast() {
			a.Zone = lan.Name
		}
		listen("udp6", a)
	}
}

func (b *service) serveProbeDNS(conn *net.UDPConn, slots chan struct{}) {
	defer conn.Close()
	resolver := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 53}
	var buf [4097]byte
	for {
		n, peer, err := conn.ReadFromUDPAddrPort(buf[:])
		if err != nil {
			return
		}
		if n == len(buf) || !probeLAN(peer.Addr()) || peer.Port() < 1024 {
			continue
		}
		p := probeQuestion(buf[:n])
		if p == nil {
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			continue
		}
		go func(q []byte) {
			defer func() { <-slots }()
			out, ok := probeReply(q, resolver, p.refresh)
			event := p.code + "-dns"
			if !ok {
				event += "-unconfirmed"
				if peer.Addr().Is4() {
					if local := windowsLocalAnswer(q, out); local != nil {
						ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
						active := b.welcomeRequest(ctx, peer.Addr(), p.code+"-dns-local") == probeAccepted
						cancel()
						if active {
							conn.WriteToUDPAddrPort(local, peer)
							return
						}
					}
				}
			}
			if len(out) > 0 {
				conn.WriteToUDPAddrPort(out, peer)
			}
			if peer.Addr().Is4() {
				b.probeEvent(peer.Addr(), event)
			}
		}(bytes.Clone(buf[:n]))
	}
}
