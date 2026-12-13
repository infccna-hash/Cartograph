package collector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/infccna-hash/Cartograph/internal/discover"
	"github.com/infccna-hash/Cartograph/internal/outbox"
	"github.com/infccna-hash/Cartograph/internal/server"
	"github.com/infccna-hash/Cartograph/internal/snmp"
	"github.com/infccna-hash/Cartograph/internal/sweep"
)

const lab = "../../testdata/lab-001"

// Offline first: while the server is down, runs pile up in the outbox; when
// it comes back, they are all delivered, in order, exactly once.
func TestOfflineThenSync(t *testing.T) {
	store := server.NewMemory()
	srv := &server.Server{Store: store, Tokens: map[string]string{"lab": "collector-secret-0123456789"}}
	var up atomic.Bool
	h := srv.Handler()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			http.Error(w, "down for maintenance", http.StatusServiceUnavailable)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer ts.Close()

	data := t.TempDir()
	client, _ := outbox.NewClient(ts.URL, "collector-secret-0123456789", "")
	c := &Collector{
		ID: "lab", DataDir: data, KeepRuns: 2,
		Options: discover.Options{
			Scope: []string{"192.168.99.0/24", "10.0.12.0/30"}, Walker: snmp.NewReplay(lab + "/snmp"),
			Pinger: sweep.ReplayPinger{Path: lab + "/icmp.txt"}, ARPPath: lab + "/arp.txt", Concurrency: 2,
		},
	}
	ob := outbox.Outbox{Dir: filepath.Join(data, "outbox")}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, err := c.Once(ctx); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond) // distinct run IDs
	}
	if _, err := ob.Flush(ctx, client); err == nil {
		t.Fatal("flush must fail while the server is down")
	}
	if p, _ := ob.Pending(); len(p) != 3 {
		t.Fatalf("3 batches should wait in the outbox, got %d", len(p))
	}
	if dirs := c.runDirs(); len(dirs) != 2 {
		t.Errorf("keep-runs=2 should leave 2 run folders, got %d", len(dirs))
	}

	up.Store(true)
	if n, err := ob.Flush(ctx, client); err != nil || n != 3 {
		t.Fatalf("flush after recovery: %d %v", n, err)
	}
	if p, _ := ob.Pending(); len(p) != 0 {
		t.Errorf("outbox should be empty, has %d", len(p))
	}
	runs, _ := store.Runs(ctx, "lab", 10)
	if len(runs) != 3 {
		t.Errorf("server should have 3 runs, has %d", len(runs))
	}
}
