package snmp

import (
	"context"
	"fmt"
	"time"

	"github.com/gosnmp/gosnmp"
)

// Client walks real devices over the network with SNMPv2c.
// It only ever sends read requests (GETBULK); it has no code path that
// can change a device.
type Client struct {
	Community string
	Port      uint16
	Timeout   time.Duration
	Retries   int
}

// Walk implements Walker using GETBULK requests.
//
// NETWORKING NOTE: GETBULK (SNMPv2) asks for "the next N OIDs" in one
// packet, so walking a 50-row table takes a few round trips instead of 50.
func (c *Client) Walk(ctx context.Context, target, root string) ([]Varbind, error) {
	g := &gosnmp.GoSNMP{
		Target:         target,
		Port:           c.Port,
		Community:      c.Community,
		Version:        gosnmp.Version2c,
		Timeout:        c.Timeout,
		Retries:        c.Retries,
		MaxRepetitions: 20,
		Context:        ctx,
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
