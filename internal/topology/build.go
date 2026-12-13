package topology

import (
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/infccna-hash/Cartograph/internal/collect"
	"github.com/infccna-hash/Cartograph/internal/sweep"
)

// Input is everything a discovery run collected.
type Input struct {
	GeneratedAt  string
	Scope        []string
	Reachable    map[string]time.Duration // ICMP: address -> round-trip time
	SweepTime    string                   // when the ping sweep ran
	LocalARP     []sweep.ARPEntry         // the collector's own ARP cache
	ARPTime      string
	Devices      []*collect.Device // devices that answered SNMP
	SNMPFailures map[string]string // address -> why SNMP failed
	CollectorIPs []string          // the collector's own addresses, to find "us" on the map
}

// builder holds the work-in-progress map while Build runs.
type builder struct {
	in       Input
	devices  map[string]*Device
	polled   map[string]*collect.Device // device ID -> its SNMP snapshot
	ownerOf  map[string]string          // IP address -> device ID that has it configured
	macOwner map[string]string          // interface MAC -> device ID
	links    map[string]*linkAcc
	warnings []string

	stpBlocked map[string][]string // endpoint key -> VLANs where STP blocks it
	vlans      map[int]*VLAN
}

// linkAcc collects the neighbor claims about one link before deciding its status.
type linkAcc struct {
	link      Link
	claimedBy map[string]bool // device IDs that reported this link
	protocols map[string]bool
}

// Build creates the topology. It is a pure function of its input: the same
// input always gives the same output, which is what makes it testable.
func Build(in Input) *Topology {
	b := &builder{
		in:       in,
		devices:  map[string]*Device{},
		polled:   map[string]*collect.Device{},
		ownerOf:  map[string]string{},
		macOwner: map[string]string{},
		links:    map[string]*linkAcc{},

		stpBlocked: map[string][]string{},
		vlans:      map[int]*VLAN{},
	}
	b.addPolledDevices()
	b.addL2Details()
	b.addNeighborLinks()
	b.markBlockedLinks()
	b.addHosts()
	b.placeHosts()
	segments := b.buildSegments()
	return b.finish(segments)
}

// --- 1. Devices that answered SNMP ------------------------------------------

func (b *builder) addPolledDevices() {
	for _, d := range b.in.Devices {
		name, _ := d.SysName.Value.(string)
		if name == "" {
			name = d.Target
		}
		id := "dev:" + ShortName(name)
		if existing, dup := b.polled[id]; dup {
			// Two addresses answered with the same sysName. Most likely one
			// device with two IPs; keep the first poll, note the second.
			b.devices[id].Notes = append(b.devices[id].Notes,
				fmt.Sprintf("also answered SNMP at %s (same sysName as %s)", d.Target, existing.Target))
			continue
		}
		b.polled[id] = d

		dev := &Device{
			ID: id, Kind: "network-device", Name: name, Status: StatusVerified,
			ManagementIP: d.Target,
			Evidence: []Evidence{{
				Source: d.SysName.Source, ObservedAt: d.ObservedAt,
				Detail: fmt.Sprintf("answered SNMP at %s with sysName %q", d.Target, name),
			}},
		}
		if s, ok := d.SysDescr.Value.(string); ok {
			dev.Platform = firstLine(s)
		}
		if s, ok := d.SysObject.Value.(string); ok {
			dev.SysObjectID = s
		}

		ifByIndex := map[int]*Interface{}
		for _, i := range d.Interfaces {
			dev.Interfaces = append(dev.Interfaces, Interface{
				Name: i.Label(), Alias: i.Alias, Admin: i.Admin, Oper: i.Oper, MAC: i.MAC, MTU: i.MTU, Speed: i.SpeedMbps,
			})
			if i.MAC != "" {
				b.macOwner[i.MAC] = id
			}
		}
		for k := range dev.Interfaces {
			ifByIndex[d.Interfaces[k].IfIndex] = &dev.Interfaces[k]
		}
		for _, a := range d.Addresses {
			b.ownerOf[a.IP] = id
			label := fmt.Sprintf("ifIndex %d", a.IfIndex)
			if i := ifByIndex[a.IfIndex]; i != nil {
				label = i.Name
				i.IPs = append(i.IPs, fmt.Sprintf("%s/%d", a.IP, a.Prefix))
			}
			dev.Addresses = append(dev.Addresses, fmt.Sprintf("%s/%d on %s", a.IP, a.Prefix, label))
		}
		for _, n := range d.OSPF {
			dev.OSPF = append(dev.OSPF, OSPFPeer{Address: n.Address, RouterID: n.RouterID, State: n.State, Port: n.Port})
		}
		for _, w := range d.Warnings {
			// Empty-CDP on a non-Cisco box is normal; still worth showing.
			dev.Notes = append(dev.Notes, w)
		}
		b.devices[id] = dev
	}
}

