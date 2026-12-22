package wireless

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type Bridge struct {
	leases, arp string
	table       []byte
	ports       map[string]int
}

func ReadBridge() Bridge {
	return readBridge(os.ReadFile)
}

func readBridge(read func(string) ([]byte, error)) Bridge {
	leases, err := read("/tmp/dhcp.leases")
	if err != nil {
		return Bridge{}
	}
	arp, err := read("/proc/net/arp")
	if err != nil {
		return Bridge{}
	}
	ports := make(map[string]int, 2)
	for _, name := range []string{"phy0-ap0", "phy1-ap0"} {
		raw, err := read("/sys/class/net/" + name + "/brport/port_no")
		if err != nil {
			return Bridge{}
		}
		port, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 0, 32)
		if err != nil || port < 1 {
			return Bridge{}
		}
		ports[name] = int(port)
	}
	if ports["phy0-ap0"] == ports["phy1-ap0"] {
		return Bridge{}
	}
	table, err := read("/sys/class/net/br-lan/brforward")
	if err != nil {
		return Bridge{}
	}
	return Bridge{string(leases), string(arp), table, ports}
}

func (b Bridge) Matches(peer Peer, iface string) bool {
	return peer.onPort(b.table, b.ports[iface]) && peer.matches(b.leases, b.arp, time.Now().Unix())
}
