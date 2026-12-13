package snmp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"
)

// Client walks real devices over the network with SNMPv2c or SNMPv3.
// It only ever sends read requests (GETBULK); it has no code path that
// can change a device.
type Client struct {
	Community string
	Port      uint16
	Timeout   time.Duration
	Retries   int

	// V3, when set, switches to SNMPv3 (user-based security). Use it outside
	// the lab: v2c sends the community in clear text, v3 authenticates every
	// packet and can encrypt it.
	V3 *V3Auth
}

// V3Auth holds SNMPv3 credentials.
//
// NETWORKING NOTE: SNMPv3 security levels
//
//	noAuthNoPriv  username only (no better than v2c)
//	authNoPriv    packets are signed (SHA): nobody can forge or alter them
//	authPriv      signed AND encrypted (AES): nobody can read them either
//
// On IOS:  snmp-server group CARTO v3 priv
//
//	snmp-server user carto CARTO v3 auth sha <authpass> priv aes 128 <privpass>
type V3Auth struct {
	User      string
	AuthProto string // "SHA", "SHA256", "SHA512" or "MD5"; "" = no auth
	AuthPass  string
	PrivProto string // "AES", "AES192", "AES256" or "DES"; "" = no privacy
	PrivPass  string
}

// SplitTarget separates "192.168.99.11@20" into the address and a VLAN
// context ("20"). See Context below.
func SplitTarget(target string) (host, vlan string) {
	host, vlan, _ = strings.Cut(target, "@")
	return host, vlan
}

// Context returns the target string used to read a device's per-VLAN data.
//
// NETWORKING NOTE: Cisco keeps a separate bridge table (MAC addresses, STP
// state) for every VLAN. Over SNMPv2c you read VLAN 20's copy by using the
// community "<community>@20" ("community string indexing"); over SNMPv3 the
// same thing is the context name "vlan-20". Cartograph writes such a target
// as "ip@vlan", and a recording stores it as "<ip>@<vlan>.walk".
func Context(host, vlan string) string { return host + "@" + vlan }

// Walk implements Walker using GETBULK requests.
//
// NETWORKING NOTE: GETBULK (SNMPv2) asks for "the next N OIDs" in one
// packet, so walking a 50-row table takes a few round trips instead of 50.
func (c *Client) Walk(ctx context.Context, target, root string) ([]Varbind, error) {
	host, vlan := SplitTarget(target)
	g := &gosnmp.GoSNMP{
		Target:         host,
		Port:           c.Port,
		Community:      c.Community,
		Version:        gosnmp.Version2c,
		Timeout:        c.Timeout,
		Retries:        c.Retries,
		MaxRepetitions: 20,
		Context:        ctx,
	}
	if vlan != "" {
		g.Community = c.Community + "@" + vlan
	}
	if c.V3 != nil {
		if err := c.applyV3(g, vlan); err != nil {
			return nil, err
		}
	}
	if g.Port == 0 {
		g.Port = 161
	}
	if g.Timeout == 0 {
		g.Timeout = 2 * time.Second
	}
	if err := g.Connect(); err != nil { // UDP: "connect" only sets the peer, nothing is sent yet
		return nil, fmt.Errorf("%s: %w", target, err)
	}
	defer g.Conn.Close()

	pdus, err := g.BulkWalkAll("." + NormalizeOID(root))
	if err != nil {
		// UDP has no handshake, so silence is all we get: it could be a wrong
		// community, an ACL, SNMP turned off, or a host that is down.
		return nil, fmt.Errorf("%s: %w: %v", target, ErrNoResponse, err)
	}
	out := make([]Varbind, 0, len(pdus))
	for _, p := range pdus {
		if vb, ok := fromPDU(p); ok {
			out = append(out, vb)
		}
	}
	return out, nil
}

