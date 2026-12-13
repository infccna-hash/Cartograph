// Package diagnose explains events: from "what changed" to "the most likely
// cause, the evidence for it, what it affects, and what to check or do".
//
// This is autonomy level 2-4 from the charter (Understand, Investigate,
// Recommend). It never acts: every recommendation is for the administrator.
//
// Rules are written as plain Go, one function per failure pattern, so each
// conclusion can be read, tested and argued with. A rule:
//
//  1. looks for its symptom in the events,
//  2. checks the current state for what would confirm or rule it out,
//  3. claims the events it explains (so one root cause is reported once,
//     not as five separate problems),
//  4. says how confident it is and why.
package diagnose

import (
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/infccna-hash/Cartograph/internal/events"
	"github.com/infccna-hash/Cartograph/internal/rundir"
	"github.com/infccna-hash/Cartograph/internal/topology"
)

// Confidence levels.
const (
	High   = "high"   // the evidence matches this cause and rules out the usual alternatives
	Medium = "medium" // the evidence fits, but some alternatives cannot be ruled out from here
	Low    = "low"    // a lead worth checking, not a conclusion
)

// Diagnosis is one explained problem.
type Diagnosis struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Severity    string   `json:"severity"`
	Confidence  string   `json:"confidence"`
	Explanation string   `json:"explanation"`
	Devices     []string `json:"devices"` // device IDs involved
	// Symptoms are the events this diagnosis explains (their keys).
	Symptoms []string            `json:"symptoms"`
	Evidence []topology.Evidence `json:"evidence"`
	// RuledOut lists the alternatives that were checked and excluded, and why.
	RuledOut []string `json:"ruled_out,omitempty"`
	Impact   Impact   `json:"impact"`
	// Verify are read-only commands to confirm the diagnosis by hand.
	Verify []string `json:"verify,omitempty"`
	// Recommendations are actions for the administrator. Cartograph does not
	// perform them.
	Recommendations []string `json:"recommendations"`
}

// Impact says who is affected.
type Impact struct {
	CutOff  []string `json:"cut_off"` // names of devices/hosts no longer reachable from the collector
	Summary string   `json:"summary"`
}

// Input is what the rules look at.
type Input struct {
	Prev, Cur *rundir.Run
	Events    []events.Event
}

type engine struct {
	in      Input
	prev    map[string]*topology.Device
	cur     map[string]*topology.Device
	claimed map[string]bool // event keys already explained
	out     []Diagnosis
}

// Run applies every rule and returns the diagnoses, most severe first.
// Events no rule could explain are returned as low-confidence "unexplained"
// diagnoses rather than dropped: the operator must see them.
func Run(in Input) []Diagnosis {
	e := &engine{in: in, prev: devMap(in.Prev.Topology), cur: devMap(in.Cur.Topology), claimed: map[string]bool{}}
	// Order matters: broad causes first, so they claim the events they explain.
	e.deviceDown()
	e.adminShutdown()
	e.linkDown()
	e.ospfMTU()
	e.ospfSubnet()
	e.ospfOther()
	e.interfaceErrors()
	e.hostUnreachable()
	e.staticChecks()
	e.unexplained()
	sort.SliceStable(e.out, func(i, j int) bool {
		if a, b := rank(e.out[i].Severity), rank(e.out[j].Severity); a != b {
			return a < b
		}
		return e.out[i].ID < e.out[j].ID
	})
	if e.out == nil {
		e.out = []Diagnosis{}
	}
	return e.out
}

func rank(s string) int {
	switch s {
	case events.SevCritical:
		return 0
	case events.SevWarning:
		return 1
	}
	return 2
}

func devMap(t *topology.Topology) map[string]*topology.Device {
	m := map[string]*topology.Device{}
	if t == nil {
		return m
	}
	for i := range t.Devices {
		m[t.Devices[i].ID] = &t.Devices[i]
	}
	return m
}

// find returns unclaimed events matching kind (and optional device/subject).
func (e *engine) find(kind, device, subject string) []events.Event {
	var out []events.Event
	for _, ev := range e.in.Events {
		if ev.Kind == kind && !e.claimed[ev.Key] && (device == "" || ev.Device == device) && (subject == "" || ev.Subject == subject) {
			out = append(out, ev)
		}
	}
	return out
}

