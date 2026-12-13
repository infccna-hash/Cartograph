package sweep

import (
	"context"
	"strings"
	"testing"
)

func TestParseProcNetARPSkipsIncomplete(t *testing.T) {
	in := `IP address       HW type     Flags       HW address            Mask     Device
192.168.99.1     0x1         0x2         50:00:00:01:00:01     *        ens3
192.168.99.77    0x1         0x0         00:00:00:00:00:00     *        ens3
192.168.99.12    0x1         0x6         50:00:00:04:80:01     *        ens3
`
	got, err := ParseProcNetARP(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 complete entries (the 0x0 one never got an ARP reply), got %+v", got)
	}
	if got[0].IP != "192.168.99.1" || got[0].MAC != "50:00:00:01:00:01" || got[0].Interface != "ens3" {
		t.Errorf("first entry = %+v", got[0])
	}
}

func TestReplayPingerOnlyAnswersForTargets(t *testing.T) {
	p := ReplayPinger{Path: "../../testdata/lab-001/icmp.txt"}
	got, err := p.Sweep(context.Background(), []string{"192.168.99.1", "192.168.99.200"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["192.168.99.1"]; !ok || len(got) != 1 {
		t.Errorf("got %v", got)
	}
}
