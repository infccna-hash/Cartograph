package topology

import "testing"

func TestShortName(t *testing.T) {
	cases := map[string]string{
		"R1.lab.local":          "r1",
		"R1":                    "r1",
		"SW1.lab.local(9ABC12)": "sw1",
		" sw2 ":                 "sw2",
		"10.0.23.3":             "10.0.23.3",
	}
	for in, want := range cases {
		if got := ShortName(in); got != want {
			t.Errorf("ShortName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCanonicalPort(t *testing.T) {
	same := [][]string{
		{"Gi0/1", "GigabitEthernet0/1", "gi 0/1"},
		{"Fa0/24", "FastEthernet0/24"},
		{"Te1/0/1", "TenGigabitEthernet1/0/1"},
		{"Po1", "Port-channel1"},
		{"Vl1", "Vlan1"},
	}
	for _, group := range same {
		for _, p := range group[1:] {
			if CanonicalPort(p) != CanonicalPort(group[0]) {
				t.Errorf("%q and %q should match: %q vs %q", group[0], p, CanonicalPort(group[0]), CanonicalPort(p))
			}
		}
	}
	if CanonicalPort("Gi0/1") == CanonicalPort("Gi0/10") {
		t.Error("Gi0/1 and Gi0/10 are different ports")
	}
}