func (e *engine) claim(d *Diagnosis, evs ...events.Event) {
	for _, ev := range evs {
		if !e.claimed[ev.Key] {
			e.claimed[ev.Key] = true
			d.Symptoms = append(d.Symptoms, ev.Key)
			d.Evidence = append(d.Evidence, ev.Evidence...)
		}
	}
}

func (e *engine) name(id string) string {
	if d := e.cur[id]; d != nil {
		return d.Name
	}
	if d := e.prev[id]; d != nil {
		return d.Name
	}
	return id
}

// linkAt returns the previous-run link that has device/port as one end.
func (e *engine) linkAt(device, port string) (topology.Link, topology.Endpoint, bool) {
	for _, l := range e.in.Prev.Topology.Links {
		if l.A.Device == device && topology.CanonicalPort(l.A.Port) == topology.CanonicalPort(port) {
			return l, l.B, true
		}
		if l.B.Device == device && topology.CanonicalPort(l.B.Port) == topology.CanonicalPort(port) {
			return l, l.A, true
		}
	}
	return topology.Link{}, topology.Endpoint{}, false
}

func iface(d *topology.Device, port string) *topology.Interface {
	if d == nil {
		return nil
	}
	for i := range d.Interfaces {
		if topology.CanonicalPort(d.Interfaces[i].Name) == topology.CanonicalPort(port) {
			return &d.Interfaces[i]
		}
	}
	return nil
}

// ownerOfIP finds which device had an address configured (previous run).
func (e *engine) ownerOfIP(ip string) (string, string) {
	for _, d := range e.in.Prev.Topology.Devices {
		for _, i := range d.Interfaces {
			for _, cidr := range i.IPs {
				if strings.SplitN(cidr, "/", 2)[0] == ip {
					return d.ID, i.Name
				}
			}
		}
	}
	return "", ""
}

func (e *engine) add(d Diagnosis) {
	if d.Recommendations == nil {
		d.Recommendations = []string{}
	}
	if d.Evidence == nil {
		d.Evidence = []topology.Evidence{}
	}
	if d.Symptoms == nil {
		d.Symptoms = []string{}
	}
	sort.Strings(d.Devices)
	e.out = append(e.out, d)
}

// --- Rule 1: a whole device is down ------------------------------------------

