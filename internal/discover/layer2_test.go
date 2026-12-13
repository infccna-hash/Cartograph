package discover

import (
	"context"
	"testing"

	"github.com/infccna-hash/Cartograph/internal/diff"
	"github.com/infccna-hash/Cartograph/internal/snmp"
	"github.com/infccna-hash/Cartograph/internal/sweep"
	"github.com/infccna-hash/Cartograph/internal/topology"
)

func runDir(t *testing.T, dir string, scope ...string) *topology.Topology {
	t.Helper()
	res, err := Run(context.Background(), Options{
		Scope: scope, Walker: snmp.NewReplay(dir + "/snmp"), Pinger: sweep.ReplayPinger{Path: dir + "/icmp.txt"},
		ARPPath: dir + "/arp.txt", RunID: "test", Concurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return res.Topology
}

func hostLink(topo *topology.Topology, host string) *topology.Link {
	for i, l := range topo.Links {
		if l.A.Device == host || l.B.Device == host {
			return &topo.Links[i]
		}
	}
	return nil
}

// Milestone 002 acceptance (simulated): every host lands on its real switch
// port, in its real VLAN; the redundant link is shown as STP-blocked.
func TestLab002PlacesHostsOnSwitchPorts(t *testing.T) {
	topo := runDir(t, "../../testdata/lab-002", "192.168.99.0/24", "10.0.12.0/30", "192.168.10.0/24")
	want := map[string][2]string{ // host -> switch, port (from testdata/gen/labgen.py)
		"host:192.168.99.100": {"dev:sw1", "GigabitEthernet1/0"},
		"host:192.168.99.50":  {"dev:sw2", "GigabitEthernet1/0"},
		"host:192.168.10.10":  {"dev:sw1", "GigabitEthernet1/1"},
		"host:192.168.10.20":  {"dev:sw2", "GigabitEthernet1/1"},
	}
	for host, w := range want {
		l := hostLink(topo, host)
		if l == nil {
			t.Errorf("%s was not placed", host)
			continue
		}
		sw := l.B
		if sw.Device == host {
			sw = l.A
		}
		if sw.Device != w[0] || sw.Port != w[1] || l.Status != topology.StatusInferred {
			t.Errorf("%s placed on %s %s (%s), want %s %s inferred", host, sw.Device, sw.Port, l.Status, w[0], w[1])
		}
	}
	blocked := 0
	for _, l := range topo.Links {
		if l.STPBlocked {
			blocked++
			if l.A.Port != "GigabitEthernet0/2" {
				t.Errorf("STP should block the second SW1-SW2 link, got %s", l.ID)
			}
		}
	}
	if blocked != 1 {
		t.Errorf("want exactly 1 STP-blocked link, got %d", blocked)
	}
	if len(topo.VLANs) != 2 || topo.VLANs[1].ID != 10 || topo.VLANs[1].Name != "SERVERS" || len(topo.VLANs[1].Hosts) != 2 {
		t.Errorf("VLANs = %+v", topo.VLANs)
	}
	for _, d := range topo.Devices {
		if d.ID == "dev:sw1" && (d.Model != "IOSvL2" || d.Serial == "") {
			t.Errorf("SW1 inventory missing: %+v", d)
		}
	}
}

func TestDiffSeesSwitchFailure(t *testing.T) {
	scope := []string{"192.168.99.0/24", "10.0.12.0/30"}
	before := runDir(t, "../../testdata/scenarios/switch-down/t0", scope...)
	after := runDir(t, "../../testdata/scenarios/switch-down/t1", scope...)
	r := diff.Compare(before, after)
	got := map[string]bool{}
	for _, c := range r.Changes {
		got[c.Kind+" "+c.ID] = true
	}
	for _, want := range []string{
		"removed dev:sw2",
		"removed dev:r2/gigabitethernet0/1<->dev:sw2/gigabitethernet0/0",
	} {
		if !got[want] {
			t.Errorf("missing change %q in %+v", want, r.Changes)
		}
	}
	if same := diff.Compare(before, before); len(same.Changes) != 0 {
		t.Errorf("a topology compared with itself must have no changes: %+v", same.Changes)
	}
}
