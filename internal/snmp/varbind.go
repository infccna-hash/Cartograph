// Package snmp reads data from network devices with SNMP, and can save
// and replay those readings from text files.
//
// NETWORKING NOTE: what SNMP is
//
// SNMP (Simple Network Management Protocol, UDP port 161) lets a manager
// (Cartograph) ask an agent (the router or switch) for values. Every value
// lives at an OID (Object IDentifier), a path of numbers in a global tree:
//
//	1.3.6.1.2.1.1.5.0   = sysName, the device's hostname
//	 | | | | | | | |
//	 iso.org.dod.internet.mgmt.mib-2.system.sysName.(instance 0)
//
// A MIB (Management Information Base) is the "dictionary" that says what each
// OID means. Tables (like the interface table) put the row index at the end:
// 1.3.6.1.2.1.2.2.1.8.3 is ifOperStatus (column 8) for interface index 3.
//
// "Walking" a subtree means asking for every OID under a prefix, one after
// another (GETNEXT / GETBULK), until we leave the prefix. Cartograph only
// reads (it never sends SET). Read-only access is the whole point of the
// Observe autonomy level.
//
// SNMPv2c authenticates with a "community" string, sent in clear text. That
// is acceptable in a lab; production should use SNMPv3 (on the roadmap).
package snmp

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Kind says what type of value an SNMP variable holds.
type Kind string

const (
	KindOctets  Kind = "octets"  // OCTET STRING: text or raw bytes (names, MAC addresses)
	KindInt     Kind = "int"     // INTEGER, often an enum like ifOperStatus up(1)/down(2)
	KindUint    Kind = "uint"    // Counter32, Gauge32, Counter64, TimeTicks
	KindOID     Kind = "oid"     // OBJECT IDENTIFIER, e.g. sysObjectID
	KindIP      Kind = "ip"      // IpAddress (always IPv4, 4 bytes)
	KindUnknown Kind = "unknown" // anything else; kept but not interpreted
)

// Varbind ("variable binding") is one OID and its value, exactly as the
// device returned it. OIDs are always stored WITHOUT a leading dot.
type Varbind struct {
	OID   string
	Kind  Kind
	Type  string // the SNMP type name as net-snmp prints it: "STRING", "Counter32", "Timeticks"...
	Bytes []byte // for KindOctets
	Int   int64  // for KindInt
	Uint  uint64 // for KindUint
	Text  string // for KindOID and KindIP (dotted text), and KindUnknown
}

// Walker is anything that can walk an SNMP subtree on one target.
// The live client (client.go) and the replay files (replay.go) both
// implement it, so the discovery code does not care where data comes from.
// This is how the tests run without a real network.
type Walker interface {
	// Walk returns every varbind whose OID starts with root, in OID order.
	// An empty result with a nil error means "the agent answered but has
	// nothing there" (for example LLDP is disabled). An error means we
	// could not talk to the agent at all.
	Walk(ctx context.Context, target, root string) ([]Varbind, error)
}

// String returns the value as text. Octet strings that are not valid,
// printable UTF-8 are shown as hex, because they are probably binary data.
func (v Varbind) String() string {
	switch v.Kind {
	case KindOctets:
		if isPrintable(v.Bytes) {
			return string(v.Bytes)
		}
		return hexColon(v.Bytes)
	case KindInt:
		return strconv.FormatInt(v.Int, 10)
	case KindUint:
		return strconv.FormatUint(v.Uint, 10)
	default:
		return v.Text
	}
}

// Number returns the value as an integer, for INTEGER and counter types.
func (v Varbind) Number() (int64, bool) {
	switch v.Kind {
	case KindInt:
		return v.Int, true
	case KindUint:
		return int64(v.Uint), true
	}
	return 0, false
}

// MAC interprets the value as a 6-byte MAC address ("50:00:00:01:00:00").
//
// Devices send MAC addresses as 6 raw bytes. But a walk recorded with the
// net-snmp tools may show them as text like "50:0:0:1:0:0" (net-snmp applies
// the MIB's display hint), so we accept that form too.
func (v Varbind) MAC() (string, bool) {
	if v.Kind != KindOctets {
		return "", false
	}
	if len(v.Bytes) == 6 {
		return hexColon(v.Bytes), true
	}
	return parseMACText(string(v.Bytes))
}