// NETWORKING NOTE: when a switch loses power, every neighbor sees its port
// to that switch go down at the same moment. When only SNMP stops (ACL,
// changed community, overloaded CPU), the neighbors' ports stay up. That
// difference is the evidence that separates "device down" from "management
// problem".
func (e *engine) deviceDown() {
	for _, ev := range e.find(events.KindDeviceUnreachable, "", "") {
		id := ev.Device
		var facing []events.Event // neighbor ports toward this device that went down
		var stillUp []string
		for _, l := range e.in.Prev.Topology.Links {
			var far topology.Endpoint
			switch id {
			case l.A.Device:
				far = l.B
			case l.B.Device:
				far = l.A
			default:
				continue
			}
			if e.cur[far.Device] == nil || e.cur[far.Device].Status != topology.StatusVerified {
				continue
			}
			if down := e.find(events.KindInterfaceDown, far.Device, iname(e.cur[far.Device], far.Port)); len(down) > 0 {
				facing = append(facing, down...)
			} else if i := iface(e.cur[far.Device], far.Port); i != nil && i.Oper == "up" {
				stillUp = append(stillUp, e.name(far.Device)+" "+far.Port)
			}
		}
		d := Diagnosis{ID: "device-down|" + id, Severity: events.SevCritical, Devices: []string{id}}
		e.claim(&d, ev)
		e.claim(&d, facing...)
		if len(facing) > 0 && len(stillUp) == 0 {
			d.Title = e.name(id) + " is down (power, crash or hardware)"
			d.Confidence = High
			d.Explanation = fmt.Sprintf("%s stopped answering SNMP, and at the same time every neighbor port facing it went down (%d port(s)). "+
				"A device that is only unreachable over SNMP keeps its links up; links dropping together mean the device itself stopped.", e.name(id), len(facing))
			d.RuledOut = []string{"SNMP-only problem (ACL, community, CPU): ruled out, the neighbors' links to it went down too"}
			d.Recommendations = []string{
				"Check power and console of " + e.name(id) + " (in GNS3: is the node running?)",
				"After it is back, check its log for the reason (show logging, show version for the last reload cause)",
			}
		} else {
			d.Title = e.name(id) + " stopped answering SNMP but its links are up"
			d.Confidence = Medium
			d.Explanation = "The device no longer answers SNMP, but its neighbors still see their ports toward it up (" + strings.Join(stillUp, ", ") +
				"). The device is probably running; its management plane is not answering us."
			d.RuledOut = []string{"power loss: ruled out, links toward it are still up"}
			d.Recommendations = []string{
				"Check the SNMP ACL and community/user on " + e.name(id) + " (show run | include snmp)",
				"Check its CPU (show processes cpu sorted) and whether a recent change touched management access",
			}
		}
		if p := e.prev[id]; p != nil && p.ManagementIP != "" {
			d.Verify = append(d.Verify, "ping "+p.ManagementIP)
		}
		d.Verify = append(d.Verify, "show cdp neighbors / show lldp neighbors   (on its neighbors)")
		// Everything this device's death explains: its neighbor links, OSPF
		// adjacencies toward its addresses, hosts behind it.
		for _, nl := range e.find(events.KindNeighborLost, "", "") {
			if strings.Contains(nl.Subject, id+"/") {
				e.claim(&d, nl)
			}
		}
		for _, o := range e.find(events.KindOSPFDown, "", "") {
			if owner, _ := e.ownerOfIP(o.Subject); owner == id {
				e.claim(&d, o)
			}
			// An adjacency formed across this switch (both routers on its LAN) dies with it too.
			if e.adjacencyThrough(o, id) {
				e.claim(&d, o)
			}
		}
		d.Impact = e.impact(func(l topology.Link) bool { return l.A.Device == id || l.B.Device == id }, id)
		for _, h := range e.find(events.KindHostUnreachable, "", "") {
			for _, n := range d.Impact.CutOff {
				if n == h.DeviceName {
					e.claim(&d, h)
				}
			}
		}
		e.add(d)
	}
}

// adjacencyThrough: was this OSPF neighbor reached over a LAN that the failed
// switch carried? (both routers' ports for that subnet sit behind the switch)
func (e *engine) adjacencyThrough(o events.Event, sw string) bool {
	dev := e.prev[o.Device]
	if dev == nil {
		return false
	}
	for _, n := range dev.OSPF {
		if n.Address != o.Subject || n.Port == "" {
			continue
		}
		if _, far, ok := e.linkAt(o.Device, n.Port); ok && far.Device == sw {
			return true
		}
		owner, port := e.ownerOfIP(n.Address)
		if _, far, ok := e.linkAt(owner, port); ok && far.Device == sw {
			return true
		}
	}
	return false
}

func iname(d *topology.Device, port string) string {
	if i := iface(d, port); i != nil {
		return i.Name
	}
	return port
}

// impact estimates who is cut off by a failure.
//
// It rebuilds the PREVIOUS run's topology as a graph, removes the failed
// link(s) and device, and walks the graph from the collector (the place we
// observe from). Devices reachable before but not after are cut off.
//
// NETWORKING NOTE: this is a physical-connectivity estimate. It knows the
// cables, not the routing tables: a path that exists physically may still be
// unused if routing or STP does not converge onto it. The summary says so.
func (e *engine) impact(cut func(topology.Link) bool, removedDevice string) Impact {
	t := e.in.Prev.Topology
	root := t.Collector
	if root == "" {
		for _, d := range t.Devices {
			if d.Status == topology.StatusVerified {
				root = d.ID
				break
			}
		}
	}
	if root == "" || root == removedDevice {
		return Impact{CutOff: []string{}, Summary: "impact unknown: no observation point to measure from"}
	}
	reach := func(withCut bool) map[string]bool {
		adj := map[string][]string{}
		for _, l := range t.Links {
			if withCut && cut(l) {
				continue
			}
			if withCut && removedDevice != "" && (l.A.Device == removedDevice || l.B.Device == removedDevice) {
				continue
			}
			adj[l.A.Device] = append(adj[l.A.Device], l.B.Device)
			adj[l.B.Device] = append(adj[l.B.Device], l.A.Device)
		}
		// Segments (shared subnets) are NOT used as edges: they are inferred
		// from addresses, and a subnet stays "shared" on paper even when the
		// switch that carried it is dead.
		seen := map[string]bool{root: true}
		queue := []string{root}
		for len(queue) > 0 {
			n := queue[0]
			queue = queue[1:]
			for _, m := range adj[n] {
				if !seen[m] {
					seen[m] = true
					queue = append(queue, m)
				}
			}
		}
		return seen
	}
	before, after := reach(false), reach(true)
	cutOff := []string{}
	for id := range before {
		if !after[id] && id != removedDevice {
			cutOff = append(cutOff, e.name(id))
		}
	}
	sort.Strings(cutOff)
	if len(cutOff) == 0 {
		return Impact{CutOff: cutOff, Summary: "no device cut off: a redundant physical path exists (routing must still converge onto it)"}
	}
	return Impact{CutOff: cutOff, Summary: fmt.Sprintf("%d device(s) cut off from the collector: %s (estimate from physical links)", len(cutOff), strings.Join(cutOff, ", "))}
}

