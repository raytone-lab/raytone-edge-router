package wireless

import (
	"net/netip"
	"os"
	"strings"
	"testing"
)

func TestManagementPortLAN5(t *testing.T) {
	ip := netip.MustParseAddr("192.168.8.137")
	const mac = "02:12:34:56:78:90"
	const lease = "500 " + mac + " 192.168.8.137 laptop *\n"
	// The previous address can still be cached when a new lease arrives.
	const arp = "192.168.8.2 0x1 0x2 " + mac + " * br-lan\n" +
		"192.168.8.137 0x1 0x2 " + mac + " * br-lan\n"
	// LAN 5 is not necessarily bridge port number 5.
	fdb := []byte{2, 0x12, 0x34, 0x56, 0x78, 0x90, 9, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	files := map[string][]byte{
		"/proc/net/arp":                      []byte(arp),
		"/sys/class/net/lan5/brport/port_no": []byte("0x9\n"),
		"/sys/class/net/br-lan/brforward":    fdb,
		"/tmp/dhcp.leases":                   []byte(lease),
	}
	read := func(name string) ([]byte, error) {
		data, ok := files[name]
		if !ok {
			return nil, os.ErrNotExist
		}
		return data, nil
	}
	if managementMAC(ip, read, 400) != mac {
		t.Fatal("expected current lease holder on LAN 5")
	}
	if managementMAC(netip.MustParseAddr("192.168.8.2"), read, 400) != "" || managementMAC(ip, read, 500) != "" {
		t.Fatal("accepted an unleased address or expired lease")
	}
	for _, other := range []byte{1, 2, 3, 4, 5, 6} {
		fdb[6] = other
		if managementMAC(ip, read, 400) != "" {
			t.Fatalf("accepted management peer after move to bridge port %d", other)
		}
	}
	fdb[6] = 9
	for _, bad := range []string{"", lease + lease, strings.Replace(lease, mac, "02:12:34:56:78:91", 1), strings.Replace(lease, ".137", ".150", 1)} {
		files["/tmp/dhcp.leases"] = []byte(bad)
		if managementMAC(ip, read, 400) != "" {
			t.Fatal("accepted missing, ambiguous or mismatched lease")
		}
	}
	files["/tmp/dhcp.leases"] = []byte(lease)
	for name, data := range files {
		delete(files, name)
		if managementMAC(ip, read, 400) != "" {
			t.Fatalf("accepted client without %s", name)
		}
		files[name] = data
	}
}

func TestWiredPeer(t *testing.T) {
	const ip = "192.168.8.2"
	const arp = "192.168.8.2 0x1 0x2 02:12:34:56:78:90 * br-lan\n"
	table := []byte{2, 0x12, 0x34, 0x56, 0x78, 0x90, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	if bridgeMAC(ip, arp, "br-lan", table, 2) != "02:12:34:56:78:90" {
		t.Fatal("wired management station not recognized")
	}
	for _, bad := range []string{"", arp + arp, strings.Replace(arp, "0x2", "0x0", 1), strings.Replace(arp, "br-lan", "wan", 1), strings.Replace(arp, ip, "192.168.8.7", 1)} {
		if bridgeMAC(ip, bad, "br-lan", table, 2) != "" {
			t.Fatal("ambiguous or missing neighbour")
		}
	}
	if bridgeMAC(ip, arp, "br-lan", table, 6) != "" || bridgeMAC(ip, arp, "br-lan", table[:15], 2) != "" {
		t.Fatal("unexpected bridge port")
	}
	table[7] = 1
	if bridgeMAC(ip, arp, "br-lan", table, 2) != "" {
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

func TestAdminWiFiIsolation(t *testing.T) {
	ip := netip.MustParseAddr("192.168.9.101")
	const mac = "02:12:34:56:78:90"
	files := map[string][]byte{
		"/proc/net/arp":                          []byte("192.168.9.101 0x1 0x2 " + mac + " * br-rtadmin\n"),
		"/tmp/dhcp.leases":                       []byte("500 " + mac + " 192.168.9.101 laptop *\n"),
		"/sys/class/net/rtadmin0/brport/port_no": []byte("0x1\n"),
		"/sys/class/net/br-rtadmin/brforward":    {2, 0x12, 0x34, 0x56, 0x78, 0x90, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	}
	read := func(name string) ([]byte, error) { return files[name], nil }
	check := func(now int64) string { return portMAC(ip, "br-rtadmin", "rtadmin0", read, now) }
	if check(400) != mac || check(500) != "" || managementMAC(ip, read, 400) != "" {
		t.Fatal("wrong port or lease")
	}
	for k, v := range files {
		delete(files, k)
		if check(400) != "" {
			t.Fatal(k)
		}
		files[k] = v
	}
	files["/proc/net/arp"] = []byte("192.168.9.101 0x1 0x2 " + mac + " * br-lan\n")
	if check(400) != "" {
		t.Fatal("user bridge accepted")
	}
}