// --- 2. Links from LLDP / CDP ----------------------------------------------

// NETWORKING NOTE: why one-sided reports are not "verified"
//
// If R1 says "I hear SW1 on Gi0/1" but SW1 does not say "I hear R1", maybe
// LLDP is only enabled on one side, maybe SW1 was not polled, or maybe the
// entry is stale (neighbors are kept for the holdtime, 180 s for CDP and
// 120 s for LLDP by default, after the cable is pulled). One report is
// strong evidence, but two matching reports from both ends is proof.
func (b *builder) addNeighborLinks() {
	for _, id := range sortedKeys(b.polled) {
		d := b.polled[id]
		for _, n := range d.Neighbors {
			localPort := b.resolvePort(id, n.LocalPort)
			remoteID := b.resolveRemote(n)
			if remoteID == id {
				continue // a device hearing itself (looped cable); ignore
			}
			remotePort := b.resolvePort(remoteID, n.RemotePort)

			a, z := Endpoint{id, localPort}, Endpoint{remoteID, remotePort}
			key := linkKey(a, z)
			acc := b.links[key]
			if acc == nil {
				if endpointKey(z) < endpointKey(a) {
					a, z = z, a
				}
				acc = &linkAcc{
					link:      Link{ID: key, A: a, B: z},
					claimedBy: map[string]bool{},
					protocols: map[string]bool{},
				}
				b.links[key] = acc
			}
			acc.claimedBy[id] = true
			acc.protocols[n.Protocol] = true
			acc.link.Evidence = append(acc.link.Evidence, Evidence{
				Source: n.Source, ObservedAt: d.ObservedAt,
				Detail: fmt.Sprintf("%s: %s hears %q port %q on its %s",
					strings.ToUpper(n.Protocol), b.devices[id].Name, n.RemoteName, n.RemotePort, n.LocalPort),
			})
		}
	}

	for _, acc := range b.links {
		l := &acc.link
		bothPolled := b.polled[l.A.Device] != nil && b.polled[l.B.Device] != nil
		switch {
		case acc.claimedBy[l.A.Device] && acc.claimedBy[l.B.Device]:
			l.Status = StatusVerified
		case bothPolled:
			l.Status = StatusReported
			silent := l.A.Device
			if acc.claimedBy[silent] {
				silent = l.B.Device
			}
			l.Notes = append(l.Notes, fmt.Sprintf(
				"%s was polled but does not list this neighbor: LLDP/CDP may be off on that port, or the entry is stale",
				b.devices[silent].Name))
		default:
			l.Status = StatusReported
			l.Notes = append(l.Notes, "only one end could be polled, so the link cannot be confirmed from the other side")
		}
		for p := range acc.protocols {
			l.Protocols = append(l.Protocols, p)
		}
		sort.Strings(l.Protocols)
	}
	b.checkPortConflicts()
}

// checkPortConflicts warns when one port appears in two different links.
// A point-to-point Ethernet port has exactly one neighbor, so this means the
// reports disagree (stale entry, or a hub/unmanaged switch in between).
func (b *builder) checkPortConflicts() {
	use := map[string][]string{}
	for key, acc := range b.links {
		for _, e := range []Endpoint{acc.link.A, acc.link.B} {
			use[endpointKey(e)] = append(use[endpointKey(e)], key)
		}
	}
	for _, ep := range sortedKeys(use) {
		if keys := use[ep]; len(keys) > 1 {
			sort.Strings(keys)
			b.warnings = append(b.warnings, fmt.Sprintf(
				"port %s appears in %d links (%s): neighbor reports disagree, or an unmanaged switch/hub sits on that port",
				ep, len(keys), strings.Join(keys, ", ")))
		}
	}
}

