package discover

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/infccna-hash/Cartograph/internal/probe"
	"github.com/infccna-hash/Cartograph/internal/snmp"
	"github.com/infccna-hash/Cartograph/internal/sweep"
	"github.com/infccna-hash/Cartograph/internal/topology"
)

// go test ./internal/discover -update   rewrites the golden file after an
// intended change. Always read the diff before committing it.
var update = flag.Bool("update", false, "rewrite golden files")

const lab = "../../testdata/lab-001"

var labScope = []string{"192.168.99.0/24", "10.0.12.0/30"}

func init() {
	// Fixed clock: the same input must give byte-for-byte the same output.
	probe.Clock = func() time.Time { return time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC) }
}

// spyWalker records every address contacted, and can make devices silent
// or hide some of their tables, to simulate failures.
type spyWalker struct {
	inner    snmp.Walker
	silent   map[string]bool   // targets that do not answer at all
	hide     map[string]string // target -> OID subtree to return empty
	mu       sync.Mutex
	contacts map[string]bool
}

func (s *spyWalker) Walk(ctx context.Context, target, root string) ([]snmp.Varbind, error) {
	s.mu.Lock()
	if s.contacts == nil {
		s.contacts = map[string]bool{}
	}
	s.contacts[target] = true
	s.mu.Unlock()
	if s.silent[target] {
		return nil, fmt.Errorf("%s: %w (simulated)", target, snmp.ErrNoResponse)
	}
	vbs, err := s.inner.Walk(ctx, target, root)
	if prefix, ok := s.hide[target]; ok && err == nil {
		var kept []snmp.Varbind
		for _, v := range vbs {
			if !snmp.HasPrefix(v.OID, prefix) {
				kept = append(kept, v)
			}
		}
		vbs = kept
	}
	return vbs, err
}

