package collect

// Layer 2 data from switches: VLANs, which port is in which VLAN, the MAC
// address table, spanning tree state, and the chassis inventory.
//
// NETWORKING NOTE: the MAC address table (forwarding database, "FDB")
//
// A switch learns where hosts are by reading the SOURCE MAC of every frame:
// "a frame from 00:50:79:66:68:00 arrived on Gi1/0, so that MAC lives behind
// Gi1/0". On IOS: "show mac address-table". This is how Cartograph places a
// host that speaks neither SNMP nor LLDP on a switch port.
//
// Careful: a MAC is learned on EVERY port its frames cross. SW1 also learns
// PC1's MAC on its uplink to SW2. Only an EDGE port (no switch or router
// behind it) means "the host is plugged in here". The topology builder
// handles that.
//
// NETWORKING NOTE: spanning tree (STP)
//
// Two cables between SW1 and SW2 make a loop. Without STP, a broadcast frame
// would circle forever (a "broadcast storm"). STP elects a root bridge and
// puts one port of the loop in BLOCKING state: the cable is there, the link
// is up, but no user traffic crosses it until the other path fails.

import (
	"context"
	"fmt"
	"sort"
	"strconv"

	"github.com/infccna-hash/Cartograph/internal/snmp"
)

const (
	// BRIDGE-MIB (RFC 4188): one bridge table per VLAN context on Cisco.
	oidDot1dBasePortIfIndex = "1.3.6.1.2.1.17.1.4.1.2"  // bridge port number -> ifIndex
	oidDot1dStpPortState    = "1.3.6.1.2.1.17.2.15.1.3" // per bridge port
	oidDot1dTpFdbPort       = "1.3.6.1.2.1.17.4.3.1.2"  // index = MAC (6 numbers) -> bridge port
	oidDot1dTpFdbStatus     = "1.3.6.1.2.1.17.4.3.1.3"  // 3 learned, 4 self, 5 mgmt

	// Q-BRIDGE-MIB (RFC 4363): VLAN-aware, one table for all VLANs (non-Cisco).
	oidDot1qTpFdbPort = "1.3.6.1.2.1.17.7.1.2.2.1.2" // index = fdbId(VLAN).MAC -> bridge port
	oidDot1qVlanName  = "1.3.6.1.2.1.17.7.1.4.3.1.1" // index = VLAN
	oidDot1qPvid      = "1.3.6.1.2.1.17.7.1.4.5.1.1" // bridge port -> access (native) VLAN

	// Cisco VLAN MIBs.
	oidVtpVlanState    = "1.3.6.1.4.1.9.9.46.1.3.1.1.2.1" // index = VLAN; 1 = operational
	oidVtpVlanName     = "1.3.6.1.4.1.9.9.46.1.3.1.1.4.1"
	oidVmVlan          = "1.3.6.1.4.1.9.9.68.1.2.2.1.2"  // ifIndex -> access VLAN
	oidVlanTrunkStatus = "1.3.6.1.4.1.9.9.46.1.6.1.1.14" // ifIndex -> 1 trunking, 2 not

	// ENTITY-MIB (RFC 6933): physical parts; class 3 = chassis.
	oidEntPhysical = "1.3.6.1.2.1.47.1.1.1.1"
)

var stpStateNames = map[int64]string{
	1: "disabled", 2: "blocking", 3: "listening", 4: "learning", 5: "forwarding", 6: "broken",
}

// VLAN is one VLAN configured on a switch.
type VLAN struct {
	ID   int    `json:"id"`
	Name string `json:"name,omitempty"`
}

// FDBEntry is one row of a switch's MAC address table.
type FDBEntry struct {
	VLAN    int    `json:"vlan,omitempty"`
	MAC     string `json:"mac"`
	IfIndex int    `json:"if_index"`
	Port    string `json:"port"`
}

// STPEntry is the spanning tree state of one port in one VLAN.
type STPEntry struct {
	VLAN    int    `json:"vlan,omitempty"`
	IfIndex int    `json:"if_index"`
	Port    string `json:"port"`
	State   string `json:"state"`
}

