// Package diff compares two topologies: "what changed since the last run?".
//
// This is the first step toward the digital twin: a saved topology is what
// the network looked like; a new run is what it looks like now. Every change
// is reported with both sides, never summarized into a guess about why.
package diff

import (
	"fmt"
	"sort"

	"github.com/infccna-hash/Cartograph/internal/topology"
)

// Change kinds.
const (
	Added         = "added"
	Removed       = "removed"
	StatusChanged = "status-changed"
	Moved         = "moved" // a host now sits on another switch port
)

// Change is one difference between the old and the new topology.
type Change struct {
	Kind    string `json:"kind"`
	Element string `json:"element"` // "device", "link", "segment"
	ID      string `json:"id"`
	Before  string `json:"before,omitempty"`
	After   string `json:"after,omitempty"`
	Detail  string `json:"detail"`
}

// Result is the full comparison.
type Result struct {
	Old     string   `json:"old_generated_at"`
	New     string   `json:"new_generated_at"`
	Changes []Change `json:"changes"`
}

// Compare lists what differs between two topologies.
func Compare(old, cur *topology.Topology) Result {
	r := Result{Old: old.GeneratedAt, New: cur.GeneratedAt, Changes: []Change{}}
	names := map[string]string{}
	for _, t := range []*topology.Topology{old, cur} {
		for _, d := range t.Devices {
			names[d.ID] = d.Name
		}
	}

	// Devices.
	od, nd := map[string]topology.Device{}, map[string]topology.Device{}
	for _, d := range old.Devices {
		od[d.ID] = d
	}
	for _, d := range cur.Devices {
		nd[d.ID] = d
	}
	for id, d := range nd {
		o, ok := od[id]
		switch {
		case !ok:
			r.add(Change{Added, "device", id, "", d.Status, fmt.Sprintf("new %s %s (%s)", d.Kind, d.Name, d.Status)})
		case o.Status != d.Status:
			r.add(Change{StatusChanged, "device", id, o.Status, d.Status, fmt.Sprintf("%s went from %s to %s", d.Name, o.Status, d.Status)})
		}
	}
	for id, d := range od {
		if _, ok := nd[id]; !ok {
			r.add(Change{Removed, "device", id, d.Status, "", fmt.Sprintf("%s %s is no longer seen", d.Kind, d.Name)})
		}
	}

	// Links. A host whose only link changed ends is a move, not add+remove.
	ol, nl := map[string]topology.Link{}, map[string]topology.Link{}
	for _, l := range old.Links {
		ol[l.ID] = l
	}
	for _, l := range cur.Links {
		nl[l.ID] = l
	}
	hostLink := func(links map[string]topology.Link, host string) (topology.Link, bool) {
		for _, l := range links {
			if l.Status == topology.StatusInferred && (l.A.Device == host || l.B.Device == host) {
				return l, true
			}
		}
		return topology.Link{}, false
	}
	moved := map[string]bool{}
	for id, l := range nl {
		if _, ok := ol[id]; ok || l.Status != topology.StatusInferred {
			continue
		}
		host := l.A.Device
		if nd[host].Kind != "host" {
			host = l.B.Device
		}
		if prev, ok := hostLink(ol, host); ok {
			if _, still := nl[prev.ID]; !still {
				moved[id], moved[prev.ID] = true, true
				r.add(Change{Moved, "link", id, describe(prev, names), describe(l, names),
					fmt.Sprintf("%s moved from %s to %s", names[host], far(prev, host, names), far(l, host, names))})
			}
		}
	}
	for id, l := range nl {
		if moved[id] {
			continue
		}
		o, ok := ol[id]
		switch {
		case !ok:
			r.add(Change{Added, "link", id, "", l.Status, "new link " + describe(l, names) + " (" + l.Status + ")"})
		case o.Status != l.Status:
			r.add(Change{StatusChanged, "link", id, o.Status, l.Status,
				fmt.Sprintf("link %s went from %s to %s", describe(l, names), o.Status, l.Status)})
		case o.STPBlocked != l.STPBlocked:
			r.add(Change{StatusChanged, "link", id, stp(o.STPBlocked), stp(l.STPBlocked),
				fmt.Sprintf("spanning tree on %s: %s -> %s", describe(l, names), stp(o.STPBlocked), stp(l.STPBlocked))})
		}
	}
	for id, l := range ol {
		if _, ok := nl[id]; !ok && !moved[id] {
			r.add(Change{Removed, "link", id, l.Status, "", "link " + describe(l, names) + " is no longer seen"})
		}
	}

	// Segments (IP subnets).
	os, ns := map[string]bool{}, map[string]bool{}
	for _, s := range old.Segments {
		os[s.Network] = true
	}
	for _, s := range cur.Segments {
		ns[s.Network] = true
		if !os[s.Network] {
			r.add(Change{Added, "segment", s.Network, "", s.Status, "new subnet " + s.Network})
		}
	}
	for n := range os {
		if !ns[n] {
			r.add(Change{Removed, "segment", n, topology.StatusInferred, "", "subnet " + n + " is no longer configured"})
		}
	}

	sort.Slice(r.Changes, func(i, j int) bool {
		a, b := r.Changes[i], r.Changes[j]
		if a.Element != b.Element {
			return a.Element < b.Element
		}
		return a.ID < b.ID
	})
	return r
}

func (r *Result) add(c Change) { r.Changes = append(r.Changes, c) }

func describe(l topology.Link, names map[string]string) string {
	return fmt.Sprintf("%s %s <-> %s %s", names[l.A.Device], l.A.Port, names[l.B.Device], l.B.Port)
}

func far(l topology.Link, from string, names map[string]string) string {
	if l.A.Device == from {
		return names[l.B.Device] + " " + l.B.Port
	}
	return names[l.A.Device] + " " + l.A.Port
}

func stp(b bool) string {
	if b {
		return "blocking"
	}
	return "forwarding"
}
