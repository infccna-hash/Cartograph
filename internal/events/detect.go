package events

import (
	"fmt"
	"sort"
	"strings"

	"github.com/infccna-hash/Cartograph/internal/collect"
	"github.com/infccna-hash/Cartograph/internal/diff"
	"github.com/infccna-hash/Cartograph/internal/rundir"
	"github.com/infccna-hash/Cartograph/internal/topology"
)

// Event kinds. Each one is a change between two consecutive runs.
const (
	KindDeviceUnreachable = "device-unreachable" // answered SNMP before, not now
	KindDeviceRecovered   = "device-recovered"
	KindDeviceRestarted   = "device-restarted" // sysUpTime went backwards
	KindInterfaceDown     = "interface-down"   // oper up -> down, admin still up
	KindInterfaceShutdown = "interface-shutdown"
	KindInterfaceUp       = "interface-up"
	KindNeighborLost      = "neighbor-lost" // an LLDP/CDP link disappeared
	KindNeighborNew       = "neighbor-new"
	KindLinkDegraded      = "link-degraded" // verified -> reported: one side stopped confirming
	KindOSPFDown          = "ospf-adjacency-down"
	KindOSPFUp            = "ospf-adjacency-up"
	KindErrors            = "errors-increasing"
	KindHostUnreachable   = "host-unreachable"
	KindHostMoved         = "host-moved"
	KindSTPChange         = "stp-topology-change"
	KindAddressChanged    = "address-changed"
	KindMTUChanged        = "mtu-changed"
	KindBaselineDeviation = "baseline-deviation"
	KindBaselineRestored  = "baseline-restored"
)

// ErrorThreshold: new interface errors between two runs above which we
// raise an event. A few errors happen on healthy links; hundreds do not.
const ErrorThreshold = 10

// Detect compares two runs of the same network and returns what changed,
// most severe first. baseline (optional) is a topology the operator accepted
// as "how the network should look".
func Detect(prev, cur *rundir.Run, baseline *topology.Topology) []Event {
	d := &detector{prev: prev, cur: cur, at: cur.Topology.GeneratedAt, run: runID(cur)}
	d.devices()
	d.interfaces()
	d.links()
	d.ospf()
	d.counters()
	d.hosts()
	if baseline != nil {
		d.baseline(baseline)
	}
	sort.SliceStable(d.out, func(i, j int) bool {
		if r := rank(d.out[i].Severity) - rank(d.out[j].Severity); r != 0 {
			return r < 0
		}
		return d.out[i].Key < d.out[j].Key
	})
	if d.out == nil {
		d.out = []Event{}
	}
	return d.out
}

type detector struct {
	prev, cur *rundir.Run
	at, run   string
	out       []Event
}

func rank(sev string) int {
	switch sev {
	case SevCritical:
		return 0
	case SevWarning:
		return 1
	}
	return 2
}

func runID(r *rundir.Run) string {
	if r.Dir != "" {
		parts := strings.Split(strings.TrimRight(r.Dir, "/"), "/")
		return parts[len(parts)-1]
	}
	return r.Topology.GeneratedAt
}

func (d *detector) add(kind, sev string, dev *topology.Device, subject, summary, before, after string, ev ...topology.Evidence) {
	e := Event{
		Key:  strings.Join([]string{kind, dev.ID, subject, d.run}, "|"),
		Kind: kind, Severity: sev, Device: dev.ID, DeviceName: dev.Name, Subject: subject,
		Summary: summary, ObservedAt: d.at, Before: before, After: after, Evidence: ev,
	}
	if e.Evidence == nil {
		e.Evidence = []topology.Evidence{}
	}
	d.out = append(d.out, e)
}

func devMap(t *topology.Topology) map[string]*topology.Device {
	m := map[string]*topology.Device{}
	for i := range t.Devices {
		m[t.Devices[i].ID] = &t.Devices[i]
	}
	return m
}

// snap finds the raw SNMP snapshot of a device in a run (by its management IP).
func snap(r *rundir.Run, dev *topology.Device) *collect.Device {
	for _, s := range r.Devices {
		if s.Target == dev.ManagementIP {
			return s
		}
	}
	return nil
}