// --- Rule 2: an interface was shut down by configuration ------------------------

func (e *engine) adminShutdown() {
	for _, ev := range e.find(events.KindInterfaceShutdown, "", "") {
		d := Diagnosis{
			ID: "admin-shutdown|" + ev.Device + "|" + ev.Subject, Severity: events.SevWarning, Confidence: High,
			Title:   fmt.Sprintf("%s %s was shut down by configuration", ev.DeviceName, ev.Subject),
			Devices: []string{ev.Device},
			Explanation: "ifAdminStatus changed from up to down: someone (or an automation) entered \"shutdown\" on this interface. " +
				"Nothing failed physically; the far end and everything that ran over the link went down as a consequence.",
			RuledOut: []string{"cable or hardware failure: ruled out, the interface is administratively down, not just operationally"},
		}
		e.claim(&d, ev)
		l, far, ok := e.linkAt(ev.Device, ev.Subject)
		if ok {
			d.Devices = append(d.Devices, far.Device)
			e.claim(&d, e.find(events.KindInterfaceDown, far.Device, iname(e.cur[far.Device], far.Port))...)
			e.claim(&d, e.find(events.KindNeighborLost, "", l.ID)...)
			e.claimOSPFOnLink(&d, ev.Device, ev.Subject, far)
			d.Impact = e.impact(func(x topology.Link) bool { return x.ID == l.ID }, "")
		}
		d.Verify = []string{fmt.Sprintf("show running-config interface %s   (on %s)", ev.Subject, ev.DeviceName), "show logging | include " + ev.Subject}
		d.Recommendations = []string{
			"Find out whether the shutdown was planned (change ticket, show logging, who was logged in)",
			fmt.Sprintf("If it was not planned: on %s, interface %s, no shutdown", ev.DeviceName, ev.Subject),
		}
		e.add(d)
	}
}

func (e *engine) claimOSPFOnLink(d *Diagnosis, dev, port string, far topology.Endpoint) {
	for _, o := range e.find(events.KindOSPFDown, "", "") {
		owner, oport := e.ownerOfIP(o.Subject)
		if (o.Device == dev && owner == far.Device) || (o.Device == far.Device && owner == dev) {
			_ = oport
			e.claim(d, o)
		}
	}
}

// --- Rule 3: a link failed physically ------------------------------------------