// Inventory is what the chassis says about itself (ENTITY-MIB).
type Inventory struct {
	Model    string `json:"model,omitempty"`
	Serial   string `json:"serial,omitempty"`
	Software string `json:"software,omitempty"`
	Descr    string `json:"descr,omitempty"`
}

// collectL2 fills in the layer 2 fields of d. Routers simply return empty
// tables; that is normal and not reported as a problem.
func collectL2(ctx context.Context, w snmp.Walker, target string, d *Device, walkCol colWalker) {
	d.Inventory = collectInventory(walkCol)

	// 1. VLANs: Cisco VTP table first, then the standard Q-BRIDGE names.
	cisco := false
	if st := walkCol(oidVtpVlanState, "vtpVlanState"); len(st) > 0 {
		cisco = true
		names := walkCol(oidVtpVlanName, "vtpVlanName")
		for idx, vb := range st {
			id, err := strconv.Atoi(idx)
			if n, _ := vb.Number(); err != nil || n != 1 || (id >= 1002 && id <= 1005) {
				continue // 1002-1005 are legacy FDDI/Token Ring VLANs that always exist
			}
			d.VLANs = append(d.VLANs, VLAN{ID: id, Name: names[idx].String()})
		}
	} else {
		for idx, vb := range walkCol(oidDot1qVlanName, "dot1qVlanStaticName") {
			if id, err := strconv.Atoi(idx); err == nil {
				d.VLANs = append(d.VLANs, VLAN{ID: id, Name: vb.String()})
			}
		}
	}
	sort.Slice(d.VLANs, func(i, j int) bool { return d.VLANs[i].ID < d.VLANs[j].ID })

	// 2. Port VLAN membership (Cisco).
	byIndex := map[int]*Interface{}
	for i := range d.Interfaces {
		byIndex[d.Interfaces[i].IfIndex] = &d.Interfaces[i]
	}
	for idx, vb := range walkCol(oidVmVlan, "vmVlan") {
		n, _ := strconv.Atoi(idx)
		if i := byIndex[n]; i != nil {
			v, _ := vb.Number()
			i.AccessVLAN, i.Mode = int(v), "access"
		}
	}
	for idx, vb := range walkCol(oidVlanTrunkStatus, "vlanTrunkPortDynamicStatus") {
		n, _ := strconv.Atoi(idx)
		if v, _ := vb.Number(); v == 1 {
			if i := byIndex[n]; i != nil {
				i.Mode = "trunk"
			}
		}
	}

	// 3. MAC table + STP.
	if q := walkCol(oidDot1qTpFdbPort, "dot1qTpFdbPort"); len(q) > 0 {
		ports := bridgePorts(walkCol(oidDot1dBasePortIfIndex, "dot1dBasePortIfIndex"))
		for idx, vb := range q {
			parts, err := snmp.SplitIndex(idx)
			if err != nil || len(parts) != 7 {
				continue
			}
			bp, _ := vb.Number()
			d.addFDB(parts[0], macFromIndex(parts[1:]), ports[int(bp)])
		}
		for idx, vb := range walkCol(oidDot1dStpPortState, "dot1dStpPortState") {
			d.addSTP(0, idx, vb, ports)
		}
		return
	}
	contexts := []string{""} // non-Cisco without Q-BRIDGE: one plain table
	if cisco {
		contexts = nil
		for _, v := range d.VLANs {
			contexts = append(contexts, strconv.Itoa(v.ID))
		}
	}
	for _, vlan := range contexts {
		t, vlanID := target, 0
		if vlan != "" {
			t = snmp.Context(target, vlan)
			vlanID, _ = strconv.Atoi(vlan)
		}
		col := func(root, label string) map[string]snmp.Varbind {
			vbs, err := w.Walk(ctx, t, root)
			if err != nil {
				d.Warnings = append(d.Warnings, fmt.Sprintf("%s (VLAN %s) walk failed: %v", label, vlan, err))
				return nil
			}
			out := map[string]snmp.Varbind{}
			for _, vb := range vbs {
				if idx, ok := snmp.Suffix(vb.OID, root); ok {
					out[idx] = vb
				}
			}
			return out
		}
		ports := bridgePorts(col(oidDot1dBasePortIfIndex, "dot1dBasePortIfIndex"))
		status := col(oidDot1dTpFdbStatus, "dot1dTpFdbStatus")
		for idx, vb := range col(oidDot1dTpFdbPort, "dot1dTpFdbPort") {
			if s, ok := status[idx]; ok {
				if n, _ := s.Number(); n != 3 {
					continue // only "learned" entries: 4 = the switch's own MAC
				}
			}
			parts, err := snmp.SplitIndex(idx)
			if err != nil || len(parts) != 6 {
				continue
			}
			bp, _ := vb.Number()
			d.addFDB(vlanID, macFromIndex(parts), ports[int(bp)])
		}
		for idx, vb := range col(oidDot1dStpPortState, "dot1dStpPortState") {
			d.addSTP(vlanID, idx, vb, ports)
		}
	}
	sort.Slice(d.FDB, func(i, j int) bool {
		if d.FDB[i].VLAN != d.FDB[j].VLAN {
			return d.FDB[i].VLAN < d.FDB[j].VLAN
		}
		return d.FDB[i].MAC < d.FDB[j].MAC
	})
	sort.Slice(d.STP, func(i, j int) bool {
		if d.STP[i].VLAN != d.STP[j].VLAN {
			return d.STP[i].VLAN < d.STP[j].VLAN
		}
		return d.STP[i].IfIndex < d.STP[j].IfIndex
	})
}

