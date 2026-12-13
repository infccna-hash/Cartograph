package collect

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"

	"github.com/infccna-hash/Cartograph/internal/probe"
	"github.com/infccna-hash/Cartograph/internal/snmp"
)

// Device is everything one SNMP poll told us about one device.
//
// Every list here is exactly what the device reported: nothing is filled in
// by guessing. Source fields name the MIB table a value came from, so a
// person can re-check it with snmpwalk.
type Device struct {
	Target     string     `json:"target"` // the IP address we polled
	ObservedAt string     `json:"observed_at"`
	SysName    probe.Fact `json:"sys_name"`
	SysDescr   probe.Fact `json:"sys_descr"`
	SysObject  probe.Fact `json:"sys_object_id"`
	SysUpTime  probe.Fact `json:"sys_uptime_ticks"`

	Interfaces []Interface `json:"interfaces"`
	Addresses  []Address   `json:"addresses"`
	ARP        []ARPEntry  `json:"arp"`
	Neighbors  []Neighbor  `json:"neighbors"`

	// Layer 2 (Milestone 002). Empty on routers.
	Inventory *Inventory `json:"inventory,omitempty"`
	VLANs     []VLAN     `json:"vlans,omitempty"`
	FDB       []FDBEntry `json:"fdb,omitempty"`
	STP       []STPEntry `json:"stp,omitempty"`

	// Monitoring (Milestone 003).
	Counters []Counters     `json:"counters,omitempty"`
	OSPF     []OSPFNeighbor `json:"ospf_neighbors,omitempty"`

	// Problems that did not stop the poll, e.g. "LLDP-MIB returned nothing".
	Warnings []string `json:"warnings"`
}

// Interface is one row of the IF-MIB ifTable/ifXTable.
type Interface struct {
	IfIndex   int    `json:"if_index"`
	Name      string `json:"name,omitempty"`  // ifName, short: "Gi0/1"
	Descr     string `json:"descr,omitempty"` // ifDescr, long: "GigabitEthernet0/1"
	Alias     string `json:"alias,omitempty"` // configured description
	Type      int    `json:"if_type,omitempty"`
	MTU       int    `json:"mtu,omitempty"`
	SpeedMbps uint64 `json:"speed_mbps,omitempty"`
	MAC       string `json:"mac,omitempty"`
	Admin     string `json:"admin_status,omitempty"`
	Oper      string `json:"oper_status,omitempty"`

	// Switch ports only: "access" (one VLAN, AccessVLAN) or "trunk" (many VLANs, 802.1Q tagged).
	Mode       string `json:"mode,omitempty"`
	AccessVLAN int    `json:"access_vlan,omitempty"`
}

// Label is the best human name for the interface: the long ifDescr if we
// have it (matches what "show ip interface brief" prints), else ifName.
func (i Interface) Label() string {
	if i.Descr != "" {
		return i.Descr
	}
	if i.Name != "" {
		return i.Name
	}
	return "ifIndex " + strconv.Itoa(i.IfIndex)
}

// Address is an IPv4 address configured on the device (ipAddrTable).
type Address struct {
	IP      string `json:"ip"`
	Prefix  int    `json:"prefix"`  // 24 for 255.255.255.0
	Network string `json:"network"` // "192.168.99.0/24"
	IfIndex int    `json:"if_index"`
}

// ARPEntry is one line of the device's ARP cache (ipNetToMediaTable).
type ARPEntry struct {
	IfIndex int    `json:"if_index"`
	IP      string `json:"ip"`
	MAC     string `json:"mac"`
	Type    string `json:"type"` // dynamic | static | other
}

// Neighbor is one LLDP or CDP neighbor entry: the device telling us
// "on my port X I hear device Y, which says it is using its port Z".
type Neighbor struct {
	Protocol       string `json:"protocol"` // "lldp" or "cdp"
	LocalIfIndex   int    `json:"local_if_index,omitempty"`
	LocalPort      string `json:"local_port"`
	RemoteName     string `json:"remote_name"`
	RemotePort     string `json:"remote_port"`
	RemoteChassis  string `json:"remote_chassis,omitempty"`
	RemoteMgmtIP   string `json:"remote_mgmt_ip,omitempty"`
	RemotePlatform string `json:"remote_platform,omitempty"`
	Source         string `json:"source"`
}