// NETWORKING NOTE: both ends going operationally down while both stay
// administratively up is the signature of the physical path: cable, optic,
// port, or (in GNS3) the virtual link. If only ONE end went down, suspect
// that end's port or a one-way fiber fault instead.
func (e *engine) linkDown() {
	for _, ev := range e.find(events.KindInterfaceDown, "", "") {
		if e.claimed[ev.Key] {
			continue
		}
		l, far, ok := e.linkAt(ev.Device, ev.Subject)
		if !ok {
			continue
		}
		other := e.find(events.KindInterfaceDown, far.Device, iname(e.cur[far.Device], far.Port))
		d := Diagnosis{
			ID: "link-down|" + l.ID, Severity: events.SevCritical, Devices: []string{ev.Device, far.Device},
			Title: fmt.Sprintf("Link %s %s <-> %s %s is down", ev.DeviceName, ev.Subject, e.name(far.Device), far.Port),
		}
		e.claim(&d, ev)
		e.claim(&d, other...)
		if len(other) > 0 {
			d.Confidence = High
			d.Explanation = "Both ends went operationally down at the same time while both are still administratively up. " +
				"This is the physical path: the cable, a port, or the virtual link in GNS3."
			d.RuledOut = []string{"configuration shutdown: ruled out, both ends are admin up", "one device failing: ruled out, both devices still answer SNMP"}
		} else {
			d.Confidence = Medium
			d.Explanation = "This end went down; the far end could not be checked or did not change. Suspect this port or the cable."
		}
		e.claim(&d, e.find(events.KindNeighborLost, "", l.ID)...)
		e.claimOSPFOnLink(&d, ev.Device, ev.Subject, far)
		d.Impact = e.impact(func(x topology.Link) bool { return x.ID == l.ID }, "")
		d.Verify = []string{
			fmt.Sprintf("show interfaces %s   (on %s: look at 'line protocol' and the last input/output)", ev.Subject, ev.DeviceName),
			"show ip ospf neighbor   (on both routers)",
		}
		d.Recommendations = []string{
			"Check the cable / the GNS3 link between the two ports; reseat or replace it",
			"If the link stays down with a known-good cable, test each port with a loopback or move to a spare port",
		}
		e.add(d)
	}
}

// --- Rules 4-6: OSPF adjacency lost while the link is up --------------------------

// NETWORKING NOTE: OSPF routers exchange their database descriptions in
// packets sized to the interface MTU. With different MTUs, the router with
// the smaller MTU drops the bigger packets, and the adjacency sticks in
// EXSTART/EXCHANGE forever. Both ends must agree (or use ip ospf mtu-ignore,
// which hides the problem rather than fixing it).
func (e *engine) ospfMTU() {
	for _, ev := range e.find(events.KindOSPFDown, "", "") {
		if e.claimed[ev.Key] || (ev.After != "exchangeStart" && ev.After != "exchange") {
			continue
		}
		local, remote, ok := e.ospfLink(ev)
		if !ok || local.MTU == 0 || remote.MTU == 0 || local.MTU == remote.MTU {
			continue
		}
		peer, _ := e.ownerOfIP(ev.Subject)
		d := Diagnosis{
			ID: "ospf-mtu|" + pairID(ev.Device, peer), Severity: events.SevCritical, Confidence: High,
			Title:   fmt.Sprintf("OSPF MTU mismatch between %s and %s", ev.DeviceName, e.name(peer)),
			Devices: []string{ev.Device, peer},
			Explanation: fmt.Sprintf("The OSPF adjacency is stuck in %s and the two interfaces have different MTUs (%s %s = %d, %s %s = %d). "+
				"OSPF requires matching MTUs to exchange its database.", ev.After, ev.DeviceName, local.Name, local.MTU, e.name(peer), remote.Name, remote.MTU),
			RuledOut: []string{"link down: ruled out, both interfaces are up", "subnet mismatch: ruled out, both addresses are in the same subnet"},
			Verify: []string{"show ip ospf neighbor   (state EXSTART or EXCHANGE)", fmt.Sprintf("show interfaces %s | include MTU   (on both)", local.Name),
				"debug ip ospf adj   (look for 'Nbr has larger interface MTU')"},
			Recommendations: []string{fmt.Sprintf("Set the same MTU on both ends (e.g. 'ip mtu %d' on the smaller side, or remove the change that lowered it)", max(local.MTU, remote.MTU)),
				"Avoid 'ip ospf mtu-ignore' except as a temporary workaround: it hides the mismatch"},
		}
		e.claim(&d, e.ospfPair(ev, peer)...)
		e.claim(&d, e.find(events.KindMTUChanged, "", "")...)
		d.Evidence = append(d.Evidence,
			topology.Evidence{Source: "snmp:ifMtu", ObservedAt: e.in.Cur.Topology.GeneratedAt, Detail: fmt.Sprintf("%s %s MTU %d", ev.DeviceName, local.Name, local.MTU)},
			topology.Evidence{Source: "snmp:ifMtu", ObservedAt: e.in.Cur.Topology.GeneratedAt, Detail: fmt.Sprintf("%s %s MTU %d", e.name(peer), remote.Name, remote.MTU)})
		d.Impact = Impact{Summary: "routes learned over this adjacency are withdrawn; traffic takes another path if one exists"}
		e.add(d)
	}
}

