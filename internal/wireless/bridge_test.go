package wireless

import (
	"net/netip"
	"os"
	"testing"
)

func TestBridgeRequiresUniqueCurrentEvidenceOnTheSameRadio(t *testing.T) {
	peer := Peer{IP: netip.MustParseAddr("192.168.8.32"), MAC: "02:00:00:00:00:01"}
	const lease = "4102444800 02:00:00:00:00:01 192.168.8.32 host *\n"
	const arp = "192.168.8.32 0x1 0x2 02:00:00:00:00:01 * br-lan\n"
	for _, port := range []byte{0, 1, 9, 17, 32} {
		files := map[string][]byte{
			"/tmp/dhcp.leases":                       []byte(lease),
			"/proc/net/arp":                          []byte(arp),
			"/sys/class/net/phy0-ap0/brport/port_no": []byte("0x9"),
			"/sys/class/net/phy1-ap0/brport/port_no": []byte("0x11"),
			"/sys/class/net/br-lan/brforward":        {2, 0, 0, 0, 0, 1, port, 0, 0, 0, 0, 0, 0, 0, 0, 0},
		}
		read := func(name string) ([]byte, error) {
			if data, ok := files[name]; ok {
				return data, nil
			}
			return nil, os.ErrNotExist
		}
		for _, iface := range []string{"phy0-ap0", "phy1-ap0", "lan5", ""} {
			valid := port == 9 && iface == "phy0-ap0" || port == 17 && iface == "phy1-ap0"
			if readBridge(read).Matches(peer, iface) != valid {
				t.Fatal(port, iface)
			}
			for path, raw := range files {
				delete(files, path)
				if readBridge(read).Matches(peer, iface) {
					t.Fatal("accepted without", path)
				}
				files[path] = append(raw, raw...)
				if readBridge(read).Matches(peer, iface) {
					t.Fatal("accepted duplicate", path)
				}
				files[path] = raw
			}
		}
	}
}
