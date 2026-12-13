package topology

import (
	"fmt"
	"sort"
	"strings"
)

// Layer 2 reasoning (Milestone 002): where hosts plug in, VLANs, spanning tree.

// addL2Details copies VLAN/STP/inventory data from the SNMP snapshots onto
// the devices and interfaces of the map.
func (b *builder) addL2Details() {
	for _, id := range sortedKeys(b.polled) {
		d, dev := b.polled[id], b.devices[id]
		if inv := d.Inventory; inv != nil {
			dev.Model, dev.Serial, dev.Software = inv.Model, inv.Serial, inv.Software
		}
		stp := map[int][]string{}
		for _, s := range d.STP {
			label := s.State
			if s.VLAN != 0 {
				label = fmt.Sprintf("VLAN %d: %s", s.VLAN, s.State)
			}
			stp[s.IfIndex] = append(stp[s.IfIndex], label)
			if s.State == "blocking" {
				key := endpointKey(Endpoint{id, s.Port})
				b.stpBlocked[key] = append(b.stpBlocked[key], fmt.Sprintf("VLAN %d", s.VLAN))
			}
		}
		for k, i := range d.Interfaces {
			dev.Interfaces[k].Mode, dev.Interfaces[k].VLAN, dev.Interfaces[k].STP = i.Mode, i.AccessVLAN, stp[i.IfIndex]
		}
		for _, v := range d.VLANs {
			if b.vlans[v.ID] == nil {
				b.vlans[v.ID] = &VLAN{ID: v.ID, Name: v.Name}
			}
			b.vlans[v.ID].Switches = append(b.vlans[v.ID].Switches, id)
		}
	}
}

// markBlockedLinks notes links that spanning tree keeps in standby.
func (b *builder) markBlockedLinks() {
	for _, acc := range b.links {
		l := &acc.link
		for _, e := range []Endpoint{l.A, l.B} {
			if vlans := b.stpBlocked[endpointKey(e)]; len(vlans) > 0 {
				l.STPBlocked = true
				l.Notes = append(l.Notes, fmt.Sprintf(
					"spanning tree blocks %s %s (%s): a standby path, no user traffic until the active path fails",
					b.devices[e.Device].Name, e.Port, strings.Join(vlans, ", ")))
			}
		}
	}
}

// NETWORKING NOTE: finding the port a host is plugged into
//
// Every switch on the path learns the host's MAC, so the MAC appears on
// several ports across the network. The right one is the port that is an
// EDGE: no LLDP/CDP neighbor (no switch or router behind it) and not a
// trunk. If exactly one edge port has the MAC, the host is there. That is
// still an inference (an unmanaged switch or hub behind the port would look
// the same), so the link is marked inferred.
func (b *builder) placeHosts() {
	linkPorts := map[string]bool{}
	for _, acc := range b.links {
		linkPorts[endpointKey(acc.link.A)] = true
		linkPorts[endpointKey(acc.link.B)] = true
	}
	type seen struct {
		dev, port string
		vlan      int
		at, src   string
	}
	byMAC := map[string][]seen{}
	for _, id := range sortedKeys(b.polled) {
		d := b.polled[id]
		trunk := map[int]bool{}
		for _, i := range d.Interfaces {
			trunk[i.IfIndex] = i.Mode == "trunk"
		}
		for _, e := range d.FDB {
			if trunk[e.IfIndex] || linkPorts[endpointKey(Endpoint{id, e.Port})] {
				continue // uplink: the host is somewhere behind it, not here
			}
			byMAC[e.MAC] = append(byMAC[e.MAC], seen{id, e.Port, e.VLAN, d.ObservedAt, "snmp:" + d.Target + ":dot1dTpFdbTable"})
		}
	}
	for _, hid := range sortedKeys(b.devices) {
		h := b.devices[hid]
		if h.Kind != "host" {
			continue
		}
		var cands []seen
		for _, mac := range h.MACs {
			cands = append(cands, byMAC[mac]...)
		}
		switch len(cands) {
		case 0:
			continue
		case 1:
			c := cands[0]
			a, z := Endpoint{hid, ""}, Endpoint{c.dev, c.port}
			key := linkKey(a, z)
			l := Link{
				ID: key, A: a, B: z, Status: StatusInferred, Protocols: []string{"fdb"},
				Evidence: []Evidence{{Source: c.src, ObservedAt: c.at, Detail: fmt.Sprintf(
					"%s learned %s (%s) on edge port %s in VLAN %d", b.devices[c.dev].Name, strings.Join(h.MACs, ","), h.Name, c.port, c.vlan)}},
				Notes: []string{"placed from the switch MAC table: the port has no LLDP/CDP neighbor and is not a trunk"},
			}
			b.links[key] = &linkAcc{link: l, claimedBy: map[string]bool{}, protocols: map[string]bool{"fdb": true}}
			if v := b.vlans[c.vlan]; v != nil {
				v.Hosts = append(v.Hosts, hid)
			}
		default:
			var where []string
			for _, c := range cands {
				where = append(where, b.devices[c.dev].Name+" "+c.port)
			}
			h.Notes = append(h.Notes, "MAC learned on several edge ports ("+strings.Join(where, ", ")+
				"): an unmanaged switch, a hub, or a host that moved; not placed")
		}
	}
}

func (b *builder) vlanList() []VLAN {
	var out []VLAN
	for _, v := range b.vlans {
		sort.Strings(v.Switches)
		sort.Strings(v.Hosts)
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