// NETWORKING NOTE: two routers on a point-to-point link must be in the same
// IP subnet (10.0.12.1/30 and 10.0.12.2/30). If one end is moved to
// 10.0.12.6/30, it is in a different /30 (10.0.12.4/30): OSPF hellos are
// ignored ("not on the same network") and the adjacency drops, even though
// the cable and both interfaces are fine.
func (e *engine) ospfSubnet() {
	for _, ev := range e.find(events.KindOSPFDown, "", "") {
		if e.claimed[ev.Key] {
			continue
		}
		local, remote, ok := e.curLinkInterfaces(ev)
		if !ok || len(local.IPs) == 0 || len(remote.IPs) == 0 || sameSubnet(local.IPs, remote.IPs) {
			continue
		}
		peer, _ := e.ownerOfIP(ev.Subject)
		d := Diagnosis{
			ID: "subnet-mismatch|" + pairID(ev.Device, peer), Severity: events.SevCritical, Confidence: High,
			Title:   fmt.Sprintf("IP subnet mismatch on the link %s %s <-> %s %s", ev.DeviceName, local.Name, e.name(peer), remote.Name),
			Devices: []string{ev.Device, peer},
			Explanation: fmt.Sprintf("The two ends of a directly connected link are configured in different subnets (%s vs %s), "+
				"so they cannot talk IP to each other and OSPF dropped the adjacency.", strings.Join(local.IPs, ","), strings.Join(remote.IPs, ",")),
			RuledOut: []string{"cable or port failure: ruled out, both interfaces are up and LLDP/CDP still sees the neighbor"},
			Verify:   []string{"show ip interface brief   (on both)", "ping the far end's address from each side"},
			Recommendations: []string{"Put both ends back in the same subnet; check which side changed with the address-changed event",
				"Check the addressing plan before re-adding the address, so the fix does not collide with another link"},
		}
		e.claim(&d, e.ospfPair(ev, peer)...)
		e.claim(&d, e.find(events.KindAddressChanged, "", "")...)
		d.Evidence = append(d.Evidence, topology.Evidence{Source: "snmp:ipAddrTable", ObservedAt: e.in.Cur.Topology.GeneratedAt,
			Detail: fmt.Sprintf("%s %s %s; %s %s %s", ev.DeviceName, local.Name, strings.Join(local.IPs, ","), e.name(peer), remote.Name, strings.Join(remote.IPs, ","))})
		d.Impact = Impact{Summary: "routes learned over this adjacency are withdrawn; traffic takes another path if one exists"}
		e.add(d)
	}
}

func (e *engine) ospfOther() {
	for _, ev := range e.find(events.KindOSPFDown, "", "") {
		if e.claimed[ev.Key] {
			continue
		}
		peer, _ := e.ownerOfIP(ev.Subject)
		d := Diagnosis{
			ID: "ospf-down|" + pairID(ev.Device, peer) + "|" + ev.Subject, Severity: events.SevCritical, Confidence: Medium,
			Title:   fmt.Sprintf("OSPF adjacency %s <-> %s lost while the link is up", ev.DeviceName, e.name(peer)),
			Devices: []string{ev.Device},
			Explanation: "The adjacency left FULL but no interface, MTU or address change explains it. " +
				"The usual remaining causes are an area, timer, authentication or network-type mismatch, or a passive-interface.",
			RuledOut: []string{"link down and MTU or subnet mismatch: not observed"},
			Verify: []string{"show ip ospf interface   (on both: area, hello/dead timers, network type, authentication)",
				"show ip ospf neighbor", "debug ip ospf hello"},
			Recommendations: []string{"Compare the OSPF interface settings on both ends and align them"},
		}
		if peer != "" {
			d.Devices = append(d.Devices, peer)
		}
		e.claim(&d, e.ospfPair(ev, peer)...)
		e.add(d)
	}
}

