package main

import (
	"bytes"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func dnsQuery(name string) []byte {
	q := []byte{42, 24, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, v := range strings.Split(name, ".") {
		q = append(q, byte(len(v)))
		q = append(q, v...)
	}
	return append(q, 0, 0, 1, 0, 1)
}

func TestWindowsLocalAnswer(t *testing.T) {
	for _, name := range []string{"WWW.msftconnecttest.com", "www.msftncsi.com"} {
		q := dnsQuery(name)
		original := bytes.Clone(q)
		want := bytes.Clone(q)
		want[2], want[3], want[7] = 129, 128, 1
		want = append(want, 192, 12, 0, 1, 0, 1, 0, 0, 0, 0, 0, 4, 192, 0, 2, 1)
		if !bytes.Equal(windowsLocalAnswer(q, nil), want) || !bytes.Equal(q, original) {
			t.Fatal("timeout must preserve the question and use TTL zero")
		}
		for _, code := range []byte{0, 2, 5} {
			reply := bytes.Clone(q)
			reply[2], reply[3] = 129, 128|code
			if !bytes.Equal(windowsLocalAnswer(q, reply), want) {
				t.Fatal(name, code)
			}
		}
		empty := bytes.Clone(q)
		empty[2], empty[3] = 129, 128
		for pos, v := range map[int]byte{0: 10, 2: 131, 3: 160, 5: 2, 7: 1, 13: 'f'} {
			bad := bytes.Clone(empty)
			bad[pos] = v
			if windowsLocalAnswer(q, bad) != nil {
				t.Fatal("overwrote response", pos)
			}
		}
		if windowsLocalAnswer(q, want) != nil || windowsLocalAnswer(q, []byte{}) != nil {
			t.Fatal("replacement of an existing or malformed answer")
		}
		edns := append(bytes.Clone(q), 0, 0, 41, 4, 208, 0, 0, 0, 0, 0, 0)
		edns[11] = 1
		if !bytes.Equal(windowsLocalAnswer(edns, nil), want) {
			t.Fatal("plain EDNS")
		}
		edns[len(q)+7] = 128
		q[len(q)-3] = 28
		if windowsLocalAnswer(edns, nil) != nil || windowsLocalAnswer(q, nil) != nil {
			t.Fatal("DNSSEC or AAAA")
		}
	}
	for _, name := range []string{"example.org", "dns.msftncsi.com", "www.msftconnecttest.com.invalid", "captive.apple.com", "ping.omacom.io"} {
		if windowsLocalAnswer(dnsQuery(name), nil) != nil {
			t.Fatal("unrelated query", name)
		}
	}
}

func TestProbeDNSNames(t *testing.T) {
	for name, code := range map[string]string{"Captive.APPLE.com": "apple", "www.msftconnecttest.com": "windows", "www.msftncsi.com": "legacy",
		"ping.Omacom.io": "omarchy", "ping.ArchLinux.org": "arch",
		"wifi.vivo.com.cn": "vivo", "connectivitycheck.gstatic.com": "android", "connectivitycheck.platform.hicloud.com": "huawei", "connect.rom.miui.com": "xiaomi",
	} {
		q := dnsQuery(name)
		if p := probeQuestion(q); p == nil || p.code != code {
			t.Fatal(name)
		}
		q[11] = 1
		q = append(q, 0, 0, 41, 4, 208, 0, 0, 0, 0, 0, 0)
		if p := probeQuestion(q); p == nil || p.code != code {
			t.Fatal("EDNS", name)
		}
		for i := range q {
			if probeQuestion(q[:i]) != nil {
				t.Fatal("truncation", i)
			}
		}
	}
	q := dnsQuery("captive.apple.com")
	for pos, v := range map[int]byte{2: 129, 5: 2, 7: 1, 11: 2, 12: 192, len(q) - 3: 28, len(q) - 1: 3} {
		bad := bytes.Clone(q)
		bad[pos] = v
		if probeQuestion(bad) != nil {
			t.Fatal("malformed or unrelated query", pos)
		}
	}
	for _, name := range []string{"omacom.io", "ping.omacom.io.example", "archlinux.org", "apple.com", "captive.apple.com.net", "www.msftncsi.net", "example.com"} {
		if probeQuestion(dnsQuery(name)) != nil {
			t.Fatal(name)
		}
	}
}

func TestProbeDNSKeepsResolverAnswer(t *testing.T) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	q := dnsQuery("captive.apple.com")
	for _, code := range []byte{0, 3} {
		answer := bytes.Clone(q)
		answer[2] = 129
		answer[3] = 128 | code
		if code == 0 {
			answer[7] = 1
			answer = append(answer, 192, 12, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 192, 0, 2, 1)
		}
		go func() {
			var b [512]byte
			n, addr, err := c.ReadFromUDP(b[:])
			if err == nil && bytes.Equal(q, b[:n]) {
				c.WriteToUDP(answer, addr)
			}
		}()
		called := false
		got, ok := probeReply(q, c.LocalAddr().(*net.UDPAddr), func() bool { called = true; return false })
		if ok || called != (code == 0) || !bytes.Equal(got, answer) {
			t.Fatal("resolver response changed or invalid refresh", code)
		}
	}
}

func TestProbeLAN(t *testing.T) {
	for ip, ok := range map[string]bool{"192.168.8.2": true, "192.168.0.1": false, "fd00:1::1": true, "fe80::a%br-lan": true, "::ffff:10.0.0.1": false, "::1": false, "2001:db8::1": false, "ff02::1": false} {
		if probeLAN(netip.MustParseAddr(ip)) != ok {
			t.Error(ip)
		}
	}
}