func (c *Client) applyV3(g *gosnmp.GoSNMP, vlan string) error {
	usm := &gosnmp.UsmSecurityParameters{UserName: c.V3.User}
	g.Version = gosnmp.Version3
	g.SecurityModel = gosnmp.UserSecurityModel
	g.MsgFlags = gosnmp.NoAuthNoPriv
	if vlan != "" {
		g.ContextName = "vlan-" + vlan
	}
	if c.V3.AuthProto != "" {
		p, ok := map[string]gosnmp.SnmpV3AuthProtocol{
			"MD5": gosnmp.MD5, "SHA": gosnmp.SHA, "SHA256": gosnmp.SHA256, "SHA512": gosnmp.SHA512,
		}[strings.ToUpper(c.V3.AuthProto)]
		if !ok {
			return fmt.Errorf("unknown SNMPv3 auth protocol %q (MD5, SHA, SHA256, SHA512)", c.V3.AuthProto)
		}
		usm.AuthenticationProtocol, usm.AuthenticationPassphrase = p, c.V3.AuthPass
		g.MsgFlags = gosnmp.AuthNoPriv
	}
	if c.V3.PrivProto != "" {
		if c.V3.AuthProto == "" {
			return fmt.Errorf("SNMPv3 privacy (encryption) needs authentication too")
		}
		p, ok := map[string]gosnmp.SnmpV3PrivProtocol{
			"DES": gosnmp.DES, "AES": gosnmp.AES, "AES192": gosnmp.AES192, "AES256": gosnmp.AES256,
		}[strings.ToUpper(c.V3.PrivProto)]
		if !ok {
			return fmt.Errorf("unknown SNMPv3 privacy protocol %q (AES, AES192, AES256, DES)", c.V3.PrivProto)
		}
		usm.PrivacyProtocol, usm.PrivacyPassphrase = p, c.V3.PrivPass
		g.MsgFlags = gosnmp.AuthPriv
	}
	g.SecurityParameters = usm
	return nil
}

// fromPDU converts a gosnmp value into our own Varbind type, so the rest of
// Cartograph does not depend on the library.
func fromPDU(p gosnmp.SnmpPDU) (Varbind, bool) {
	vb := Varbind{OID: NormalizeOID(p.Name)}
	switch p.Type {
	case gosnmp.OctetString:
		b, _ := p.Value.([]byte)
		vb.Kind, vb.Type, vb.Bytes = KindOctets, "STRING", b
	case gosnmp.Integer:
		vb.Kind, vb.Type, vb.Int = KindInt, "INTEGER", gosnmp.ToBigInt(p.Value).Int64()
	case gosnmp.Counter32:
		vb.Kind, vb.Type, vb.Uint = KindUint, "Counter32", gosnmp.ToBigInt(p.Value).Uint64()
	case gosnmp.Gauge32:
		vb.Kind, vb.Type, vb.Uint = KindUint, "Gauge32", gosnmp.ToBigInt(p.Value).Uint64()
	case gosnmp.Counter64:
		vb.Kind, vb.Type, vb.Uint = KindUint, "Counter64", gosnmp.ToBigInt(p.Value).Uint64()
	case gosnmp.Uinteger32:
		vb.Kind, vb.Type, vb.Uint = KindUint, "Unsigned32", gosnmp.ToBigInt(p.Value).Uint64()
	case gosnmp.TimeTicks:
		vb.Kind, vb.Type, vb.Uint = KindUint, "Timeticks", gosnmp.ToBigInt(p.Value).Uint64()
	case gosnmp.ObjectIdentifier:
		s, _ := p.Value.(string)
		vb.Kind, vb.Type, vb.Text = KindOID, "OID", NormalizeOID(s)
	case gosnmp.IPAddress:
		s, _ := p.Value.(string)
		vb.Kind, vb.Type, vb.Text = KindIP, "IpAddress", s
	case gosnmp.NoSuchObject, gosnmp.NoSuchInstance, gosnmp.EndOfMibView, gosnmp.Null:
		return vb, false
	default:
		vb.Kind, vb.Type, vb.Text = KindUnknown, p.Type.String(), fmt.Sprint(p.Value)
	}
	return vb, true
}