func (e *engine) ospfPair(ev events.Event, peer string) []events.Event {
	out := []events.Event{ev}
	for _, o := range e.find(events.KindOSPFDown, peer, "") {
		if owner, _ := e.ownerOfIP(o.Subject); owner == ev.Device {
			out = append(out, o)
		}
	}
	return out
}

// ospfLink returns the current interfaces on both ends of an OSPF adjacency.
func (e *engine) ospfLink(ev events.Event) (topology.Interface, topology.Interface, bool) {
	return e.curLinkInterfaces(ev)
}

func (e *engine) curLinkInterfaces(ev events.Event) (topology.Interface, topology.Interface, bool) {
	dev := e.prev[ev.Device]
	if dev == nil {
		return topology.Interface{}, topology.Interface{}, false
	}
	var port string
	for _, n := range dev.OSPF {
		if n.Address == ev.Subject {
			port = n.Port
		}
	}
	peer, peerPort := e.ownerOfIP(ev.Subject)
	li, ri := iface(e.cur[ev.Device], port), iface(e.cur[peer], peerPort)
	if li == nil || ri == nil || li.Oper != "up" || ri.Oper != "up" {
		return topology.Interface{}, topology.Interface{}, false
	}
	return *li, *ri, true
}

func sameSubnet(a, b []string) bool {
	for _, x := range a {
		_, nx, err := net.ParseCIDR(x)
		if err != nil {
			continue
		}
		for _, y := range b {
			ip, _, err := net.ParseCIDR(y)
			if err == nil && nx.Contains(ip) {
				return true
			}
		}
	}
	return false
}

func pairID(a, b string) string {
	if b < a {
		a, b = b, a
	}
	return a + "+" + b
}

// --- Rule 7: errors on an interface -------------------------------------------

func (e *engine) interfaceErrors() {
	for _, ev := range e.find(events.KindErrors, "", "") {
		d := Diagnosis{
			ID: "errors|" + ev.Device + "|" + ev.Subject, Severity: events.SevWarning, Confidence: Medium,
			Title:   fmt.Sprintf("Physical-layer errors on %s %s", ev.DeviceName, ev.Subject),
			Devices: []string{ev.Device},
			Explanation: "Input errors are frames that arrived damaged (bad CRC, runts, giants). They are almost always physical: " +
				"a bad cable or connector, electrical noise, or a speed/duplex mismatch between the two ends.",
			Verify: []string{fmt.Sprintf("show interfaces %s   (CRC, input errors, collisions, duplex and speed)", ev.Subject),
				"run it twice a minute apart: are the counters still growing?"},
			Recommendations: []string{"Check that both ends use the same speed and duplex (both auto, or both fixed)",
				"Replace the cable or move to another port; if errors follow the cable, the cable is bad",
				"If errors stop after the change, clear counters (clear counters " + ev.Subject + ") and watch for a day"},
		}
		if _, far, ok := e.linkAt(ev.Device, ev.Subject); ok {
			d.Explanation += fmt.Sprintf(" The far end is %s %s.", e.name(far.Device), far.Port)
			d.Devices = append(d.Devices, far.Device)
		}
		e.claim(&d, ev)
		d.Impact = Impact{Summary: "traffic still flows, but damaged frames are dropped and retransmitted: slowness, not an outage"}
		e.add(d)
	}
}

// --- Rule 8: a host stopped answering --------------------------------------------

func (e *engine) hostUnreachable() {
	for _, ev := range e.find(events.KindHostUnreachable, "", "") {
		d := Diagnosis{ID: "host|" + ev.Device, Severity: events.SevWarning, Devices: []string{ev.Device},
			Title: ev.DeviceName + " stopped answering ping"}
		e.claim(&d, ev)
		var sw topology.Endpoint
		for _, l := range e.in.Prev.Topology.Links {
			if l.Status == topology.StatusInferred && (l.A.Device == ev.Device || l.B.Device == ev.Device) {
				sw = l.B
				if sw.Device == ev.Device {
					sw = l.A
				}
			}
		}
		if p := iface(e.cur[sw.Device], sw.Port); p != nil && p.Oper != "up" {
			d.Confidence = Medium
			d.Explanation = fmt.Sprintf("Its switch port %s %s is now %s: the host was unplugged, powered off, or its NIC is down.", e.name(sw.Device), sw.Port, p.Oper)
			d.Recommendations = []string{"Check the host's power and cable on " + e.name(sw.Device) + " " + sw.Port}
		} else {
			d.Confidence = Low
			d.Explanation = "The host no longer replies to ping. Its switch port (if known) is still up, so the host may be up with a firewall, hung, or have a new address."
			d.Recommendations = []string{"Check the host itself (console, firewall rules, IP configuration)"}
		}
		d.Verify = []string{"ping " + ev.Subject, "show mac address-table | include <host MAC>"}
		d.Impact = Impact{CutOff: []string{ev.DeviceName}, Summary: "this host"}
		e.add(d)
	}
}

