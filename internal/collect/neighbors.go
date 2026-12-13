package collect

// NETWORKING NOTE: LLDP and CDP
//
// Routers and switches periodically send a small frame out of every port
// saying "I am <name>, this is my port <X>, my management IP is <Y>".
// Neighbors store what they hear. Cisco's own protocol is CDP; the
// vendor-neutral standard is LLDP (IEEE 802.1AB). Both only travel ONE hop:
// switches do not forward them. That is why they are such good evidence of a
// direct physical link: if SW1 hears R1 on Gi0/0, the cable from SW1 Gi0/0
// goes (almost certainly) straight to R1.
//
// On Cisco IOS:  "show cdp neighbors detail" / "show lldp neighbors detail"
// are the CLI views of the same tables we read over SNMP here.

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/infccna-hash/Cartograph/internal/snmp"
)

// LLDP chassis/port ID subtypes we decode specially (IEEE 802.1AB).
const (
	lldpChassisMAC     = 4
	lldpChassisNetAddr = 5
	lldpPortMAC        = 3
	lldpPortIfName     = 5
)

func collectLLDP(ctx context.Context, w snmp.Walker, target string, d *Device) []Neighbor {
	// 1. Local ports: lldpLocPortNum -> the port's name on THIS device.
	locPorts := map[string]string{}
	locDesc := map[string]string{}
	if vbs, err := w.Walk(ctx, target, oidLldpLocPortID); err == nil {
		for _, vb := range vbs {
			if idx, ok := snmp.Suffix(vb.OID, oidLldpLocPortID); ok {
				locPorts[idx] = vb.String()
			}
		}
	}
	if vbs, err := w.Walk(ctx, target, oidLldpLocPortDesc); err == nil {
		for _, vb := range vbs {
			if idx, ok := snmp.Suffix(vb.OID, oidLldpLocPortDesc); ok {
				locDesc[idx] = vb.String()
			}
		}
	}

	// 2. Remote table. OID = <table>.<column>.<timeMark>.<localPortNum>.<remIndex>
	rem, err := w.Walk(ctx, target, oidLldpRemTable)
	if err != nil {
		d.Warnings = append(d.Warnings, fmt.Sprintf("LLDP-MIB walk failed: %v", err))
		return nil
	}
	if len(rem) == 0 {
		d.Warnings = append(d.Warnings, "LLDP-MIB lldpRemTable is empty (LLDP off, no LLDP neighbors, or MIB not supported)")
		return nil
	}
	rows := map[string]map[int]snmp.Varbind{} // "tm.port.idx" -> column -> value
	for _, vb := range rem {
		suf, ok := snmp.Suffix(vb.OID, oidLldpRemTable)
		if !ok {
			continue
		}
		col, rowIdx, ok := strings.Cut(suf, ".")
		if !ok {
			continue
		}
		c, err := strconv.Atoi(col)
		if err != nil {
			continue
		}
		if rows[rowIdx] == nil {
			rows[rowIdx] = map[int]snmp.Varbind{}
		}
		rows[rowIdx][c] = vb
	}

	// 3. Management addresses: the address is encoded in the OID index.
	mgmt := map[string]string{} // "tm.port.idx" -> IPv4
	if vbs, err := w.Walk(ctx, target, oidLldpRemManAddrTable); err == nil {
		for _, vb := range vbs {
			suf, ok := snmp.Suffix(vb.OID, oidLldpRemManAddrTable)
			if !ok {
				continue
			}
			parts, err := snmp.SplitIndex(suf)
			// parts = column, tm, port, idx, addrSubtype, [len], a, b, c, d
			if err != nil || len(parts) < 9 || parts[4] != 1 { // subtype 1 = IPv4
				continue
			}
			ip := parts[len(parts)-4:]
			key := fmt.Sprintf("%d.%d.%d", parts[1], parts[2], parts[3])
			mgmt[key] = fmt.Sprintf("%d.%d.%d.%d", ip[0], ip[1], ip[2], ip[3])
		}
	}

	var out []Neighbor
	for rowIdx, cols := range rows {
		parts, err := snmp.SplitIndex(rowIdx)
		if err != nil || len(parts) != 3 {
			continue
		}
		localPortNum := strconv.Itoa(parts[1])
		n := Neighbor{Protocol: "lldp", Source: "snmp:" + target + ":lldpRemTable"}

		// Local port name: prefer lldpLocPortId, then its description.
		n.LocalPort = locPorts[localPortNum]
		if n.LocalPort == "" {
			n.LocalPort = locDesc[localPortNum]
		}
		if n.LocalPort == "" {
			n.LocalPort = "lldpLocPortNum " + localPortNum // honest placeholder, resolved later if possible
		}

		n.RemoteName = cols[lldpRemSysName].String()
		n.RemotePort = decodePortID(cols)
		n.RemoteChassis = decodeChassisID(cols)
		n.RemoteMgmtIP = mgmt[rowIdx]
		if desc := cols[lldpRemSysDesc].String(); desc != "" {
			n.RemotePlatform = firstLine(desc)
		}
		out = append(out, n)
	}
	sortNeighbors(out)
	return out
}