func (d *Device) label(ifIndex int) string {
	for _, i := range d.Interfaces {
		if i.IfIndex == ifIndex {
			return i.Label()
		}
	}
	return "ifIndex " + strconv.Itoa(ifIndex)
}

func (d *Device) addFDB(vlan int, mac string, ifIndex int) {
	if ifIndex == 0 {
		return // bridge port not mapped to an interface: nothing reliable to say
	}
	d.FDB = append(d.FDB, FDBEntry{VLAN: vlan, MAC: mac, IfIndex: ifIndex, Port: d.label(ifIndex)})
}

func (d *Device) addSTP(vlan int, bridgePort string, vb snmp.Varbind, ports map[int]int) {
	bp, _ := strconv.Atoi(bridgePort)
	ifIndex := ports[bp]
	if ifIndex == 0 {
		return
	}
	n, _ := vb.Number()
	d.STP = append(d.STP, STPEntry{VLAN: vlan, IfIndex: ifIndex, Port: d.label(ifIndex), State: stpStateNames[n]})
}

func bridgePorts(col map[string]snmp.Varbind) map[int]int {
	out := map[int]int{}
	for idx, vb := range col {
		bp, err := strconv.Atoi(idx)
		if err != nil {
			continue
		}
		n, _ := vb.Number()
		out[bp] = int(n)
	}
	return out
}

// macFromIndex turns the 6 numbers at the end of an FDB OID into a MAC.
func macFromIndex(p []int) string {
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", p[0], p[1], p[2], p[3], p[4], p[5])
}

func collectInventory(walkCol colWalker) *Inventory {
	vbs := walkCol(oidEntPhysical, "entPhysicalTable")
	if len(vbs) == 0 {
		return nil
	}
	// Columns: 2 descr, 5 class, 10 softwareRev, 11 serialNum, 13 modelName.
	rows := map[string]map[int]snmp.Varbind{}
	for idx, vb := range vbs {
		parts, err := snmp.SplitIndex(idx)
		if err != nil || len(parts) != 2 {
			continue
		}
		row := strconv.Itoa(parts[1])
		if rows[row] == nil {
			rows[row] = map[int]snmp.Varbind{}
		}
		rows[row][parts[0]] = vb
	}
	keys := make([]int, 0, len(rows))
	for k := range rows {
		n, _ := strconv.Atoi(k)
		keys = append(keys, n)
	}
	sort.Ints(keys)
	for _, k := range keys {
		r := rows[strconv.Itoa(k)]
		if class, _ := r[5].Number(); class == 3 { // the first chassis
			return &Inventory{
				Model: r[13].String(), Serial: r[11].String(), Software: r[10].String(), Descr: r[2].String(),
			}
		}
	}
	return nil
}
