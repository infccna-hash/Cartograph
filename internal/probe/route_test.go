package probe

import (
	"strings"
	"testing"
)

// Run with: go test ./...
// Tests use fake file contents, so they give the same answer on any machine.

func TestHexToIPv4(t *testing.T) {
	cases := map[string]string{
		"0101A8C0": "192.168.1.1",
		"010200C0": "192.0.2.1",
		"FE01A8C0": "192.168.1.254",
		"00000000": "0.0.0.0",
	}
	for in, want := range cases {
		got, err := HexToIPv4(in)
		if err != nil {
			t.Fatalf("HexToIPv4(%q) error: %v", in, err)
		}
		if got.String() != want {
			t.Errorf("HexToIPv4(%q) = %s, want %s", in, got, want)
		}
	}
	if _, err := HexToIPv4("zz"); err == nil {
		t.Error("expected an error for invalid hex")
	}
}

func TestParseDefaultRoutes(t *testing.T) {
	// Two default routes (wired metric 100, Wi-Fi metric 600),
	// one connected network, and one garbage line.
	table := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" +
		"wlan0\t00000000\tFE01A8C0\t0003\t0\t0\t600\t00000000\t0\t0\t0\n" +
		"eth0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"eth0\t0001A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n" +
		"garbage line\n"

	routes, err := ParseDefaultRoutes(strings.NewReader(table))
	if err != nil {
		t.Fatal(err)
	}
	if len(routes) != 2 {
		t.Fatalf("got %d default routes, want 2: %+v", len(routes), routes)
	}
	if routes[0].Interface != "eth0" || routes[0].Gateway != "192.168.1.1" || routes[0].Metric != 100 {
		t.Errorf("best route wrong: %+v", routes[0])
	}
	if routes[1].Gateway != "192.168.1.254" {
		t.Errorf("second route wrong: %+v", routes[1])
	}
}

func TestParseDefaultRoutesNone(t *testing.T) {
	table := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" +
		"eth0\t0001A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n"
	routes, err := ParseDefaultRoutes(strings.NewReader(table))
	if err != nil {
		t.Fatal(err)
	}
	if len(routes) != 0 {
		t.Errorf("expected no default routes, got %+v", routes)
	}
}