// resolveRemote finds which known device a neighbor entry refers to, or
// creates a "reported" device for it. Tries, in order: name, management IP,
// chassis MAC.
func (b *builder) resolveRemote(n collect.Neighbor) string {
	short := ShortName(n.RemoteName)
	if short != "" {
		if _, ok := b.devices["dev:"+short]; ok {
			return "dev:" + short
		}
	}
	if id, ok := b.ownerOf[n.RemoteMgmtIP]; ok {
		return id
	}
	if id, ok := b.macOwner[n.RemoteChassis]; ok {
		return id
	}
	name := n.RemoteName
	if short == "" {
		short, name = strings.ToLower(n.RemoteChassis), n.RemoteChassis
	}
	id := "dev:" + short
	if _, ok := b.devices[id]; !ok {
		b.devices[id] = &Device{
			ID: id, Kind: "network-device", Name: name, Status: StatusReported,
			ManagementIP: n.RemoteMgmtIP, Platform: n.RemotePlatform,
			Notes: []string{"known only from a neighbor's LLDP/CDP announcement; not polled (outside scope, or SNMP did not answer)"},
		}
		if n.RemoteMgmtIP != "" {
			// Remember the address, so a ping reply from it is attached to
			// this device instead of creating a separate anonymous host.
			if _, owned := b.ownerOf[n.RemoteMgmtIP]; !owned {
				b.ownerOf[n.RemoteMgmtIP] = id
			}
			if why, failed := b.in.SNMPFailures[n.RemoteMgmtIP]; failed {
				b.devices[id].Notes = append(b.devices[id].Notes, "SNMP poll of "+n.RemoteMgmtIP+" failed: "+why)
			}
		}
	}
	b.devices[id].Evidence = append(b.devices[id].Evidence, Evidence{
		Source: n.Source, ObservedAt: b.in.GeneratedAt,
		Detail: fmt.Sprintf("announced via %s as %q (mgmt %s)", strings.ToUpper(n.Protocol), n.RemoteName, orDash(n.RemoteMgmtIP)),
	})
	return id
}

// resolvePort maps a port name from a neighbor table onto the real
// interface label of a polled device ("Gi0/1" -> "GigabitEthernet0/1").
func (b *builder) resolvePort(deviceID, port string) string {
	want := CanonicalPort(port)
	if d := b.polled[deviceID]; d != nil {
		for _, i := range d.Interfaces {
			if CanonicalPort(i.Descr) == want || CanonicalPort(i.Name) == want {
				return i.Label()
			}
		}
	}
	return port
}

// --- 3. Hosts: answered ping or seen in ARP, but no SNMP -------------------

