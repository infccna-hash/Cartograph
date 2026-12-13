package collect

import (
	"context"
	"testing"

	"github.com/infccna-hash/Cartograph/internal/snmp"
)

func pollR1(t *testing.T) *Device {
	t.Helper()
	d, err := Poll(context.Background(), snmp.NewReplay("../../testdata/lab-001/snmp"), "192.168.99.1")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestPollReadsIdentityAndInterfaces(t *testing.T) {
	d := pollR1(t)
	if d.SysName.Value != "R1.lab.local" || d.SysName.Status != "known" {
		t.Errorf("sysName fact: %+v", d.SysName)
	}
	if d.SysName.Source != "snmp:192.168.99.1:sysName" {
		t.Errorf("every fact must name its source, got %q", d.SysName.Source)
	}
	if len(d.Interfaces) != 6 {
		t.Fatalf("got %d interfaces, want 6", len(d.Interfaces))
	}
	gi1 := d.Interfaces[1]
	if gi1.Descr != "GigabitEthernet0/1" || gi1.Name != "Gi0/1" || gi1.Admin != "up" || gi1.Oper != "up" ||
		gi1.MAC != "50:00:00:01:00:01" || gi1.SpeedMbps != 1000 || gi1.Alias != "to SW1 Gi0/0" {
		t.Errorf("Gi0/1 = %+v", gi1)
	}
	gi3 := d.Interfaces[3]
	if gi3.Admin != "down" {
		t.Errorf("unused Gi0/3 should be admin down (shutdown), got %+v", gi3)
	}
	if lo := d.Interfaces[5]; lo.MAC != "" {
		t.Errorf("a loopback has no MAC; got %q (never invent one)", lo.MAC)
	}
}

func TestPollReadsAddressesAndARP(t *testing.T) {
	d := pollR1(t)
	want := map[string]string{"1.1.1.1": "1.1.1.1/32", "10.0.12.1": "10.0.12.0/30", "192.168.99.1": "192.168.99.0/24"}
	if len(d.Addresses) != len(want) {
		t.Fatalf("addresses: %+v", d.Addresses)
	}
	for _, a := range d.Addresses {
		if want[a.IP] != a.Network {
			t.Errorf("%s: network %q, want %q", a.IP, a.Network, want[a.IP])
		}
	}
	found := false
	for _, e := range d.ARP {
		if e.IP == "192.168.99.100" && e.MAC == "0c:4d:7e:aa:00:64" && e.IfIndex == 2 && e.Type == "dynamic" {
			found = true
		}
	}
	if !found {
		t.Errorf("R1's ARP entry for the collector is missing: %+v", d.ARP)
	}
}

func TestPollReadsLLDPAndCDPNeighbors(t *testing.T) {
	d := pollR1(t)
	var lldp, cdp []Neighbor
	for _, n := range d.Neighbors {
		if n.Protocol == "lldp" {
			lldp = append(lldp, n)
		} else {
			cdp = append(cdp, n)
		}
	}
	if len(lldp) != 2 || len(cdp) != 2 {
		t.Fatalf("want 2 LLDP + 2 CDP neighbors, got %d + %d", len(lldp), len(cdp))
	}
	// LLDP on IOS uses short names; CDP uses long ones. Both are kept as reported.
	l := lldp[1]
	if l.LocalPort != "Gi0/1" || l.RemoteName != "SW1.lab.local" || l.RemotePort != "Gi0/0" ||
		l.RemoteMgmtIP != "192.168.99.11" || l.RemoteChassis != "50:00:00:03:00:00" {
		t.Errorf("LLDP neighbor on Gi0/1 = %+v", l)
	}
	c := cdp[1]
	if c.LocalPort != "GigabitEthernet0/1" || c.LocalIfIndex != 2 || c.RemoteName != "SW1.lab.local" ||
		c.RemotePort != "GigabitEthernet0/0" || c.RemoteMgmtIP != "192.168.99.11" {
		t.Errorf("CDP neighbor on Gi0/1 = %+v", c)
	}
}

func TestPollSilentDevice(t *testing.T) {
	_, err := Poll(context.Background(), snmp.NewReplay("../../testdata/lab-001/snmp"), "192.168.99.50")
	if err == nil {
		t.Fatal("a device without SNMP must return an error, not an empty device")
	}
}
