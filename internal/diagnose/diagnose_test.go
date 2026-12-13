package diagnose

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/infccna-hash/Cartograph/internal/discover"
	"github.com/infccna-hash/Cartograph/internal/events"
	"github.com/infccna-hash/Cartograph/internal/rundir"
	"github.com/infccna-hash/Cartograph/internal/snmp"
	"github.com/infccna-hash/Cartograph/internal/sweep"
)

var scope = []string{"192.168.99.0/24", "10.0.12.0/30"}

// load runs a recorded scenario folder through discovery, like a collector
// would. collector.txt says which addresses the collector had, so the
// topology knows where we observe from (needed for impact analysis).
func load(t *testing.T, dir string) *rundir.Run {
	t.Helper()
	res, err := discover.Run(context.Background(), discover.Options{
		Scope: scope, Walker: snmp.NewReplay(dir + "/snmp"), Pinger: sweep.ReplayPinger{Path: dir + "/icmp.txt"},
		ARPPath: dir + "/arp.txt", RunID: "test", Concurrency: 1,
		CollectorIPs: discover.ReadCollectorFile(dir + "/collector.txt"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return &rundir.Run{Dir: dir, Topology: res.Topology, Devices: res.Devices}
}

func scenario(t *testing.T, name string) ([]Diagnosis, []events.Event) {
	t.Helper()
	base := "../../testdata/scenarios/" + name
	prev, cur := load(t, base+"/t0"), load(t, base+"/t1")
	evs := events.Detect(prev, cur, nil)
	return Run(Input{Prev: prev, Cur: cur, Events: evs}), evs
}

func line(d Diagnosis) string {
	return fmt.Sprintf("%s [%s] cut=%s", d.ID, d.Confidence, strings.Join(d.CutOffOrNone(), ","))
}

// CutOffOrNone is a test helper for readable expectations.
func (d Diagnosis) CutOffOrNone() []string {
	if len(d.Impact.CutOff) == 0 {
		return []string{"-"}
	}
	return d.Impact.CutOff
}

// Each recorded failure must be explained by exactly the diagnosis a network
// engineer would give, with the right confidence and impact.
func TestScenarioDiagnoses(t *testing.T) {
	cases := map[string][]string{
		"healthy":           nil,
		"link-down":         {"link-down|dev:r1/gigabitethernet0/0<->dev:r2/gigabitethernet0/0 [high] cut=-"},
		"admin-shutdown":    {"admin-shutdown|dev:r2|GigabitEthernet0/0 [high] cut=-"},
		"ospf-mtu-mismatch": {"ospf-mtu|dev:r1+dev:r2 [high] cut=-"},
		"subnet-mismatch":   {"subnet-mismatch|dev:r1+dev:r2 [high] cut=-"},
		"interface-errors":  {"errors|dev:sw2|GigabitEthernet1/0 [medium] cut=-"},
		"switch-down":       {"device-down|dev:sw2 [high] cut=192.168.99.50"},
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			diags, _ := scenario(t, name)
			var got []string
			for _, d := range diags {
				got = append(got, line(d))
			}
			sort.Strings(got)
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("diagnoses:\n  got:\n    %s\n  want:\n    %s", strings.Join(got, "\n    "), strings.Join(want, "\n    "))
			}
		})
	}
}

// One root cause, one diagnosis: every event in a failure scenario must be
// explained by a real rule, not left over as "unexplained".
func TestEveryEventIsExplained(t *testing.T) {
	for _, name := range []string{"link-down", "admin-shutdown", "ospf-mtu-mismatch", "subnet-mismatch", "interface-errors", "switch-down"} {
		diags, evs := scenario(t, name)
		explained := map[string]bool{}
		for _, d := range diags {
			if strings.HasPrefix(d.ID, "event|") {
				t.Errorf("%s: unexplained event %s", name, d.Title)
			}
			if len(d.Evidence) == 0 || len(d.Recommendations) == 0 {
				t.Errorf("%s: %s has no evidence or no recommendation", name, d.ID)
			}
			for _, k := range d.Symptoms {
				explained[k] = true
			}
		}
		for _, ev := range evs {
			if ev.Severity != events.SevInfo && !explained[ev.Key] {
				t.Errorf("%s: event %s is not claimed by any diagnosis", name, ev.Key)
			}
		}
	}
}

// Static checks work on a single run (no change needed): a lab that starts
// with an MTU mismatch is reported on the first collection.
func TestStaticMTUOnFirstRun(t *testing.T) {
	cur := load(t, "../../testdata/scenarios/ospf-mtu-mismatch/t1")
	diags := Run(Input{Prev: cur, Cur: cur})
	found := false
	for _, d := range diags {
		if strings.HasPrefix(d.ID, "static-mtu|") {
			found = true
		}
	}
	if !found {
		t.Errorf("expected a static MTU finding, got %v", diags)
	}
}