func (b *builder) addHosts() {
	type hostAcc struct {
		dev  *Device
		macs map[string]bool
	}
	hosts := map[string]*hostAcc{}
	get := func(ip string) *hostAcc {
		if h := hosts[ip]; h != nil {
			return h
		}
		h := &hostAcc{
			dev: &Device{
				ID: "host:" + ip, Kind: "host", Name: ip, Status: StatusObserved, ManagementIP: ip,
				Notes: []string{"identity unknown: no SNMP answer (SNMP off, wrong community, or not a managed device)"},
			},
			macs: map[string]bool{},
		}
		if why, ok := b.in.SNMPFailures[ip]; ok {
			h.dev.Notes = append(h.dev.Notes, "SNMP poll failed: "+why)
		}
		hosts[ip] = h
		return h
	}
	// The same MAC on a polled device means it is that device, not a host.
	isDeviceMAC := func(mac string) bool { _, ok := b.macOwner[mac]; return ok }

	for _, ip := range sortedKeys(b.in.Reachable) {
		if id, owned := b.ownerOf[ip]; owned {
			if dev := b.devices[id]; dev != nil {
				dev.Evidence = append(dev.Evidence, Evidence{
					Source: "icmp:" + ip, ObservedAt: b.in.SweepTime, Detail: "replied to ICMP echo at " + ip,
				})
			}
			continue
		}
		h := get(ip)
		h.dev.Evidence = append(h.dev.Evidence, Evidence{
			Source: "icmp:" + ip, ObservedAt: b.in.SweepTime, Detail: "replied to ICMP echo",
		})
	}
	for _, e := range b.in.LocalARP {
		if _, owned := b.ownerOf[e.IP]; owned || isDeviceMAC(e.MAC) || !b.inScope(e.IP) {
			continue
		}
		h := get(e.IP)
		h.macs[e.MAC] = true
		h.dev.Evidence = append(h.dev.Evidence, Evidence{
			Source: "file:" + sweep.ProcNetARP, ObservedAt: b.in.ARPTime,
			Detail: fmt.Sprintf("collector ARP cache: %s is at %s (via %s)", e.IP, e.MAC, e.Interface),
		})
	}
	for _, id := range sortedKeys(b.polled) {
		d := b.polled[id]
		labels := map[int]string{}
		for _, i := range d.Interfaces {
			labels[i.IfIndex] = i.Label()
		}
		for _, e := range d.ARP {
			if _, owned := b.ownerOf[e.IP]; owned || isDeviceMAC(e.MAC) || !b.inScope(e.IP) {
				continue
			}
			h := get(e.IP)
			h.macs[e.MAC] = true
			h.dev.Evidence = append(h.dev.Evidence, Evidence{
				Source: "snmp:" + d.Target + ":ipNetToMediaTable", ObservedAt: d.ObservedAt,
				Detail: fmt.Sprintf("%s ARP cache: %s is at %s on %s", b.devices[id].Name, e.IP, e.MAC, labels[e.IfIndex]),
			})
		}
	}
	for ip, h := range hosts {
		// NETWORKING NOTE: a router keeps an ARP entry for hours (4 h by
		// default on Cisco IOS) after the host is gone. An address seen ONLY
		// in a device's ARP cache, that did not answer ping, may be stale.
		// Say so instead of presenting it as a live host.
		if _, pinged := b.in.Reachable[ip]; !pinged {
			h.dev.Notes = append(h.dev.Notes, "did not answer ping: known only from ARP caches, which keep entries for hours after a host is gone, so it may no longer exist")
		}
		for mac := range h.macs {
			h.dev.MACs = append(h.dev.MACs, mac)
		}
		sort.Strings(h.dev.MACs)
		b.devices["host:"+ip] = h.dev
	}
}

// --- 4. Segments: shared IP subnets ----------------------------------------

// NETWORKING NOTE: same subnet = same broadcast domain (usually)
//
// Two interfaces configured in 192.168.99.0/24 expect to reach each other
// directly, without a router, by ARPing. So they should be in the same
// layer-2 broadcast domain (same VLAN). That is a reasonable inference, but
// it is NOT an observation: a wrong VLAN on a switch port breaks it, and
// that is exactly the kind of fault Cartograph must find later. So segments
// are always marked "inferred".
func (b *builder) buildSegments() []Segment {
	segs := map[string]*Segment{}
	nets := map[string]*net.IPNet{}
	for _, id := range sortedKeys(b.polled) {
		d := b.polled[id]
		labels := map[int]string{}
		for _, i := range d.Interfaces {
			labels[i.IfIndex] = i.Label()
		}
		for _, a := range d.Addresses {
			if a.Network == "" || a.Prefix >= 32 || net.ParseIP(a.IP).IsLoopback() {
				continue // a /32 or 127.x is a single machine, not a shared segment
			}
			s := segs[a.Network]
			if s == nil {
				s = &Segment{Network: a.Network, Status: StatusInferred}
				segs[a.Network] = s
				_, nets[a.Network], _ = net.ParseCIDR(a.Network)
			}
			s.Members = append(s.Members, Member{Device: id, Port: labels[a.IfIndex], IP: a.IP, Basis: "configured"})
			s.Evidence = append(s.Evidence, Evidence{
				Source: "snmp:" + d.Target + ":ipAddrTable", ObservedAt: d.ObservedAt,
				Detail: fmt.Sprintf("%s has %s/%d on %s", b.devices[id].Name, a.IP, a.Prefix, labels[a.IfIndex]),
			})
		}
	}
	for _, id := range sortedKeys(b.devices) {
		dev := b.devices[id]
		if dev.Kind != "host" {
			continue
		}
		ip := net.ParseIP(dev.ManagementIP)
		for _, n := range sortedKeys(segs) {
			if nets[n] != nil && nets[n].Contains(ip) {
				segs[n].Members = append(segs[n].Members, Member{Device: id, IP: dev.ManagementIP, Basis: "address-in-subnet"})
			}
		}
	}

	var out []Segment
	for _, n := range sortedKeys(segs) {
		s := segs[n]
		sort.Slice(s.Members, func(i, j int) bool { return collect.IPLess(s.Members[i].IP, s.Members[j].IP) })
		devs := map[string]bool{}
		for _, m := range s.Members {
			if m.Basis == "configured" {
				devs[m.Device] = true
			}
		}
		if len(devs) == 1 {
			s.Notes = append(s.Notes, "only one polled device is configured in this subnet")
		}
		out = append(out, *s)
	}
	return out
}

