package wireless

import (
	"net/netip"
	"testing"
)

func TestRejectStaleOrConflictingWiFi(t *testing.T) {
	p := Peer{netip.MustParseAddr("192.168.8.115"), "02:12:34:56:78:90"}
	leases := "500 02:12:34:56:78:90 192.168.8.115 a *\n"
	arp := "192.168.8.115 0x1 0x2 02:12:34:56:78:90 * br-lan\n"
	if !p.matches(leases, arp, 400) || p.matches(leases, arp, 500) || p.matches(leases+"600 02:22:22:22:22:22 192.168.8.115 b *", arp, 400) || p.matches(leases, arp+"192.168.8.196 0x1 0x2 02:12:34:56:78:90 * br-lan", 400) {
		t.Fatal("invalid wireless binding")
	}
	fdb := []byte{2, 0x12, 0x34, 0x56, 0x78, 0x90, 6, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	if !p.onPort(fdb, 6) || p.onPort(fdb, 3) || p.onPort(append(fdb, fdb...), 6) || p.onPort(fdb[:15], 6) {
		t.Fatal("ambiguous forwarding port")
	}
}
