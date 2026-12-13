package collect

// Monitoring data (Milestone 003): interface counters and OSPF neighbors.
//
// NETWORKING NOTE: counters only make sense as differences
//
// ifHCInOctets is the number of bytes received since the interface counter
// started (boot, or "clear counters"). One reading tells you nothing about
// traffic; two readings 60 s apart tell you the rate: (b2 - b1) * 8 / 60
// bits per second. Same for errors: 42 input errors since boot may be old
// news; 42 new errors in the last minute is a cable or duplex problem now.
//
// NETWORKING NOTE: OSPF neighbor states
//
// Two OSPF routers on a link go DOWN -> INIT -> 2WAY -> EXSTART -> EXCHANGE
// -> LOADING -> FULL. FULL means their databases are synchronized. Stuck in
// EXSTART/EXCHANGE is the classic symptom of an MTU mismatch; never reaching
// 2WAY points at hello/dead timers, area, authentication or subnet mismatch.

import (
	"net"
	"sort"
	"strconv"

	"github.com/infccna-hash/Cartograph/internal/snmp"
)

const (
	oidIfInDiscards  = "1.3.6.1.2.1.2.2.1.13"
	oidIfInErrors    = "1.3.6.1.2.1.2.2.1.14"
	oidIfOutDiscards = "1.3.6.1.2.1.2.2.1.19"
	oidIfOutErrors   = "1.3.6.1.2.1.2.2.1.20"
	oidIfHCInOctets  = "1.3.6.1.2.1.31.1.1.1.6"
	oidIfHCOutOctets = "1.3.6.1.2.1.31.1.1.1.10"

	// OSPF-MIB (RFC 4750) ospfNbrTable, index = neighbor IP . addressLessIndex
	oidOspfNbrRtrID = "1.3.6.1.2.1.14.10.1.3"
	oidOspfNbrState = "1.3.6.1.2.1.14.10.1.6"
)

var ospfStateNames = map[int64]string{
	1: "down", 2: "attempt", 3: "init", 4: "twoWay", 5: "exchangeStart", 6: "exchange", 7: "loading", 8: "full",
}

// Counters are an interface's cumulative counters at one moment.
type Counters struct {
	IfIndex     int    `json:"if_index"`
	InOctets    uint64 `json:"in_octets"`
	OutOctets   uint64 `json:"out_octets"`
	InErrors    uint64 `json:"in_errors"`
	OutErrors   uint64 `json:"out_errors"`
	InDiscards  uint64 `json:"in_discards"`
	OutDiscards uint64 `json:"out_discards"`
}

// OSPFNeighbor is one row of the device's OSPF neighbor table.
type OSPFNeighbor struct {
	Address  string `json:"address"`   // the neighbor's interface IP
	RouterID string `json:"router_id"` // its OSPF router ID
	State    string `json:"state"`     // "full" when healthy
	IfIndex  int    `json:"if_index,omitempty"`
	Port     string `json:"port,omitempty"` // our interface toward it (by subnet), if known
}

func collectCounters(walkCol colWalker) []Counters {
	cols := map[string]map[string]snmp.Varbind{
		"in": walkCol(oidIfHCInOctets, "ifHCInOctets"), "out": walkCol(oidIfHCOutOctets, "ifHCOutOctets"),
		"ie": walkCol(oidIfInErrors, "ifInErrors"), "oe": walkCol(oidIfOutErrors, "ifOutErrors"),
		"id": walkCol(oidIfInDiscards, "ifInDiscards"), "od": walkCol(oidIfOutDiscards, "ifOutDiscards"),
	}
	idx := map[int]bool{}
	for _, c := range cols {
		for k := range c {
			if n, err := strconv.Atoi(k); err == nil {
				idx[n] = true
			}
		}
	}
	num := func(col, k string) uint64 {
		n, _ := cols[col][k].Number()
		return uint64(n)
	}
	var out []Counters
	for n := range idx {
		k := strconv.Itoa(n)
		out = append(out, Counters{IfIndex: n, InOctets: num("in", k), OutOctets: num("out", k),
			InErrors: num("ie", k), OutErrors: num("oe", k), InDiscards: num("id", k), OutDiscards: num("od", k)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IfIndex < out[j].IfIndex })
	return out
}

func collectOSPF(walkCol colWalker, d *Device) []OSPFNeighbor {
	states := walkCol(oidOspfNbrState, "ospfNbrState")
	rids := walkCol(oidOspfNbrRtrID, "ospfNbrRtrId")
	var out []OSPFNeighbor
	for idx, vb := range states {
		parts, err := snmp.SplitIndex(idx)
		if err != nil || len(parts) != 5 {
			continue
		}
		n := OSPFNeighbor{Address: net.IPv4(byte(parts[0]), byte(parts[1]), byte(parts[2]), byte(parts[3])).String()}
		s, _ := vb.Number()
		n.State = ospfStateNames[s]
		if r, ok := rids[idx]; ok {
			n.RouterID, _ = r.IPv4()
		}
		// Which of our interfaces faces this neighbor? The one whose subnet contains it.
		for _, a := range d.Addresses {
			if _, nw, err := net.ParseCIDR(a.Network); err == nil && a.Prefix < 32 && nw.Contains(net.ParseIP(n.Address)) {
				n.IfIndex, n.Port = a.IfIndex, d.label(a.IfIndex)
			}
		}
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return ipLess(out[i].Address, out[j].Address) })
	return out
}