// --- 5. Final assembly ------------------------------------------------------

func (b *builder) finish(segments []Segment) *Topology {
	t := &Topology{
		Schema: SchemaVersion, GeneratedAt: b.in.GeneratedAt, Scope: b.in.Scope,
		Devices: []Device{}, Links: []Link{}, Segments: segments, Warnings: b.warnings,
	}
	if t.Segments == nil {
		t.Segments = []Segment{}
	}
	for _, id := range sortedKeys(b.devices) {
		d := *b.devices[id]
		if d.Evidence == nil {
			d.Evidence = []Evidence{}
		}
		t.Devices = append(t.Devices, d)
		switch {
		case d.Kind == "host":
			t.Summary.Hosts++
		case d.Status == StatusVerified:
			t.Summary.NetworkDevices++
			t.Summary.DevicesVerified++
		default:
			t.Summary.NetworkDevices++
			t.Summary.DevicesReported++
		}
	}
	for _, k := range sortedKeys(b.links) {
		l := b.links[k].link
		t.Links = append(t.Links, l)
		switch l.Status {
		case StatusVerified:
			t.Summary.LinksVerified++
		case StatusInferred:
			t.Summary.LinksInferred++
		default:
			t.Summary.LinksReported++
		}
	}
	t.Summary.Segments = len(t.Segments)
	for _, ip := range b.in.CollectorIPs {
		id := "host:" + ip
		if owner, ok := b.ownerOf[ip]; ok {
			id = owner
		}
		for i := range t.Devices {
			if t.Devices[i].ID == id && t.Collector == "" {
				t.Collector = id
				t.Devices[i].Notes = append(t.Devices[i].Notes, "this is the Cartograph collector itself")
			}
		}
	}
	t.VLANs = b.vlanList()
	for _, ip := range sortedKeys(b.in.SNMPFailures) {
		why := b.in.SNMPFailures[ip]
		if _, isHost := b.devices["host:"+ip]; isHost {
			continue // already explained in the host's notes
		}
		if id, ok := b.ownerOf[ip]; ok && b.polled[id] != nil {
			// The address belongs to a device we polled at another address.
			// Common and harmless (SNMP often answers on one interface only).
			for i := range t.Devices {
				if t.Devices[i].ID == id {
					t.Devices[i].Notes = append(t.Devices[i].Notes,
						fmt.Sprintf("SNMP did not answer at its other address %s", ip))
				}
			}
			continue
		}
		t.Warnings = append(t.Warnings, fmt.Sprintf("SNMP did not answer at %s: %s", ip, why))
	}
	if t.Warnings == nil {
		t.Warnings = []string{}
	}
	return t
}

func (b *builder) inScope(ip string) bool {
	addr := net.ParseIP(ip)
	for _, s := range b.in.Scope {
		if _, n, err := net.ParseCIDR(s); err == nil && n.Contains(addr) {
			return true
		}
	}
	return false
}

// --- helpers -----------------------------------------------------------------

func endpointKey(e Endpoint) string { return e.Device + "/" + CanonicalPort(e.Port) }

// linkKey is the same whichever end we start from.
func linkKey(a, z Endpoint) string {
	ka, kz := endpointKey(a), endpointKey(z)
	if kz < ka {
		ka, kz = kz, ka
	}
	return ka + "<->" + kz
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return strings.TrimSpace(s)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
