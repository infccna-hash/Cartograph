package topology

import (
	"net"
	"strings"
	"unicode"
)

// ShortName turns a device name into a matching key.
//
// The same router can be called "R1.lab.local" in sysName (IOS adds the
// domain when "ip domain-name" is set), "R1" in LLDP, and
// "R1.lab.local(9ABC123)" in CDP on some platforms. We compare the lowercase
// hostname before the first dot, without anything in parentheses.
// IP addresses are kept whole.
func ShortName(name string) string {
	n := strings.TrimSpace(name)
	if i := strings.Index(n, "("); i > 0 {
		n = n[:i]
	}
	if net.ParseIP(n) != nil {
		return n
	}
	n = strings.ToLower(n)
	if i := strings.Index(n, "."); i > 0 {
		n = n[:i]
	}
	return n
}

// Abbreviations Cisco (and others) use for interface types. LLDP on IOS
// announces "Gi0/1"; CDP and ifDescr say "GigabitEthernet0/1".
var portAbbrev = map[string]string{
	"gi": "gigabitethernet", "gig": "gigabitethernet", "ge": "gigabitethernet",
	"fa": "fastethernet", "fe": "fastethernet",
	"te": "tengigabitethernet", "ten": "tengigabitethernet",
	"twe": "twentyfivegige", "fo": "fortygigabitethernet", "hu": "hundredgige",
	"et": "ethernet", "eth": "ethernet", "e": "ethernet",
	"lo": "loopback", "vl": "vlan", "po": "port-channel", "se": "serial",
	"tu": "tunnel", "mgmt": "mgmt",
}

// CanonicalPort returns a comparison key for a port name:
// "Gi0/1", "gi 0/1" and "GigabitEthernet0/1" all become "gigabitethernet0/1".
func CanonicalPort(p string) string {
	p = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(p), " ", ""))
	i := strings.IndexFunc(p, func(r rune) bool { return !unicode.IsLetter(r) && r != '-' })
	if i <= 0 {
		return p
	}
	if full, ok := portAbbrev[p[:i]]; ok {
		return full + p[i:]
	}
	return p
}

// shortForms is the reverse of portAbbrev, for compact diagram labels.
var shortForms = []struct{ long, short string }{
	{"TenGigabitEthernet", "Te"}, {"GigabitEthernet", "Gi"}, {"FastEthernet", "Fa"},
	{"TwentyFiveGigE", "Twe"}, {"FortyGigabitEthernet", "Fo"}, {"HundredGigE", "Hu"},
	{"Ethernet", "Eth"}, {"Port-channel", "Po"}, {"Loopback", "Lo"}, {"Serial", "Se"},
}

// ShortPort abbreviates a port name for diagrams: "GigabitEthernet0/1" -> "Gi0/1".
func ShortPort(p string) string {
	for _, f := range shortForms {
		if strings.HasPrefix(p, f.long) {
			return f.short + p[len(f.long):]
		}
	}
	return p
}