// Poll reads one device. It returns an error only if the device does not
// answer at all (the system group walk fails); every later table that fails
// or is empty becomes a warning, because partial facts are still facts.
func Poll(ctx context.Context, w snmp.Walker, target string) (*Device, error) {
	d := &Device{Target: target, ObservedAt: probe.Now()}
	src := func(table string) string { return "snmp:" + target + ":" + table }

	sys, err := w.Walk(ctx, target, oidSystem)
	if err != nil {
		return nil, err
	}
	if len(sys) == 0 {
		return nil, fmt.Errorf("%s: %w (system group is empty)", target, snmp.ErrNoResponse)
	}
	byOID := map[string]snmp.Varbind{}
	for _, vb := range sys {
		byOID[vb.OID] = vb
	}
	sysFact := func(oid, name string) probe.Fact {
		if vb, ok := byOID[oid]; ok {
			if vb.Kind == snmp.KindUint {
				return probe.Known(vb.Uint, src(name))
			}
			return probe.Known(vb.String(), src(name))
		}
		return probe.Unknown(src(name), "the agent did not return "+name)
	}
	d.SysName = sysFact(oidSysName, "sysName")
	d.SysDescr = sysFact(oidSysDescr, "sysDescr")
	d.SysObject = sysFact(oidSysObjectID, "sysObjectID")
	d.SysUpTime = sysFact(oidSysUpTime, "sysUpTime")

	// walkCol walks one table column and returns index -> value.
	walkCol := func(root, label string) map[string]snmp.Varbind {
		vbs, err := w.Walk(ctx, target, root)
		if err != nil {
			d.Warnings = append(d.Warnings, fmt.Sprintf("%s walk failed: %v", label, err))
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

	d.Interfaces = collectInterfaces(walkCol)
	d.Addresses = collectAddresses(walkCol)
	d.ARP = collectARP(walkCol)

	collectL2(ctx, w, target, d, walkCol)
	d.Counters = collectCounters(walkCol)
	d.OSPF = collectOSPF(walkCol, d)

	lldp := collectLLDP(ctx, w, target, d)
	cdp := collectCDP(ctx, w, target, d)
	d.Neighbors = append(lldp, cdp...)
	if d.Warnings == nil {
		d.Warnings = []string{}
	}
	return d, nil
}

type colWalker func(root, label string) map[string]snmp.Varbind

func collectInterfaces(walkCol colWalker) []Interface {
	descr := walkCol(oidIfDescr, "ifDescr")
	typ := walkCol(oidIfType, "ifType")
	mtu := walkCol(oidIfMtu, "ifMtu")
	phys := walkCol(oidIfPhysAddr, "ifPhysAddress")
	admin := walkCol(oidIfAdmin, "ifAdminStatus")
	oper := walkCol(oidIfOper, "ifOperStatus")
	name := walkCol(oidIfName, "ifName")
	speed := walkCol(oidIfHighSpeed, "ifHighSpeed")
	alias := walkCol(oidIfAlias, "ifAlias")

	// Every column is indexed by ifIndex. Collect the set of indexes seen
	// in any column, so an interface missing one column still appears.
	indexes := map[int]bool{}
	for _, col := range []map[string]snmp.Varbind{descr, name, admin, oper} {
		for idx := range col {
			if n, err := strconv.Atoi(idx); err == nil {
				indexes[n] = true
			}
		}
	}
	var out []Interface
	for n := range indexes {
		k := strconv.Itoa(n)
		i := Interface{IfIndex: n}
		if vb, ok := descr[k]; ok {
			i.Descr = vb.String()
		}
		if vb, ok := name[k]; ok {
			i.Name = vb.String()
		}
		if vb, ok := alias[k]; ok {
			i.Alias = vb.String()
		}
		if vb, ok := typ[k]; ok {
			v, _ := vb.Number()
			i.Type = int(v)
		}
		if vb, ok := mtu[k]; ok {
			v, _ := vb.Number()
			i.MTU = int(v)
		}
		if vb, ok := speed[k]; ok {
			v, _ := vb.Number()
			i.SpeedMbps = uint64(v)
		}
		if vb, ok := phys[k]; ok {
			i.MAC, _ = vb.MAC() // loopbacks have no MAC: stays ""
		}
		if vb, ok := admin[k]; ok {
			v, _ := vb.Number()
			i.Admin = ifStatusNames[v]
		}
		if vb, ok := oper[k]; ok {
			v, _ := vb.Number()
			i.Oper = ifStatusNames[v]
		}
		out = append(out, i)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].IfIndex < out[b].IfIndex })
	return out
}

// NETWORKING NOTE: subnet mask -> prefix length.
// 255.255.255.0 is 24 one-bits followed by zeros, so it is "/24".
// The network address is IP AND mask: 192.168.99.1 AND 255.255.255.0 = 192.168.99.0.
func collectAddresses(walkCol colWalker) []Address {
	ifIdx := walkCol(oidIPAdEntIfIndex, "ipAdEntIfIndex")
	masks := walkCol(oidIPAdEntNetMask, "ipAdEntNetMask")
	var out []Address
	for ipText, vb := range ifIdx {
		ip := net.ParseIP(ipText).To4()
		if ip == nil {
			continue
		}
		a := Address{IP: ip.String(), Prefix: -1}
		n, _ := vb.Number()
		a.IfIndex = int(n)
		if m, ok := masks[ipText]; ok {
			if maskText, ok := m.IPv4(); ok {
				mask := net.IPMask(net.ParseIP(maskText).To4())
				if ones, bits := mask.Size(); bits == 32 {
					a.Prefix = ones
					a.Network = (&net.IPNet{IP: ip.Mask(mask), Mask: mask}).String()
				}
			}
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return ipLess(out[i].IP, out[j].IP) })
	return out
}

func collectARP(walkCol colWalker) []ARPEntry {
	phys := walkCol(oidIPNetToMediaPhys, "ipNetToMediaPhysAddress")
	types := walkCol(oidIPNetToMediaType, "ipNetToMediaType")
	var out []ARPEntry
	for idx, vb := range phys {
		parts, err := snmp.SplitIndex(idx)
		if err != nil || len(parts) != 5 {
			continue
		}
		e := ARPEntry{IfIndex: parts[0], IP: fmt.Sprintf("%d.%d.%d.%d", parts[1], parts[2], parts[3], parts[4]), Type: "other"}
		mac, ok := vb.MAC()
		if !ok {
			continue
		}
		e.MAC = mac
		if t, ok := types[idx]; ok {
			n, _ := t.Number()
			switch n {
			case 2:
				continue // "invalid": the device itself says ignore this row
			case 3:
				e.Type = "dynamic"
			case 4:
				e.Type = "static"
			}
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return ipLess(out[i].IP, out[j].IP) })
	return out
}

// ipLess sorts dotted IPv4 addresses numerically.
func ipLess(a, b string) bool {
	ia, ib := net.ParseIP(a).To4(), net.ParseIP(b).To4()
	if ia == nil || ib == nil {
		return a < b
	}
	return strings.Compare(string(ia), string(ib)) < 0
}

// IPLess is exported for other packages that need the same ordering.
func IPLess(a, b string) bool { return ipLess(a, b) }
