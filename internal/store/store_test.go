package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/infccna-hash/Cartograph/internal/probe"
)

func TestAppendThenRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "facts.jsonl")
	w, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	recs := []Record{
		{Run: "r1", Subject: "192.168.99.1", Attribute: "snmp.sysName", Fact: probe.Known("R1", "snmp:192.168.99.1:sysName")},
		{Run: "r1", Subject: "192.168.99.9", Attribute: "snmp.system", Fact: probe.Unknown("snmp:192.168.99.9", "timeout")},
	}
	if err := w.Append(recs...); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(path)
	defer f.Close()
	got, err := Read(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Value != "R1" || got[1].Status != probe.StatusUnknown || got[1].Note != "timeout" {
		t.Errorf("read back %+v", got)
	}
}
