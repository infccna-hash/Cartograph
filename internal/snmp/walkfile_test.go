package snmp

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

const sample = `# a comment line
.1.3.6.1.2.1.1.1.0 = STRING: "Cisco IOS Software, line one
line two with a \"quote\""
.1.3.6.1.2.1.1.2.0 = OID: .1.3.6.1.4.1.9.1.1041
.1.3.6.1.2.1.1.3.0 = Timeticks: (8640000) 1 day, 0:00:00.00
.1.3.6.1.2.1.1.4.0 = ""
.1.3.6.1.2.1.2.2.1.6.1 = Hex-STRING: 50 00 00 01
00 00
.1.3.6.1.2.1.2.2.1.6.2 = STRING: 50:0:0:4:0:1
.1.3.6.1.2.1.2.2.1.8.1 = INTEGER: up(1)
.1.3.6.1.2.1.2.2.1.8.2 = INTEGER: 7
.1.3.6.1.2.1.31.1.1.1.15.1 = Gauge32: 1000
.1.3.6.1.2.1.4.20.1.3.10.0.12.1 = IpAddress: 255.255.255.252
.1.3.6.1.2.1.99.0 = No Such Object available on this agent at this OID
`

func TestParseWalk(t *testing.T) {
	vbs, err := ParseWalk(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	if len(vbs) != 10 {
		t.Fatalf("got %d varbinds, want 10 (No Such Object must be skipped)", len(vbs))
	}
	by := map[string]Varbind{}
	for _, v := range vbs {
		by[v.OID] = v
	}

	if got := by["1.3.6.1.2.1.1.1.0"].String(); got != "Cisco IOS Software, line one\nline two with a \"quote\"" {
		t.Errorf("multi-line string: got %q", got)
	}
	if got := by["1.3.6.1.2.1.1.2.0"].Text; got != "1.3.6.1.4.1.9.1.1041" {
		t.Errorf("OID value: got %q", got)
	}
	if got := by["1.3.6.1.2.1.1.3.0"].Uint; got != 8640000 {
		t.Errorf("Timeticks: got %d", got)
	}
	if got := by["1.3.6.1.2.1.1.4.0"]; got.Kind != KindOctets || len(got.Bytes) != 0 {
		t.Errorf("empty string: got %+v", got)
	}
	if mac, ok := by["1.3.6.1.2.1.2.2.1.6.1"].MAC(); !ok || mac != "50:00:00:01:00:00" {
		t.Errorf("hex MAC continued on next line: got %q %v", mac, ok)
	}
	if mac, ok := by["1.3.6.1.2.1.2.2.1.6.2"].MAC(); !ok || mac != "50:00:00:04:00:01" {
		t.Errorf("display-hint MAC: got %q %v", mac, ok)
	}
	if n, _ := by["1.3.6.1.2.1.2.2.1.8.1"].Number(); n != 1 {
		t.Errorf("enum INTEGER up(1): got %d", n)
	}
	if n, _ := by["1.3.6.1.2.1.2.2.1.8.2"].Number(); n != 7 {
		t.Errorf("plain INTEGER: got %d", n)
	}
	if ip, ok := by["1.3.6.1.2.1.4.20.1.3.10.0.12.1"].IPv4(); !ok || ip != "255.255.255.252" {
		t.Errorf("IpAddress: got %q", ip)
	}
}

func TestParseWalkRejectsSymbolicOIDs(t *testing.T) {
	_, err := ParseWalk(strings.NewReader(`SNMPv2-MIB::sysName.0 = STRING: R1` + "\n"))
	if err == nil || !strings.Contains(err.Error(), "-On") {
		t.Fatalf("want an error telling the user to use -On, got %v", err)
	}
}

// Whatever we write must read back identically: that is what makes
// --record followed by --replay trustworthy.
func TestWriteThenParseRoundTrip(t *testing.T) {
	in, err := ParseWalk(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := WriteWalk(&buf, in); err != nil {
		t.Fatal(err)
	}
	out, err := ParseWalk(&buf)
	if err != nil {
		t.Fatalf("re-parse: %v\n%s", err, buf.String())
	}
	if len(in) != len(out) {
		t.Fatalf("round trip changed count: %d -> %d", len(in), len(out))
	}
	for i := range in {
		if in[i].OID != out[i].OID || in[i].String() != out[i].String() || in[i].Kind != out[i].Kind {
			t.Errorf("varbind %d changed:\n in  %+v\n out %+v", i, in[i], out[i])
		}
	}
}

func TestCompareOIDIsNumeric(t *testing.T) {
	if CompareOID("1.3.6.1.2", "1.3.6.1.10") >= 0 {
		t.Error("1.3.6.1.2 must sort before 1.3.6.1.10")
	}
	if !HasPrefix("1.3.6.1.2.1.1.5.0", "1.3.6.1.2.1.1") || HasPrefix("1.3.6.1.2.10", "1.3.6.1.2.1") {
		t.Error("HasPrefix must compare whole numbers")
	}
}

func TestReplayWalksSubtreeAndReportsSilence(t *testing.T) {
	r := NewReplay("../../testdata/lab-001/snmp")
	vbs, err := r.Walk(context.Background(), "192.168.99.1", "1.3.6.1.2.1.1")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vbs {
		if !HasPrefix(v.OID, "1.3.6.1.2.1.1") {
			t.Errorf("OID %s is outside the walked subtree", v.OID)
		}
	}
	if len(vbs) != 6 {
		t.Errorf("system group: got %d varbinds, want 6", len(vbs))
	}
	if _, err := r.Walk(context.Background(), "192.0.2.1", "1.3.6.1.2.1.1"); err == nil {
		t.Error("a target without a recording must behave like a silent agent")
	}
}