func (d *detector) ev(r *rundir.Run, dev *topology.Device, detail string) topology.Evidence {
	src := "snmp:" + dev.ManagementIP
	at := r.Topology.GeneratedAt
	if s := snap(r, dev); s != nil {
		at = s.ObservedAt
	}
	return topology.Evidence{Source: src, ObservedAt: at, Detail: detail}
}

// --- devices ----------------------------------------------------------------

func (d *detector) devices() {
	pd, cd := devMap(d.prev.Topology), devMap(d.cur.Topology)
	for id, p := range pd {
		if p.Kind != "network-device" {
			continue
		}
		c := cd[id]
		switch {
		case p.Status == topology.StatusVerified && (c == nil || c.Status != topology.StatusVerified):
			now := "not seen at all"
			var evs []topology.Evidence
			evs = append(evs, d.ev(d.prev, p, "answered SNMP in the previous run"))
			if c != nil {
				now = "only " + c.Status + " (named by neighbors)"
				for _, n := range c.Notes {
					if strings.Contains(n, "SNMP") {
						evs = append(evs, topology.Evidence{Source: "snmp:" + p.ManagementIP, ObservedAt: d.at, Detail: n})
					}
				}
			}
			evs = append(evs, topology.Evidence{Source: "snmp:" + p.ManagementIP, ObservedAt: d.at,
				Detail: "no SNMP answer at " + p.ManagementIP + " in this run"})
			d.add(KindDeviceUnreachable, SevCritical, p, "", p.Name+" stopped answering SNMP: "+now, p.Status, statusOf(c), evs...)
		case p.Status != topology.StatusVerified && c != nil && c.Status == topology.StatusVerified:
			d.add(KindDeviceRecovered, SevInfo, c, "", c.Name+" answers SNMP again", p.Status, c.Status,
				d.ev(d.cur, c, "answered SNMP in this run"))
		}
	}
	for id, c := range cd {
		p := pd[id]
		if p == nil || c.Kind != "network-device" {
			continue
		}
		ps, cs := snap(d.prev, p), snap(d.cur, c)
		if ps == nil || cs == nil {
			continue
		}
		pu, _ := ps.SysUpTime.Value.(float64)
		cu, _ := cs.SysUpTime.Value.(float64)
		if pv, ok := ps.SysUpTime.Value.(uint64); ok {
			pu = float64(pv)
		}
		if cv, ok := cs.SysUpTime.Value.(uint64); ok {
			cu = float64(cv)
		}
		if pu > 0 && cu > 0 && cu < pu {
			d.add(KindDeviceRestarted, SevWarning, c, "", fmt.Sprintf("%s restarted (uptime went from %s to %s)", c.Name, ticks(pu), ticks(cu)),
				ticks(pu), ticks(cu), d.ev(d.cur, c, "sysUpTime is lower than in the previous run"))
		}
	}
}

func statusOf(d *topology.Device) string {
	if d == nil {
		return "absent"
	}
	return d.Status
}

func ticks(t float64) string {
	s := int(t / 100)
	return fmt.Sprintf("%dd%02dh%02dm", s/86400, s%86400/3600, s%3600/60)
}

// --- interfaces ---------------------------------------------------------------

