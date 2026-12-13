// Package discover runs one complete discovery of a network:
//
//  1. ICMP sweep of every address in scope        -> which addresses are alive
//  2. read the collector's ARP cache              -> MAC addresses on our subnets
//  3. SNMP poll of each live address              -> identity, interfaces, IPs, ARP, neighbors
//  4. follow LLDP/CDP management addresses        -> poll neighbors we did not ping
//     (only if they are inside the scope)
//  5. build the topology from all of it
//
// AUTHORIZATION (constitution rule 3): Cartograph only sends packets to
// addresses inside the scope the operator gave. A neighbor announced with an
// address outside the scope is recorded as "reported" but never contacted.
package discover

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"

	"github.com/infccna-hash/Cartograph/internal/collect"
	"github.com/infccna-hash/Cartograph/internal/probe"
	"github.com/infccna-hash/Cartograph/internal/snmp"
	"github.com/infccna-hash/Cartograph/internal/store"
	"github.com/infccna-hash/Cartograph/internal/sweep"
	"github.com/infccna-hash/Cartograph/internal/topology"
)

// DefaultMaxHosts stops a typo like 10.0.0.0/8 (16 million addresses) from
// turning a lab test into a network scan.
const DefaultMaxHosts = 4096

// Options configure a run.
type Options struct {
	Scope       []string // CIDR blocks we are allowed to contact, e.g. "192.168.99.0/24"
	Seeds       []string // extra addresses to poll even if they do not answer ping
	Walker      snmp.Walker
	Pinger      sweep.Pinger
	ARPPath     string // usually /proc/net/arp; "" to skip
	MaxHosts    int
	Concurrency int       // parallel SNMP polls
	Log         io.Writer // progress messages; nil for silence
	RunID       string
	// CollectorIPs are this machine's own addresses (marks "us" on the map,
	// which is where impact analysis starts).
	CollectorIPs []string
}

// Result is everything a run produced.
type Result struct {
	Input    topology.Input
	Topology *topology.Topology
	Facts    []store.Record
	Devices  []*collect.Device
}

// Run performs the discovery.
func Run(ctx context.Context, o Options) (*Result, error) {
	if o.Walker == nil || o.Pinger == nil {
		return nil, errors.New("discover: Walker and Pinger are required")
	}
	if o.MaxHosts == 0 {
		o.MaxHosts = DefaultMaxHosts
	}
	if o.Concurrency == 0 {
		o.Concurrency = 16
	}
	logf := func(format string, a ...any) {
		if o.Log != nil {
			fmt.Fprintf(o.Log, format+"\n", a...)
		}
	}

	scope, err := ParseScope(o.Scope)
	if err != nil {
		return nil, err
	}
	targets, err := ExpandScope(scope, o.MaxHosts)
	if err != nil {
		return nil, err
	}
	res := &Result{}
	in := &res.Input
	in.GeneratedAt = probe.Now()
	in.CollectorIPs = o.CollectorIPs
	in.SNMPFailures = map[string]string{}
	for _, s := range scope {
		in.Scope = append(in.Scope, s.String())
	}
	fact := func(subject, attr string, f probe.Fact) {
		res.Facts = append(res.Facts, store.Record{Run: o.RunID, Subject: subject, Attribute: attr, Fact: f})
	}

	// 1. ICMP sweep.
	logf("[1/4] ICMP sweep of %d addresses in %s", len(targets), strings.Join(in.Scope, ", "))
	in.SweepTime = probe.Now()
	alive, err := o.Pinger.Sweep(ctx, targets)
	if err != nil {
		return nil, fmt.Errorf("ICMP sweep: %w", err)
	}
	in.Reachable = alive
	for _, ip := range sortedIPs(keys(alive)) {
		f := probe.Known(map[string]any{"rtt_ms": float64(alive[ip].Microseconds()) / 1000}, "icmp:"+ip)
		if alive[ip] == 0 { // a replayed run does not know the round-trip time
			f = probe.Known(map[string]any{"replied": true}, "icmp:"+ip)
			f.Note = "round-trip time not recorded"
		}
		fact(ip, "icmp.echo_reply", f)
	}
	fact(strings.Join(in.Scope, ","), "icmp.sweep", probe.Known(map[string]any{
		"addresses": len(targets), "replied": len(alive),
	}, "icmp"))
	logf("      %d replied (silence is not proof of absence: ICMP may be filtered)", len(alive))

	// 2. Local ARP cache.
	if o.ARPPath != "" {
		in.ARPTime = probe.Now()
		entries, err := sweep.ReadARP(o.ARPPath)
		if err != nil {
			fact("collector", "arp.table", probe.Unknown("file:"+o.ARPPath, err.Error()))
			logf("[2/4] ARP cache: could not read %s: %v", o.ARPPath, err)
		} else {
			in.LocalARP = entries
			for _, e := range entries {
				fact(e.IP, "arp.mac", probe.Known(e.MAC, "file:"+sweep.ProcNetARP))
			}
			logf("[2/4] ARP cache: %d complete entries", len(entries))
		}
	}

	// 3 + 4. SNMP poll, in waves. Wave 1 = live addresses + seeds. Each later
	// wave = in-scope management addresses announced by neighbors that we
	// have not polled yet.
	owned := map[string]bool{} // addresses configured on a device we already polled
	tried := map[string]bool{}
	wave := sortedIPs(append(keys(alive), inScope(o.Seeds, scope)...))
	for round := 1; len(wave) > 0; round++ {
		logf("[3/4] SNMP poll, wave %d: %d addresses", round, len(wave))
		polled, failures := pollAll(ctx, o.Walker, wave, o.Concurrency, owned, tried)
		for ip, why := range failures {
			in.SNMPFailures[ip] = why
			fact(ip, "snmp.system", probe.Unknown("snmp:"+ip, why))
		}
		var next []string
		for _, d := range polled {
			name, _ := d.SysName.Value.(string)
			logf("      %-15s answered: %s (%d interfaces, %d neighbors)", d.Target, name, len(d.Interfaces), len(d.Neighbors))
			res.Devices = append(res.Devices, d)
			res.Facts = append(res.Facts, deviceFacts(o.RunID, d)...)
			for _, n := range d.Neighbors {
				ip := n.RemoteMgmtIP
				if ip != "" && !tried[ip] && !owned[ip] && contains(scope, ip) {
					next = append(next, ip)
				}
			}
		}
		wave = sortedIPs(unique(next))
	}
	sort.Slice(res.Devices, func(i, j int) bool { return collect.IPLess(res.Devices[i].Target, res.Devices[j].Target) })
	in.Devices = res.Devices

	// 5. Topology.
	logf("[4/4] building topology")
	res.Topology = topology.Build(*in)
	return res, nil
}

