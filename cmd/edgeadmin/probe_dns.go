package main

import (
	"bytes"
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

// Only standard, single-question IN A requests for the three dedicated probe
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
	{name: "captive.apple.com", code: "apple"},
	{name: "www.msftconnecttest.com", code: "windows"},
	{name: "www.msftncsi.com", code: "legacy"},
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

func probeReply(q []byte, resolver *net.UDPAddr, refresh func() bool) ([]byte, bool) {
	c, err := net.DialUDP("udp4", nil, resolver)
	if err != nil {
		return nil, false
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err = c.Write(q); err != nil {
		return nil, false
	}
	var buf [4097]byte
	n, err := c.Read(buf[:])
	if err != nil || n < 12 || n == len(buf) || !bytes.Equal(q[:2], buf[:2]) || buf[2]&0x80 == 0 {
		return nil, false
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

func (b *service) serveProbeDNS(conn *net.UDPConn) {
	defer conn.Close()
	resolver := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 53}
	slots := make(chan struct{}, 8)
	var buf [4097]byte
	for {
		n, peer, err := conn.ReadFromUDPAddrPort(buf[:])
		if err != nil {
			return
		}
		if n == len(buf) || !lanSubnet.Contains(peer.Addr()) || peer.Port() < 1024 {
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
			}
			if len(out) > 0 {
				conn.WriteToUDPAddrPort(out, peer)
			}
			b.probeEvent(peer.Addr(), event)
		}(bytes.Clone(buf[:n]))
	}
}
