package discover

import (
	"encoding/binary"
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/infccna-hash/Cartograph/internal/collect"
)

// ParseScope reads CIDR blocks. A bare address ("10.0.0.5") means just that
// one address (/32). Only IPv4 for now.
func ParseScope(in []string) ([]*net.IPNet, error) {
	if len(in) == 0 {
		return nil, fmt.Errorf("no scope given: say which networks Cartograph may contact, e.g. --scope 192.168.99.0/24")
	}
	var out []*net.IPNet
	for _, raw := range in {
		for _, s := range strings.Split(raw, ",") {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			if !strings.Contains(s, "/") {
				s += "/32"
			}
			ip, n, err := net.ParseCIDR(s)
			if err != nil {
				return nil, fmt.Errorf("bad scope %q: %w", s, err)
			}
			if ip.To4() == nil {
				return nil, fmt.Errorf("bad scope %q: only IPv4 is supported in this version", s)
			}
			out = append(out, n)
		}
	}
	return out, nil
}

// ExpandScope lists every host address in the scope.
//
// NETWORKING NOTE: in a /24 like 192.168.99.0/24 there are 256 addresses,
// but .0 is the NETWORK address and .255 the BROADCAST address, so only
// .1-.254 can be hosts. Exceptions: a /31 (RFC 3021, point-to-point links)
// uses both addresses, and a /32 is a single host.
func ExpandScope(scope []*net.IPNet, max int) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, n := range scope {
		ones, bits := n.Mask.Size()
		size := uint64(1) << uint(bits-ones)
		if size > uint64(max) {
			return nil, fmt.Errorf("scope %s has %d addresses, more than the limit of %d (use --max-hosts to raise it)", n, size, max)
		}
		base := binary.BigEndian.Uint32(n.IP.To4())
		first, last := uint64(0), size-1
		if ones <= 30 { // skip network and broadcast addresses
			first, last = 1, size-2
		}
		for i := first; i <= last; i++ {
			ip := make(net.IP, 4)
			binary.BigEndian.PutUint32(ip, base+uint32(i))
			s := ip.String()
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
		if len(out) > max {
			return nil, fmt.Errorf("scope has more than %d addresses in total (use --max-hosts to raise it)", max)
		}
	}
	return out, nil
}

func contains(scope []*net.IPNet, ip string) bool {
	addr := net.ParseIP(ip)
	if addr == nil {
		return false
	}
	for _, n := range scope {
		if n.Contains(addr) {
			return true
		}
	}
	return false
}

func inScope(ips []string, scope []*net.IPNet) []string {
	var out []string
	for _, ip := range ips {
		if contains(scope, ip) {
			out = append(out, ip)
		}
	}
	return out
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func unique(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func sortedIPs(in []string) []string {
	out := unique(in)
	sort.Slice(out, func(i, j int) bool { return collect.IPLess(out[i], out[j]) })
	return out
}
