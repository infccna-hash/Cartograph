package probe

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
)

// NETWORKING NOTE: the DEFAULT GATEWAY
//
// When a host wants to send a packet, it checks its routing table:
//   - Is the destination in one of my directly connected networks?
//     -> send it straight there (ARP for the destination's MAC).
//   - Otherwise, is there a more specific route? -> use it.
//   - Otherwise use the DEFAULT ROUTE, 0.0.0.0/0, which "matches everything".
//     Its next hop is the default gateway (usually your router).
//     The host ARPs for the GATEWAY's MAC, not the final destination's.
//
// Cisco equivalent: "ip route 0.0.0.0 0.0.0.0 <next-hop>" and the
// "Gateway of last resort" line in "show ip route".

const procNetRoute = "/proc/net/route"

// Route flag bits, from the Linux header <linux/route.h>.
const (
	rtfUp      = 0x0001 // RTF_UP: route is usable
	rtfGateway = 0x0002 // RTF_GATEWAY: destination is reached via a gateway (next hop)
)

// DefaultRoute is one 0.0.0.0/0 entry from the kernel routing table.
type DefaultRoute struct {
	Interface string `json:"interface"`
	Gateway   string `json:"gateway"`
	Metric    int    `json:"metric"`
}

// CollectDefaultGateway reads /proc/net/route and returns a Fact whose value
// is the list of default routes, best (lowest metric) first.
//
// A machine can have zero, one, or several default routes (e.g. wired + Wi-Fi).
// The kernel prefers the LOWEST metric. We report all of them, sorted, and
// do not pretend there is exactly one.
func CollectDefaultGateway() Fact {
	f, err := os.Open(procNetRoute)
	if err != nil {
		return Unknown(procNetRoute, "could not open file: "+err.Error())
	}
	defer f.Close() // "defer" runs when the function returns: the file is always closed

	routes, err := ParseDefaultRoutes(f)
	if err != nil {
		return Unknown(procNetRoute, "could not parse file: "+err.Error())
	}
	if len(routes) == 0 {
		// We read the table fine; there just is no default route.
		// That is a real fact (the host can only reach local networks),
		// so it is "known" with an empty list, plus a note.
		fact := Known(routes, procNetRoute)
		fact.Note = "no default route: this host can only reach directly connected networks"
		return fact
	}
	return Known(routes, procNetRoute)
}

// ParseDefaultRoutes parses the text of /proc/net/route.
//
// It takes an io.Reader instead of a file name so tests can feed it a string.
//
// The file looks like this (columns separated by tabs):
//
//	Iface  Destination  Gateway   Flags  RefCnt  Use  Metric  Mask      MTU ...
//	eth0   00000000     0101A8C0  0003   0       0    100     00000000  0   ...
//	eth0   0001A8C0     00000000  0001   0       0    100     00FFFFFF  0   ...
//
// Line 1: Destination 0.0.0.0 with Mask 0.0.0.0 = the default route,
//
//	Flags 0003 = UP + GATEWAY, Gateway 0101A8C0 = 192.168.1.1 (see below).
//
// Line 2: the connected network 192.168.1.0/24, no gateway needed.
func ParseDefaultRoutes(r io.Reader) ([]DefaultRoute, error) {
	routes := []DefaultRoute{}
	scanner := bufio.NewScanner(r)

	lineNo := 0
	for scanner.Scan() {
		lineNo++
		if lineNo == 1 {
			continue // skip the header line
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) < 8 {
			continue // malformed or empty line: skip it, do not crash
		}

		iface, dest, gw, flagsHex, metricStr, mask := fields[0], fields[1], fields[2], fields[3], fields[6], fields[7]

		// Default route = destination 0.0.0.0 AND mask 0.0.0.0.
		if dest != "00000000" || mask != "00000000" {
			continue
		}

		flags, err := strconv.ParseUint(flagsHex, 16, 32)
		if err != nil {
			continue
		}
		// Must be UP and must actually go via a gateway.
		if flags&rtfUp == 0 || flags&rtfGateway == 0 {
			continue
		}

		gwIP, err := HexToIPv4(gw)
		if err != nil {
			continue
		}
		metric, _ := strconv.Atoi(metricStr) // Metric is decimal, not hex

		routes = append(routes, DefaultRoute{Interface: iface, Gateway: gwIP.String(), Metric: metric})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	// Lowest metric first = the route the kernel will actually use.
	sort.SliceStable(routes, func(i, j int) bool { return routes[i].Metric < routes[j].Metric })
	return routes, nil
}

// HexToIPv4 converts the kernel's hex notation to an IP address.
//
// THE TRICKY PART: the kernel prints the 4 address bytes as they sit in
// memory. On x86/ARM (little-endian CPUs) that is REVERSED order.
//
//	"0101A8C0" -> bytes 01 01 A8 C0 -> reverse -> C0 A8 01 01
//	           -> 192.168.1.1
//
// Note: this reversal is correct on little-endian machines, which is
// every normal Ubuntu PC/VM/Raspberry Pi. A big-endian CPU would differ.
func HexToIPv4(s string) (net.IP, error) {
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, err
	}
	if len(b) != 4 {
		return nil, fmt.Errorf("expected 4 bytes, got %d", len(b))
	}
	return net.IPv4(b[3], b[2], b[1], b[0]), nil
}