func (d *detector) interfaces() {
	pd, cd := devMap(d.prev.Topology), devMap(d.cur.Topology)
	for _, id := range sortedIDs(cd) {
		c, p := cd[id], pd[id]
		if p == nil || c.Status != topology.StatusVerified || p.Status != topology.StatusVerified {
			continue // unreachable devices are reported once, as device-unreachable
		}
		pi := map[string]topology.Interface{}
		for _, i := range p.Interfaces {
			pi[i.Name] = i
		}
		for _, ci := range c.Interfaces {
			pr, ok := pi[ci.Name]
			if !ok {
				continue
			}
			switch {
			case pr.Admin == "up" && ci.Admin == "down":
				d.add(KindInterfaceShutdown, SevWarning, c, ci.Name, fmt.Sprintf("%s %s was shut down (admin down)", c.Name, ci.Name),
					"admin up", "admin down", d.ev(d.cur, c, ci.Name+" ifAdminStatus = down (configured shutdown)"))
			case pr.Oper == "up" && ci.Oper != "up" && ci.Admin == "up":
				d.add(KindInterfaceDown, SevCritical, c, ci.Name, fmt.Sprintf("%s %s went down (%s) while still enabled", c.Name, ci.Name, ci.Oper),
					"oper up", "oper "+ci.Oper, d.ev(d.cur, c, ci.Name+" ifOperStatus = "+ci.Oper+", ifAdminStatus = up"))
			case pr.Oper != "up" && ci.Oper == "up":
				d.add(KindInterfaceUp, SevInfo, c, ci.Name, fmt.Sprintf("%s %s came up", c.Name, ci.Name),
					"oper "+pr.Oper, "oper up", d.ev(d.cur, c, ci.Name+" ifOperStatus = up"))
			}
			if strings.Join(pr.IPs, ",") != strings.Join(ci.IPs, ",") && (len(pr.IPs) > 0 || len(ci.IPs) > 0) {
				d.add(KindAddressChanged, SevWarning, c, ci.Name, fmt.Sprintf("%s %s address changed from %s to %s", c.Name, ci.Name, orNone(pr.IPs), orNone(ci.IPs)),
					orNone(pr.IPs), orNone(ci.IPs), d.ev(d.cur, c, "ipAddrTable for "+ci.Name))
			}
			if pr.MTU != 0 && ci.MTU != 0 && pr.MTU != ci.MTU {
				d.add(KindMTUChanged, SevWarning, c, ci.Name, fmt.Sprintf("%s %s MTU changed from %d to %d", c.Name, ci.Name, pr.MTU, ci.MTU),
					fmt.Sprint(pr.MTU), fmt.Sprint(ci.MTU), d.ev(d.cur, c, fmt.Sprintf("ifMtu of %s = %d", ci.Name, ci.MTU)))
			}
		}
	}
}

func orNone(ips []string) string {
	if len(ips) == 0 {
		return "none"
	}
	return strings.Join(ips, ",")
}

// --- links, hosts, STP (from the topology diff) --------------------------------

func (d *detector) links() {
	pd, cd := devMap(d.prev.Topology), devMap(d.cur.Topology)
	names := func(l topology.Link) string {
		n := func(id string) string {
			if x := cd[id]; x != nil {
				return x.Name
			}
			if x := pd[id]; x != nil {
				return x.Name
			}
			return id
		}
		return fmt.Sprintf("%s %s <-> %s %s", n(l.A.Device), l.A.Port, n(l.B.Device), l.B.Port)
	}
	pl, cl := map[string]topology.Link{}, map[string]topology.Link{}
	for _, l := range d.prev.Topology.Links {
		pl[l.ID] = l
	}
	for _, l := range d.cur.Topology.Links {
		cl[l.ID] = l
	}
	anchor := func(l topology.Link) *topology.Device {
		for _, id := range []string{l.A.Device, l.B.Device} {
			if x := cd[id]; x != nil && x.Kind == "network-device" {
				return x
			}
			if x := pd[id]; x != nil && x.Kind == "network-device" {
				return x
			}
		}
		return &topology.Device{ID: l.A.Device, Name: l.A.Device}
	}
	for _, c := range diff.Compare(d.prev.Topology, d.cur.Topology).Changes {
		if c.Element != "link" {
			continue
		}
		switch c.Kind {
		case diff.Removed:
			l := pl[c.ID]
			if l.Status == topology.StatusInferred {
				continue // host placement: handled as host-unreachable / host-moved
			}
			d.add(KindNeighborLost, SevWarning, anchor(l), c.ID, "link "+names(l)+" is no longer reported by LLDP/CDP",
				l.Status, "absent", topology.Evidence{Source: "lldp/cdp", ObservedAt: d.at,
					Detail: "no neighbor entry for this link in this run (it was " + l.Status + " before)"})
		case diff.Added:
			l := cl[c.ID]
			if l.Status == topology.StatusInferred {
				continue
			}
			d.add(KindNeighborNew, SevInfo, anchor(l), c.ID, "new link "+names(l), "absent", l.Status, l.Evidence...)
		case diff.StatusChanged:
			l, p := cl[c.ID], pl[c.ID]
			if p.STPBlocked != l.STPBlocked {
				d.add(KindSTPChange, SevWarning, anchor(l), c.ID, "spanning tree changed on "+names(l)+": "+c.Before+" -> "+c.After,
					c.Before, c.After, topology.Evidence{Source: "snmp:dot1dStpPortState", ObservedAt: d.at, Detail: strings.Join(l.Notes, "; ")})
			} else if p.Status == topology.StatusVerified && l.Status == topology.StatusReported {
				d.add(KindLinkDegraded, SevWarning, anchor(l), c.ID, "link "+names(l)+" is now confirmed by one side only",
					p.Status, l.Status, l.Evidence...)
			}
		case diff.Moved:
			l := cl[c.ID]
			host := l.A.Device
			if cd[host] == nil || cd[host].Kind != "host" {
				host = l.B.Device
			}
			if h := cd[host]; h != nil {
				d.add(KindHostMoved, SevInfo, h, c.ID, c.Detail, c.Before, c.After, l.Evidence...)
			}
		}
	}
}

