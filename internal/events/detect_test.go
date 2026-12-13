package events

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/infccna-hash/Cartograph/internal/discover"
	"github.com/infccna-hash/Cartograph/internal/rundir"
	"github.com/infccna-hash/Cartograph/internal/snmp"
	"github.com/infccna-hash/Cartograph/internal/sweep"
)

var scope = []string{"192.168.99.0/24", "10.0.12.0/30"}

// Load runs a recorded scenario folder through discovery, like a collector would.
func load(t *testing.T, dir string) *rundir.Run {
	t.Helper()
	res, err := discover.Run(context.Background(), discover.Options{
		Scope: scope, Walker: snmp.NewReplay(dir + "/snmp"), Pinger: sweep.ReplayPinger{Path: dir + "/icmp.txt"},
		ARPPath: dir + "/arp.txt", RunID: "test", Concurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &rundir.Run{Dir: dir, Topology: res.Topology, Devices: res.Devices}
}

func scenario(t *testing.T, name string) []Event {
	base := "../../testdata/scenarios/" + name
	return Detect(load(t, base+"/t0"), load(t, base+"/t1"), nil)
}

func summary(evs []Event) []string {
	var out []string
	for _, e := range evs {
		out = append(out, fmt.Sprintf("%s %s %s", e.Kind, e.DeviceName, e.Subject))
	}
	sort.Strings(out)
	return out
}

// Each recorded failure must produce exactly the events a network engineer
// would expect, and nothing else. testdata/gen/labgen.py defines the failures.
func TestScenarioEvents(t *testing.T) {
	cases := map[string][]string{
		"healthy": nil,
		"link-down": {
			"interface-down R1.lab.local GigabitEthernet0/0",
			"interface-down R2.lab.local GigabitEthernet0/0",
			"neighbor-lost R1.lab.local dev:r1/gigabitethernet0/0<->dev:r2/gigabitethernet0/0",
			"ospf-adjacency-down R1.lab.local 10.0.12.2",
			"ospf-adjacency-down R2.lab.local 10.0.12.1",
		},
		"admin-shutdown": {
			"interface-down R1.lab.local GigabitEthernet0/0",
			"interface-shutdown R2.lab.local GigabitEthernet0/0",
			"neighbor-lost R1.lab.local dev:r1/gigabitethernet0/0<->dev:r2/gigabitethernet0/0",
			"ospf-adjacency-down R1.lab.local 10.0.12.2",
			"ospf-adjacency-down R2.lab.local 10.0.12.1",
		},
		"ospf-mtu-mismatch": {
			"mtu-changed R2.lab.local GigabitEthernet0/0",
			"ospf-adjacency-down R1.lab.local 10.0.12.2",
			"ospf-adjacency-down R2.lab.local 10.0.12.1",
		},
		"subnet-mismatch": {
			"address-changed R2.lab.local GigabitEthernet0/0",
			"ospf-adjacency-down R1.lab.local 10.0.12.2",
			"ospf-adjacency-down R2.lab.local 10.0.12.1",
		},
		"interface-errors": {
			"errors-increasing SW2.lab.local GigabitEthernet1/0",
		},
		"switch-down": {
			"device-unreachable SW2.lab.local ",
			"host-unreachable 192.168.99.50 192.168.99.50",
			"interface-down R2.lab.local GigabitEthernet0/1",
			"interface-down SW1.lab.local GigabitEthernet0/1",
			"interface-down SW1.lab.local GigabitEthernet0/2",
			"neighbor-lost R2.lab.local dev:r2/gigabitethernet0/1<->dev:sw2/gigabitethernet0/0",
			"neighbor-lost SW1.lab.local dev:sw1/gigabitethernet0/1<->dev:sw2/gigabitethernet0/1",
			"neighbor-lost SW1.lab.local dev:sw1/gigabitethernet0/2<->dev:sw2/gigabitethernet0/2",
			"ospf-adjacency-down R1.lab.local 192.168.99.2",
			"ospf-adjacency-down R2.lab.local 192.168.99.1",
		},
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			got := summary(scenario(t, name))
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("events:\n  got:\n    %s\n  want:\n    %s", strings.Join(got, "\n    "), strings.Join(want, "\n    "))
			}
		})
	}
}

func TestEveryEventHasEvidence(t *testing.T) {
	for _, name := range []string{"link-down", "switch-down", "interface-errors"} {
		for _, e := range scenario(t, name) {
			if len(e.Evidence) == 0 {
				t.Errorf("%s: event %s has no evidence", name, e.Key)
			}
		}
	}
}

func TestBaselineDeviationRaisedOnceThenRestored(t *testing.T) {
	base := "../../testdata/scenarios/link-down"
	good, broken := load(t, base+"/t0"), load(t, base+"/t1")
	baseline := good.Topology

	count := func(evs []Event, kind string) int {
		n := 0
		for _, e := range evs {
			if e.Kind == kind {
				n++
			}
		}
		return n
	}
	if n := count(Detect(good, broken, baseline), KindBaselineDeviation); n == 0 {
		t.Error("breaking a link must raise a baseline deviation")
	}
	if n := count(Detect(broken, broken, baseline), KindBaselineDeviation); n != 0 {
		t.Errorf("an unchanged deviation must not be raised again, got %d", n)
	}
	if n := count(Detect(broken, good, baseline), KindBaselineRestored); n == 0 {
		t.Error("repairing the link must raise baseline-restored")
	}
}
