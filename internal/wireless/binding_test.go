package wireless

import (
	"net/netip"
	"os"
	"strings"
	"testing"
)

func TestManagementPortLAN5(t *testing.T) {
	const ip = "192.168.8.2"
	// Bridge port numbers depend on the order interfaces joined the bridge.
	fdb := []byte{2, 0x12, 0x34, 0x56, 0x78, 0x90, 9, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	files := map[string][]byte{
		"/proc/net/arp":                      []byte("192.168.8.2 0x1 0x2 02:12:34:56:78:90 * br-lan\n"),
		"/sys/class/net/lan5/brport/port_no": []byte("0x9\n"),
		"/sys/class/net/br-lan/brforward":    fdb,
	}
	read := func(name string) ([]byte, error) {
		data, ok := files[name]
		if !ok {
			return nil, os.ErrNotExist
		}
		return data, nil
	}
	if !onManagementPort(ip, read) {
		t.Fatal("LAN 5 should accept the management peer on its current bridge port")
	}
	for _, other := range []byte{1, 2, 3, 4, 5, 6} {
		fdb[6] = other
		if onManagementPort(ip, read) {
			t.Fatalf("accepted management peer after move to bridge port %d", other)
		}
	}
	fdb[6] = 9
	delete(files, "/sys/class/net/lan5/brport/port_no")
	if onManagementPort(ip, read) {
		t.Fatal("accepted management peer while LAN 5 missing")
	}
}

func TestWiredPeer(t *testing.T) {
	const ip = "192.168.8.2"
	const arp = "192.168.8.2 0x1 0x2 02:12:34:56:78:90 * br-lan\n"
	table := []byte{2, 0x12, 0x34, 0x56, 0x78, 0x90, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	if !wiredPeer(ip, arp, table, 2) {
		t.Fatal("wired management station not recognized")
	}
	for _, bad := range []string{"", arp + arp, strings.Replace(arp, "0x2", "0x0", 1), strings.Replace(arp, "br-lan", "wan", 1), strings.Replace(arp, ip, "192.168.8.7", 1)} {
		if wiredPeer(ip, bad, table, 2) {
			t.Fatal("ambiguous or missing neighbour")
		}
	}
	if wiredPeer(ip, arp, table, 6) || wiredPeer(ip, arp, table[:15], 2) {
		t.Fatal("unexpected bridge port")
	}
	table[7] = 1
	if wiredPeer(ip, arp, table, 2) {
		t.Fatal("local entry")
	}
}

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