func decodePortID(cols map[int]snmp.Varbind) string {
	sub, _ := cols[lldpRemPortIDSubtype].Number()
	id := cols[lldpRemPortID]
	if sub == lldpPortMAC {
		if mac, ok := id.MAC(); ok {
			return mac
		}
	}
	// interfaceName(5) is what we want. For other subtypes (local(7),
	// ifAlias(1)...) the description is usually the readable port name.
	if sub != lldpPortIfName {
		if d := cols[lldpRemPortDesc].String(); d != "" {
			return d
		}
	}
	return id.String()
}

func decodeChassisID(cols map[int]snmp.Varbind) string {
	sub, _ := cols[lldpRemChassisIDSubtype].Number()
	id := cols[lldpRemChassisID]
	switch sub {
	case lldpChassisMAC:
		if mac, ok := id.MAC(); ok {
			return mac
		}
	case lldpChassisNetAddr:
		// First byte is the address family (1 = IPv4), then the address.
		if len(id.Bytes) == 5 && id.Bytes[0] == 1 {
			return fmt.Sprintf("%d.%d.%d.%d", id.Bytes[1], id.Bytes[2], id.Bytes[3], id.Bytes[4])
		}
	}
	return id.String()
}

func collectCDP(ctx context.Context, w snmp.Walker, target string, d *Device) []Neighbor {
	vbs, err := w.Walk(ctx, target, oidCdpCacheTable)
	if err != nil {
		d.Warnings = append(d.Warnings, fmt.Sprintf("CISCO-CDP-MIB walk failed: %v", err))
		return nil
	}
	if len(vbs) == 0 {
		// Normal on non-Cisco devices, so this is information, not a problem.
		d.Warnings = append(d.Warnings, "CISCO-CDP-MIB cdpCacheTable is empty (not Cisco, CDP off, or no CDP neighbors)")
		return nil
	}
	ifLabel := map[int]string{}
	for _, i := range d.Interfaces {
		ifLabel[i.IfIndex] = i.Label()
	}

	rows := map[string]map[int]snmp.Varbind{} // "ifIndex.devIndex" -> column -> value
	for _, vb := range vbs {
		suf, ok := snmp.Suffix(vb.OID, oidCdpCacheTable)
		if !ok {
			continue
		}
		col, rowIdx, ok := strings.Cut(suf, ".")
		if !ok {
			continue
		}
		c, err := strconv.Atoi(col)
		if err != nil {
			continue
		}
		if rows[rowIdx] == nil {
			rows[rowIdx] = map[int]snmp.Varbind{}
		}
		rows[rowIdx][c] = vb
	}

	var out []Neighbor
	for rowIdx, cols := range rows {
		parts, err := snmp.SplitIndex(rowIdx)
		if err != nil || len(parts) != 2 {
			continue
		}
		n := Neighbor{
			Protocol:     "cdp",
			LocalIfIndex: parts[0], // CDP indexes by the local ifIndex directly
			LocalPort:    ifLabel[parts[0]],
			RemoteName:   cols[cdpCacheDeviceID].String(),
			RemotePort:   cols[cdpCacheDevicePort].String(),
			Source:       "snmp:" + target + ":cdpCacheTable",
		}
		if n.LocalPort == "" {
			n.LocalPort = "ifIndex " + strconv.Itoa(parts[0])
		}
		if t, _ := cols[cdpCacheAddressType].Number(); t == 1 {
			n.RemoteMgmtIP, _ = cols[cdpCacheAddress].IPv4()
		}
		if p := cols[cdpCachePlatform].String(); p != "" {
			n.RemotePlatform = p
		}
		out = append(out, n)
	}
	sortNeighbors(out)
	return out
}

func sortNeighbors(ns []Neighbor) {
	sort.Slice(ns, func(i, j int) bool {
		if ns[i].LocalPort != ns[j].LocalPort {
			return ns[i].LocalPort < ns[j].LocalPort
		}
		return ns[i].RemoteName < ns[j].RemoteName
	})
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return strings.TrimSpace(s)
}
