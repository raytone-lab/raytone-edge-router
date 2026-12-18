package wireless

import (
	"context"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Peer pairs an IPv4 address with its link-layer identity.
type Peer struct {
	IP  netip.Addr
	MAC string
}

func (p Peer) matchesLease(leases string, now int64) bool {
	mac, err := net.ParseMAC(p.MAC)
	if err != nil || len(mac) != 6 || mac.String() != p.MAC || mac[0]&1 != 0 || !p.IP.Is4() || !p.IP.IsPrivate() {
		return false
	}
	ip := p.IP.String()
	n := 0
	for _, line := range strings.Split(leases, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || (f[1] != p.MAC && f[2] != ip) {
			continue
		}
		exp, e := strconv.ParseInt(f[0], 10, 64)
		if e != nil || exp <= now || f[1] != p.MAC || f[2] != ip {
			return false
		}
		n++
	}
	return n == 1
}

func (p Peer) matches(leases, arp string, now int64) bool {
	if !p.matchesLease(leases, now) {
		return false
	}
	ip := p.IP.String()
	n := 0
	for _, line := range strings.Split(arp, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[5] != "br-lan" || (f[0] != ip && f[3] != p.MAC) {
			continue
		}
		if f[0] != ip || f[3] != p.MAC || f[2] != "0x2" {
			return false
		}
		n++
	}
	return n == 1
}

// Linux brforward has fixed 16-byte __fdb_entry records. Reject local entries,
// ambiguous ports and a move to Ethernet even if the device remains on Wi-Fi.
func (p Peer) onPort(table []byte, port int) bool {
	if len(table)%16 != 0 || port < 1 {
		return false
	}
	n := 0
	for len(table) > 0 {
		if net.HardwareAddr(table[:6]).String() == p.MAC {
			if table[7] != 0 || int(table[6])+int(table[12])*256 != port {
				return false
			}
			n++
		}
		table = table[16:]
	}
	return n == 1
}

// ManagementMAC returns the LAN 5 station with a current DHCP lease for ip.
// Check all three tables on every request, even on a reused TCP connection.
func ManagementMAC(ip netip.Addr) string {
	return managementMAC(ip, os.ReadFile, time.Now().Unix())
}

// AdminWiFiMAC never consults the user APs or their account credentials.
func AdminWiFiMAC(ip netip.Addr) string {
	return portMAC(ip, "br-rtadmin", "rtadmin0", os.ReadFile, time.Now().Unix())
}

func managementMAC(ip netip.Addr, readFile func(string) ([]byte, error), now int64) string {
	return portMAC(ip, "br-lan", "lan5", readFile, now)
}

func portMAC(ip netip.Addr, bridge, device string, readFile func(string) ([]byte, error), now int64) string {
	arp, err := readFile("/proc/net/arp")
	if err != nil {
		return ""
	}
	port, err := readFile("/sys/class/net/" + device + "/brport/port_no")
	if err != nil {
		return ""
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(port)), 0, 32)
	if err != nil {
		return ""
	}
	table, err := readFile("/sys/class/net/" + bridge + "/brforward")
	if err != nil {
		return ""
	}
	mac := bridgeMAC(ip.String(), string(arp), bridge, table, int(n))
	if mac == "" {
		return ""
	}
	// A previous address can linger in ARP after a lease change. Only the
	// request's source must resolve uniquely to the current lease holder.
	leases, err := readFile("/tmp/dhcp.leases")
	peer := Peer{IP: ip, MAC: mac}
	if err != nil || !peer.matchesLease(string(leases), now) {
		return ""
	}
	return mac
}

func bridgeMAC(ip, arp, bridge string, table []byte, port int) string {
	var peer Peer
	for _, line := range strings.Split(arp, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 6 || fields[0] != ip || fields[5] != bridge {
			continue
		}
		mac, err := net.ParseMAC(fields[3])
		if peer.MAC != "" || fields[1] != "0x1" || fields[2] != "0x2" || err != nil || len(mac) != 6 || mac[0]&1 != 0 || mac.String() == "00:00:00:00:00:00" {
			return ""
		}
		peer.MAC = mac.String()
	}
	if peer.MAC == "" || !peer.onPort(table, port) {
		return ""
	}
	return peer.MAC
}

func (p Peer) AccessPoint(ctx context.Context, remote netip.Addr) string {
	if remote != p.IP {
		return ""
	}
	leases, e := os.ReadFile("/tmp/dhcp.leases")
	if e != nil {
		return ""
	}
	arp, e := os.ReadFile("/proc/net/arp")
	if e != nil || !p.matches(string(leases), string(arp), time.Now().Unix()) {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ap := ""
	for _, name := range []string{"phy0-ap0", "phy1-ap0"} {
		raw, err := exec.CommandContext(ctx, "/usr/sbin/iw", "dev", name, "station", "dump").Output()
		if err != nil {
			return ""
		}
		stations, err := Authorized(string(raw), name, 512)
		if err != nil {
			return ""
		}
		for _, s := range stations {
			if s.MAC == p.MAC {
				if ap != "" {
					return ""
				}
				ap = name
			}
		}
	}
	if ap == "" {
		return ""
	}
	raw, e := os.ReadFile("/sys/class/net/" + ap + "/brport/port_no")
	if e != nil {
		return ""
	}
	port, e := strconv.ParseInt(strings.TrimSpace(string(raw)), 0, 32)
	if e != nil {
		return ""
	}
	table, e := os.ReadFile("/sys/class/net/br-lan/brforward")
	if e != nil || !p.onPort(table, int(port)) {
		return ""
	}
	return ap
}