// --- Static checks on the current state (no event needed) --------------------------

// These find misconfigurations that exist right now, even on the first run.
func (e *engine) staticChecks() {
	for _, l := range e.in.Cur.Topology.Links {
		if l.Status != topology.StatusVerified {
			continue
		}
		a, b := iface(e.cur[l.A.Device], l.A.Port), iface(e.cur[l.B.Device], l.B.Port)
		if a == nil || b == nil || a.Oper != "up" || b.Oper != "up" {
			continue
		}
		if a.MTU != 0 && b.MTU != 0 && a.MTU != b.MTU && !e.hasDiag("ospf-mtu|"+pairID(l.A.Device, l.B.Device)) {
			e.add(Diagnosis{
				ID: "static-mtu|" + l.ID, Severity: events.SevWarning, Confidence: High,
				Title:   fmt.Sprintf("MTU differs across %s %s (%d) <-> %s %s (%d)", e.name(l.A.Device), l.A.Port, a.MTU, e.name(l.B.Device), l.B.Port, b.MTU),
				Devices: []string{l.A.Device, l.B.Device},
				Explanation: "The two ends of a verified link use different MTUs. Large packets are dropped in one direction, " +
					"and routing protocols like OSPF may fail to form an adjacency.",
				Evidence: []topology.Evidence{{Source: "snmp:ifMtu", ObservedAt: e.in.Cur.Topology.GeneratedAt,
					Detail: fmt.Sprintf("%d vs %d", a.MTU, b.MTU)}},
				Recommendations: []string{"Set the same MTU on both ends"},
			})
		}
		if len(a.IPs) > 0 && len(b.IPs) > 0 && !sameSubnet(a.IPs, b.IPs) && !e.hasDiag("subnet-mismatch|"+pairID(l.A.Device, l.B.Device)) {
			e.add(Diagnosis{
				ID: "static-subnet|" + l.ID, Severity: events.SevWarning, Confidence: High,
				Title:   fmt.Sprintf("Subnet mismatch across %s %s <-> %s %s", e.name(l.A.Device), l.A.Port, e.name(l.B.Device), l.B.Port),
				Devices: []string{l.A.Device, l.B.Device},
				Explanation: fmt.Sprintf("Both ends of a directly connected link have addresses, but in different subnets (%s vs %s).",
					strings.Join(a.IPs, ","), strings.Join(b.IPs, ",")),
				Evidence: []topology.Evidence{{Source: "snmp:ipAddrTable", ObservedAt: e.in.Cur.Topology.GeneratedAt,
					Detail: strings.Join(a.IPs, ",") + " vs " + strings.Join(b.IPs, ",")}},
				Recommendations: []string{"Put both ends in the same subnet"},
			})
		}
	}
}

func (e *engine) hasDiag(id string) bool {
	for _, d := range e.out {
		if d.ID == id {
			return true
		}
	}
	return false
}

// --- Whatever is left --------------------------------------------------------------

func (e *engine) unexplained() {
	for _, ev := range e.in.Events {
		if e.claimed[ev.Key] || ev.Severity == events.SevInfo {
			continue
		}
		d := Diagnosis{
			ID: "event|" + ev.Key, Severity: ev.Severity, Confidence: Low, Title: ev.Summary, Devices: []string{ev.Device},
			Explanation:     "No rule explains this change yet. It is shown as observed, without a conclusion.",
			Recommendations: []string{"Investigate by hand; if you find the cause, it is a candidate for a new rule"},
		}
		e.claim(&d, ev)
		e.add(d)
	}
}