// pollAll polls addresses in parallel, skipping any address that turns out
// to belong to a device we already polled (a router with 3 IPs is polled once).
func pollAll(ctx context.Context, w snmp.Walker, ips []string, workers int, owned, tried map[string]bool) ([]*collect.Device, map[string]string) {
	var mu sync.Mutex
	var out []*collect.Device
	failures := map[string]string{}
	jobs := make(chan string)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ip := range jobs {
				mu.Lock()
				skip := owned[ip] || tried[ip]
				tried[ip] = true
				mu.Unlock()
				if skip {
					continue
				}
				d, err := collect.Poll(ctx, w, ip)
				mu.Lock()
				if err != nil {
					failures[ip] = err.Error()
				} else {
					out = append(out, d)
					for _, a := range d.Addresses {
						owned[a.IP] = true
					}
				}
				mu.Unlock()
			}
		}()
	}
	for _, ip := range ips {
		jobs <- ip
	}
	close(jobs)
	wg.Wait()
	return out, failures
}

// deviceFacts flattens a device snapshot into fact records for the store.
// Subject is the polled address; attributes are namespaced by MIB area.
func deviceFacts(run string, d *collect.Device) []store.Record {
	at := d.ObservedAt
	rec := func(attr, table string, v any) store.Record {
		return store.Record{Run: run, Subject: d.Target, Attribute: attr, Fact: probe.Fact{
			Value: v, Status: probe.StatusKnown, Source: "snmp:" + d.Target + ":" + table, ObservedAt: at,
		}}
	}
	out := []store.Record{
		{Run: run, Subject: d.Target, Attribute: "snmp.sysName", Fact: d.SysName},
		{Run: run, Subject: d.Target, Attribute: "snmp.sysDescr", Fact: d.SysDescr},
		{Run: run, Subject: d.Target, Attribute: "snmp.sysObjectID", Fact: d.SysObject},
		{Run: run, Subject: d.Target, Attribute: "snmp.sysUpTime", Fact: d.SysUpTime},
	}
	for _, i := range d.Interfaces {
		out = append(out, rec(fmt.Sprintf("if.%d", i.IfIndex), "ifTable", i))
	}
	for _, a := range d.Addresses {
		out = append(out, rec("ip.address."+a.IP, "ipAddrTable", a))
	}
	for _, e := range d.ARP {
		out = append(out, rec("arp."+e.IP, "ipNetToMediaTable", e))
	}
	for _, n := range d.Neighbors {
		table := "lldpRemTable"
		if n.Protocol == "cdp" {
			table = "cdpCacheTable"
		}
		out = append(out, rec(n.Protocol+".neighbor."+n.LocalPort, table, n))
	}
	for _, c := range d.Counters {
		out = append(out, rec(fmt.Sprintf("if.%d.counters", c.IfIndex), "ifTable+ifXTable", c))
	}
	for _, n := range d.OSPF {
		out = append(out, rec("ospf.neighbor."+n.Address, "ospfNbrTable", n))
	}
	for _, f := range d.FDB {
		out = append(out, rec(fmt.Sprintf("fdb.%d.%s", f.VLAN, f.MAC), "dot1dTpFdbTable", f))
	}
	for _, w := range d.Warnings {
		out = append(out, store.Record{Run: run, Subject: d.Target, Attribute: "snmp.warning",
			Fact: probe.Fact{Value: w, Status: probe.StatusKnown, Source: "cartograph", ObservedAt: at}})
	}
	return out
}
