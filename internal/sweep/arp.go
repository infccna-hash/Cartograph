package sweep

// NETWORKING NOTE: why read ARP after a ping sweep
//
// To ping 192.168.99.12 on our own subnet, the kernel first needs that host's
// MAC address, so it broadcasts an ARP request ("who has .12?") and caches the
// reply. After a sweep, /proc/net/arp therefore lists the MAC of every host on
// our local subnets that answered ARP, even ones that block ICMP replies.
// ARP only works inside one broadcast domain (one subnet / VLAN): hosts behind
// a router never appear here (we would see the router's MAC for them instead,
// and only in the routing sense, not in this table).

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// ProcNetARP is the Linux kernel's IPv4 neighbor (ARP) cache.
const ProcNetARP = "/proc/net/arp"

// atfCom is the ATF_COM flag: the entry is complete (the MAC is known).
const atfCom = 0x2

// ARPEntry is one complete line of /proc/net/arp.
type ARPEntry struct {
	IP        string `json:"ip"`
	MAC       string `json:"mac"`
	Interface string `json:"interface"`
}

// ParseProcNetARP reads the /proc/net/arp format:
//
//	IP address       HW type     Flags       HW address            Mask     Device
//	192.168.99.1     0x1         0x2         50:00:00:01:00:01     *        ens3
//
// Incomplete entries (flags without 0x2, MAC 00:00:00:00:00:00) mean an ARP
// request got no answer; they are skipped, because there is no MAC to report.
func ParseProcNetARP(r io.Reader) ([]ARPEntry, error) {
	sc := bufio.NewScanner(r)
	var out []ARPEntry
	first := true
	for sc.Scan() {
		if first { // header line
			first = false
			continue
		}
		f := strings.Fields(sc.Text())
		if len(f) < 6 {
			continue
		}
		flags, err := strconv.ParseUint(strings.TrimPrefix(f[2], "0x"), 16, 32)
		if err != nil {
			return nil, fmt.Errorf("bad flags %q in line %q", f[2], sc.Text())
		}
		if flags&atfCom == 0 {
			continue
		}
		if net.ParseIP(f[0]) == nil {
			continue
		}
		mac, err := net.ParseMAC(f[3])
		if err != nil {
			continue
		}
		out = append(out, ARPEntry{IP: f[0], MAC: mac.String(), Interface: f[5]})
	}
	return out, sc.Err()
}

// ReadARP reads the collector's ARP cache from a file (normally ProcNetARP).
func ReadARP(path string) ([]ARPEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseProcNetARP(f)
}

// ReplayPinger pretends to ping: it answers from a recorded list of
// addresses that replied in a real run (one IP per line, # for comments).
type ReplayPinger struct{ Path string }

// Sweep implements Pinger.
func (p ReplayPinger) Sweep(ctx context.Context, targets []string) (map[string]time.Duration, error) {
	f, err := os.Open(p.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	recorded := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		recorded[strings.Fields(line)[0]] = true
	}
	out := map[string]time.Duration{}
	for _, t := range targets {
		if recorded[t] {
			out[t] = 0 // round-trip time was not recorded
		}
	}
	return out, sc.Err()
}