// IPv4 interprets the value as an IPv4 address. Works for IpAddress values
// and for 4-byte octet strings (CDP stores addresses that way).
func (v Varbind) IPv4() (string, bool) {
	switch v.Kind {
	case KindIP:
		if ip := net.ParseIP(v.Text).To4(); ip != nil {
			return ip.String(), true
		}
	case KindOctets:
		if len(v.Bytes) == 4 {
			return net.IP(v.Bytes).String(), true
		}
		if ip := net.ParseIP(strings.TrimSpace(string(v.Bytes))).To4(); ip != nil {
			return ip.String(), true
		}
	}
	return "", false
}

// --- OID helpers ---------------------------------------------------------

// NormalizeOID removes a leading dot: ".1.3.6" -> "1.3.6".
func NormalizeOID(oid string) string { return strings.TrimPrefix(strings.TrimSpace(oid), ".") }

// Suffix returns what comes after root in oid, without the joining dot.
// Example: Suffix("1.3.6.1.2.1.2.2.1.8.3", "1.3.6.1.2.1.2.2.1.8") = "3", true.
// For table columns the suffix is the row index.
func Suffix(oid, root string) (string, bool) {
	oid, root = NormalizeOID(oid), NormalizeOID(root)
	if !strings.HasPrefix(oid, root+".") {
		return "", false
	}
	return oid[len(root)+1:], true
}

// HasPrefix reports whether oid is root itself or inside root's subtree.
// It compares whole numbers, so "1.3.6.1.2.10" is NOT under "1.3.6.1.2.1".
func HasPrefix(oid, root string) bool {
	oid, root = NormalizeOID(oid), NormalizeOID(root)
	return oid == root || strings.HasPrefix(oid, root+".")
}

// SplitIndex turns a dotted index "5.192.168.1.1" into numbers.
func SplitIndex(index string) ([]int, error) {
	if index == "" {
		return nil, nil
	}
	parts := strings.Split(index, ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, fmt.Errorf("bad OID index %q: %w", index, err)
		}
		out[i] = n
	}
	return out, nil
}

// CompareOID orders two OIDs number by number, like an SNMP agent does
// ("1.3.6.1.2" comes before "1.3.6.1.10", which plain string order gets wrong).
func CompareOID(a, b string) int {
	pa := strings.Split(NormalizeOID(a), ".")
	pb := strings.Split(NormalizeOID(b), ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		na, _ := strconv.ParseUint(pa[i], 10, 64)
		nb, _ := strconv.ParseUint(pb[i], 10, 64)
		if na != nb {
			if na < nb {
				return -1
			}
			return 1
		}
	}
	return len(pa) - len(pb)
}

// --- small byte helpers --------------------------------------------------

func hexColon(b []byte) string {
	parts := make([]string, len(b))
	for i, c := range b {
		parts[i] = fmt.Sprintf("%02x", c)
	}
	return strings.Join(parts, ":")
}

func isPrintable(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if r < 0x20 && r != '\n' && r != '\r' && r != '\t' {
			return false
		}
	}
	return true
}

// parseMACText accepts "50:0:0:1:0:0", "50-00-00-01-00-00" or "5000.0001.0000"
// (the Cisco style) and returns "50:00:00:01:00:00".
func parseMACText(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if strings.Count(s, ".") == 2 && len(s) == 14 { // Cisco 5000.0001.0000
		s = strings.ReplaceAll(s, ".", "")
		if len(s) != 12 {
			return "", false
		}
		b := make([]byte, 6)
		for i := 0; i < 6; i++ {
			n, err := strconv.ParseUint(s[i*2:i*2+2], 16, 8)
			if err != nil {
				return "", false
			}
			b[i] = byte(n)
		}
		return hexColon(b), true
	}
	s = strings.ReplaceAll(s, "-", ":")
	parts := strings.Split(s, ":")
	if len(parts) != 6 {
		return "", false
	}
	b := make([]byte, 6)
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 16, 8)
		if err != nil {
			return "", false
		}
		b[i] = byte(n)
	}
	return hexColon(b), true
}