func (d *detector) hosts() {
	pd, cd := devMap(d.prev.Topology), devMap(d.cur.Topology)
	icmp := func(dev *topology.Device) bool {
		for _, e := range dev.Evidence {
			if strings.HasPrefix(e.Source, "icmp:") {
				return true
			}
		}
		return false
	}
	for _, id := range sortedIDs(pd) {
		p := pd[id]
		if p.Kind != "host" || !icmp(p) {
			continue
		}
		if c := cd[id]; c == nil || !icmp(c) {
			last := "no longer seen at all"
			if c != nil {
				last = "still in an ARP cache (stale entries last for hours), but no ping reply"
			}
			d.add(KindHostUnreachable, SevWarning, p, p.ManagementIP, p.Name+" stopped answering ping: "+last,
				"replied", "silent", topology.Evidence{Source: "icmp:" + p.ManagementIP, ObservedAt: d.at, Detail: "no ICMP echo reply in this run"})
		}
	}
}

// --- OSPF ---------------------------------------------------------------------

func (d *detector) ospf() {
	pd, cd := devMap(d.prev.Topology), devMap(d.cur.Topology)
	for _, id := range sortedIDs(pd) {
		p, c := pd[id], cd[id]
		if p.Kind != "network-device" || c == nil || c.Status != topology.StatusVerified {
			continue
		}
		now := map[string]topology.OSPFPeer{}
		for _, n := range c.OSPF {
			now[n.Address] = n
		}
		for _, n := range p.OSPF {
			if n.State != "full" {
				continue
			}
			cn, ok := now[n.Address]
			if ok && cn.State == "full" {
				continue
			}
			after := "gone from the neighbor table"
			if ok {
				after = "stuck in " + cn.State
			}
			d.add(KindOSPFDown, SevCritical, c, n.Address,
				fmt.Sprintf("%s lost its OSPF adjacency with %s (router %s) on %s: %s", c.Name, n.Address, n.RouterID, orDash(n.Port), after),
				"full", strings.TrimPrefix(after, "stuck in "), d.ev(d.cur, c, "ospfNbrTable: neighbor "+n.Address+" "+after))
		}
		was := map[string]string{}
		for _, n := range p.OSPF {
			was[n.Address] = n.State
		}
		for _, n := range c.OSPF {
			if n.State == "full" && was[n.Address] != "full" {
				d.add(KindOSPFUp, SevInfo, c, n.Address, fmt.Sprintf("%s formed a full OSPF adjacency with %s", c.Name, n.Address),
					orDash(was[n.Address]), "full", d.ev(d.cur, c, "ospfNbrTable: neighbor "+n.Address+" full"))
			}
		}
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// --- counters -------------------------------------------------------------------

// NETWORKING NOTE: input errors are usually physical: a bad cable, a dirty
// fiber, electrical noise, or a duplex mismatch (one side full, the other
// half duplex: late collisions and CRC errors). Output errors are rarer.
func (d *detector) counters() {
	pd, cd := devMap(d.prev.Topology), devMap(d.cur.Topology)
	for _, id := range sortedIDs(cd) {
		c, p := cd[id], pd[id]
		if p == nil || c.Kind != "network-device" {
			continue
		}
		ps, cs := snap(d.prev, p), snap(d.cur, c)
		if ps == nil || cs == nil {
			continue
		}
		pu, cu := uptime(ps), uptime(cs)
		if cu < pu {
			continue // restarted: counters were reset, a difference means nothing
		}
		before := map[int]collect.Counters{}
		for _, x := range ps.Counters {
			before[x.IfIndex] = x
		}
		labels := map[int]string{}
		for _, i := range cs.Interfaces {
			labels[i.IfIndex] = i.Label()
		}
		for _, x := range cs.Counters {
			b, ok := before[x.IfIndex]
			if !ok || x.InErrors < b.InErrors || x.OutErrors < b.OutErrors {
				continue // new interface, or counters cleared
			}
			in, out := x.InErrors-b.InErrors, x.OutErrors-b.OutErrors
			if in+out <= ErrorThreshold {
				continue
			}
			secs := float64(cu-pu) / 100
			d.add(KindErrors, SevWarning, c, labels[x.IfIndex],
				fmt.Sprintf("%s %s: %d input and %d output errors in %.0f s", c.Name, labels[x.IfIndex], in, out, secs),
				fmt.Sprintf("in %d / out %d", b.InErrors, b.OutErrors), fmt.Sprintf("in %d / out %d", x.InErrors, x.OutErrors),
				topology.Evidence{Source: "snmp:" + cs.Target + ":ifInErrors", ObservedAt: cs.ObservedAt,
					Detail: fmt.Sprintf("ifInErrors %d -> %d, ifOutErrors %d -> %d", b.InErrors, x.InErrors, b.OutErrors, x.OutErrors)})
		}
	}
}

func uptime(s *collect.Device) uint64 {
	switch v := s.SysUpTime.Value.(type) {
	case uint64:
		return v
	case float64:
		return uint64(v)
	}
	return 0
}

// --- baseline -------------------------------------------------------------------

// NETWORKING NOTE: the baseline is the "should" of the digital twin. The
// operator saves a topology they checked by hand as baseline.json. Every run
// is compared with it; a deviation is raised once, when it appears, and a
// "restored" event when it goes away.
func (d *detector) baseline(base *topology.Topology) {
	prevDev := deviations(base, d.prev.Topology)
	curDev := deviations(base, d.cur.Topology)
	anchor := &topology.Device{ID: "baseline", Name: "baseline"}
	for _, k := range sortedKeys(curDev) {
		if _, was := prevDev[k]; !was {
			c := curDev[k]
			d.add(KindBaselineDeviation, SevWarning, anchor, c.ID, "differs from the baseline: "+c.Detail, c.Before, c.After,
				topology.Evidence{Source: "baseline", ObservedAt: d.at, Detail: c.Kind + " " + c.Element + " " + c.ID})
		}
	}
	for _, k := range sortedKeys(prevDev) {
		if _, still := curDev[k]; !still {
			c := prevDev[k]
			d.add(KindBaselineRestored, SevInfo, anchor, c.ID, "matches the baseline again: "+c.Detail, c.After, c.Before,
				topology.Evidence{Source: "baseline", ObservedAt: d.at, Detail: "deviation resolved"})
		}
	}
}

func deviations(base, t *topology.Topology) map[string]diff.Change {
	out := map[string]diff.Change{}
	for _, c := range diff.Compare(base, t).Changes {
		out[c.Kind+"|"+c.Element+"|"+c.ID+"|"+c.After] = c
	}
	return out
}

func sortedIDs(m map[string]*topology.Device) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedKeys(m map[string]diff.Change) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