func run(t *testing.T, w snmp.Walker) *Result {
	t.Helper()
	res, err := Run(context.Background(), Options{
		Scope: labScope, Walker: w, Pinger: sweep.ReplayPinger{Path: lab + "/icmp.txt"},
		ARPPath: lab + "/arp.txt", RunID: "test", Concurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func linkStatus(t *topology.Topology, a, b string) string {
	for _, l := range t.Links {
		if (l.A.Device == a && l.B.Device == b) || (l.A.Device == b && l.B.Device == a) {
			return l.Status
		}
	}
	return "missing"
}

func device(t *topology.Topology, id string) *topology.Device {
	for i := range t.Devices {
		if t.Devices[i].ID == id {
			return &t.Devices[i]
		}
	}
	return nil
}

// The acceptance test of Milestone 001, on the simulated lab: compare the
// discovered topology with the lab's real wiring (testdata/gen/labgen.py).
func TestLab001DiscoversTheWiring(t *testing.T) {
	topo := run(t, &spyWalker{inner: snmp.NewReplay(lab + "/snmp")}).Topology

	wantVerified := [][2]string{
		{"dev:r1", "dev:r2"}, {"dev:r1", "dev:sw1"}, {"dev:r2", "dev:sw2"}, {"dev:sw1", "dev:sw2"},
	}
	for _, p := range wantVerified {
		if s := linkStatus(topo, p[0], p[1]); s != topology.StatusVerified {
			t.Errorf("link %s-%s: %s, want verified", p[0], p[1], s)
		}
	}
	if topo.Summary.LinksVerified != 5 { // SW1-SW2 has two parallel links
		t.Errorf("verified links = %d, want 5 (two parallel SW1-SW2 cables)", topo.Summary.LinksVerified)
	}
	if s := linkStatus(topo, "dev:r2", "dev:r3"); s != topology.StatusReported {
		t.Errorf("R2-R3: %s, want reported (R3 is outside the scope)", s)
	}
	if d := device(topo, "dev:r3"); d == nil || d.Status != topology.StatusReported {
		t.Errorf("R3 should exist as a reported device: %+v", d)
	}
	for _, h := range []string{"host:192.168.99.50", "host:192.168.99.100"} {
		if d := device(topo, h); d == nil || d.Status != topology.StatusObserved {
			t.Errorf("%s should be an observed host: %+v", h, d)
		}
	}
	if d := device(topo, "host:192.168.99.77"); d != nil {
		t.Error("192.168.99.77 only has an incomplete ARP entry: it must not appear")
	}
	if len(topo.Warnings) != 0 {
		t.Errorf("unexpected warnings: %v", topo.Warnings)
	}
}

// Authorization: R3 is announced at 10.0.23.3, outside the scope. It must
// never be contacted.
func TestNeverContactsAddressesOutsideScope(t *testing.T) {
	spy := &spyWalker{inner: snmp.NewReplay(lab + "/snmp")}
	run(t, spy)
	scope, _ := ParseScope(labScope)
	for target := range spy.contacts {
		ip, _ := snmp.SplitTarget(target) // "192.168.99.11@1" is a VLAN context of .11
		if !contains(scope, ip) {
			t.Errorf("contacted %s, which is outside the scope", ip)
		}
	}
}

// Failure: SW2 stops answering SNMP. Its links can no longer be confirmed
// from its side, so they drop from verified to reported, and SW2 itself is
// only known through its neighbors.
func TestSilentSwitchDowngradesItsLinks(t *testing.T) {
	topo := run(t, &spyWalker{inner: snmp.NewReplay(lab + "/snmp"), silent: map[string]bool{"192.168.99.12": true}}).Topology
	if d := device(topo, "dev:sw2"); d == nil || d.Status != topology.StatusReported {
		t.Fatalf("SW2 should be reported, got %+v", d)
	}
	if s := linkStatus(topo, "dev:r2", "dev:sw2"); s != topology.StatusReported {
		t.Errorf("R2-SW2: %s, want reported", s)
	}
	if s := linkStatus(topo, "dev:r1", "dev:sw1"); s != topology.StatusVerified {
		t.Errorf("R1-SW1 is unaffected and must stay verified, got %s", s)
	}
}

// Failure: LLDP and CDP disabled on SW1 (its neighbor tables are empty).
// Every SW1 link is now one-sided, and the note says which side is silent.
func TestOneSidedNeighborReports(t *testing.T) {
	w := &spyWalker{inner: snmp.NewReplay(lab + "/snmp"), hide: map[string]string{"192.168.99.11": "1.0.8802"}}
	cdpHidden := &spyWalker{inner: w, hide: map[string]string{"192.168.99.11": "1.3.6.1.4.1.9.9.23"}}
	topo := run(t, cdpHidden).Topology
	for _, l := range topo.Links {
		if (l.A.Device != "dev:sw1" && l.B.Device != "dev:sw1") || l.Status == topology.StatusInferred {
			continue // hosts placed from the MAC table are not neighbor reports
		}
		if l.Status != topology.StatusReported {
			t.Errorf("%s: %s, want reported", l.ID, l.Status)
		}
		if len(l.Notes) == 0 || !strings.Contains(l.Notes[0], "SW1.lab.local was polled but does not list") {
			t.Errorf("%s: note should name SW1 as the silent side, got %v", l.ID, l.Notes)
		}
	}
}

// Golden file: the full topology for lab-001. Any change in output shows up
// as a diff in review.
func TestLab001Golden(t *testing.T) {
	topo := run(t, snmp.NewReplay(lab+"/snmp")).Topology
	got, _ := json.MarshalIndent(topo, "", "  ")
	got = append(got, '\n')
	path := lab + "/expected-topology.json"
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(lab+"/expected-topology.mmd", []byte(topology.Mermaid(topo)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(got) != string(want) {
		t.Errorf("topology differs from %s; if the change is intended, run: go test ./internal/discover -update", path)
	}
}

func TestExpandScope(t *testing.T) {
	cases := map[string]int{"192.168.99.0/24": 254, "10.0.12.0/30": 2, "10.0.12.0/31": 2, "10.0.0.5": 1}
	for s, want := range cases {
		n, err := ParseScope([]string{s})
		if err != nil {
			t.Fatal(err)
		}
		got, err := ExpandScope(n, 4096)
		if err != nil || len(got) != want {
			t.Errorf("%s: %d addresses (%v), want %d", s, len(got), err, want)
		}
	}
	n, _ := ParseScope([]string{"10.0.0.0/8"})
	if _, err := ExpandScope(n, 4096); err == nil {
		t.Error("a /8 must be refused by the host limit")
	}
	if _, err := ParseScope(nil); err == nil {
		t.Error("an empty scope must be refused")
	}
}

// When a real recording of the GNS3 lab is added (see docs/lab/gns3-lab-001.md),
// it is checked on every test run. Until then this test is skipped.
func TestLab001RealRecording(t *testing.T) {
	dir := "../../testdata/lab-001-real"
	if _, err := os.Stat(dir + "/snmp"); err != nil {
		t.Skip("no real recording yet: run the GNS3 lab with --record and add it as testdata/lab-001-real")
	}
	res, err := Run(context.Background(), Options{
		Scope: labScope, Walker: snmp.NewReplay(dir + "/snmp"), Pinger: sweep.ReplayPinger{Path: dir + "/icmp.txt"},
		ARPPath: dir + "/arp.txt", RunID: "test", Concurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	topo := res.Topology
	for _, id := range []string{"dev:r1", "dev:r2", "dev:sw1", "dev:sw2"} {
		if d := device(topo, id); d == nil || d.Status != topology.StatusVerified {
			t.Errorf("%s should be verified, got %+v", id, d)
		}
	}
	if topo.Summary.LinksVerified != 5 {
		t.Errorf("verified links = %d, want 5", topo.Summary.LinksVerified)
	}
}
