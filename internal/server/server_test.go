package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/infccna-hash/Cartograph/internal/api"
	"github.com/infccna-hash/Cartograph/internal/events"
	"github.com/infccna-hash/Cartograph/internal/probe"
	"github.com/infccna-hash/Cartograph/internal/store"
	"github.com/infccna-hash/Cartograph/internal/topology"
)

const tokA = "secret-for-lab-a-0123456789"

func batch(collector, run, generated string) *api.Batch {
	b := &api.Batch{
		Version: api.Version, Collector: collector, RunID: run,
		Topology: &topology.Topology{Schema: topology.SchemaVersion, GeneratedAt: generated, Summary: topology.Summary{NetworkDevices: 4}},
		Facts: []store.Record{{Run: run, Subject: "192.168.99.1", Attribute: "snmp.sysName",
			Fact: probe.Fact{Value: "R1", Status: "known", Source: "snmp:192.168.99.1:sysName", ObservedAt: generated}}},
		Events: []events.Event{{Key: "interface-down|dev:r1|Gi0/0|" + run, Kind: "interface-down", Severity: "critical",
			Device: "dev:r1", ObservedAt: generated, Summary: "R1 Gi0/0 went down"}},
	}
	b.SetExtra("diagnoses.json", []string{"example"})
	return b
}

// storeSuite runs the same checks against any Store implementation.
func storeSuite(t *testing.T, s Store) {
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	ok, err := s.Ingest(ctx, batch("lab-a", "run1", "2026-12-13T09:00:00Z"), now)
	if err != nil || !ok {
		t.Fatalf("first ingest: %v %v", ok, err)
	}
	if ok, err := s.Ingest(ctx, batch("lab-a", "run1", "2026-12-13T09:00:00Z"), now); err != nil || ok {
		t.Fatalf("a resent batch must be accepted but not stored twice: %v %v", ok, err)
	}
	if _, err := s.Ingest(ctx, batch("lab-a", "run2", "2026-12-13T09:05:00Z"), now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	cs, _ := s.Collectors(ctx)
	if len(cs) != 1 || cs[0].ID != "lab-a" || cs[0].Runs != 2 || cs[0].LastRun != "run2" {
		t.Errorf("collectors = %+v", cs)
	}
	runs, _ := s.Runs(ctx, "lab-a", 10)
	if len(runs) != 2 || runs[0].RunID != "run2" || runs[0].Summary.NetworkDevices != 4 {
		t.Errorf("runs = %+v", runs)
	}
	if _, id, err := s.Topology(ctx, "lab-a", ""); err != nil || id != "run2" {
		t.Errorf("latest topology: %s %v", id, err)
	}
	if _, _, err := s.Topology(ctx, "nobody", ""); err != ErrNotFound {
		t.Errorf("unknown collector: %v", err)
	}
	if raw, id, err := s.Extra(ctx, "lab-a", "", "diagnoses.json"); err != nil || id != "run2" || string(raw) != `["example"]` {
		t.Errorf("extra: %s %s %v", raw, id, err)
	}
	ev, _ := s.Events(ctx, EventQuery{Collector: "lab-a"})
	if len(ev) != 2 || ev[0].RunID != "run2" {
		t.Errorf("events = %+v", ev)
	}
	fs, _ := s.Facts(ctx, FactQuery{Subject: "192.168.99.1", Attribute: "snmp."})
	if len(fs) != 2 || fs[0].Value != "R1" {
		t.Errorf("facts = %+v", fs)
	}
}

func TestMemoryStore(t *testing.T) { storeSuite(t, NewMemory()) }

// Runs only when a test database is available:
//
//	CARTOGRAPH_TEST_DB=postgres://user:pw@localhost/cartograph_test go test ./internal/server
//
// The database is wiped first.
func TestPostgresStore(t *testing.T) {
	dsn := os.Getenv("CARTOGRAPH_TEST_DB")
	if dsn == "" {
		t.Skip("set CARTOGRAPH_TEST_DB to run against PostgreSQL")
	}
	ctx := context.Background()
	p, err := OpenPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := p.db.ExecContext(ctx, `TRUNCATE runs CASCADE`); err != nil {
		t.Fatal(err)
	}
	storeSuite(t, p)
	// Migrations must be safe to run again (every server start does it).
	if err := p.migrate(ctx); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
}

func post(t *testing.T, h http.Handler, token string, b *api.Batch) int {
	body, _ := json.Marshal(b)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ingest", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestIngestAuthorization(t *testing.T) {
	s := &Server{Store: NewMemory(), Tokens: map[string]string{"lab-a": tokA, "lab-b": "secret-for-lab-b-0123456789"}}
	h := s.Handler()
	if code := post(t, h, "wrong", batch("lab-a", "r1", "2026-12-13T09:00:00Z")); code != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", code)
	}
	if code := post(t, h, tokA, batch("lab-b", "r1", "2026-12-13T09:00:00Z")); code != http.StatusUnauthorized {
		t.Errorf("lab-a's token must not send as lab-b: %d", code)
	}
	if code := post(t, h, tokA, batch("lab-a", "r1", "2026-12-13T09:00:00Z")); code != http.StatusOK {
		t.Errorf("good batch: %d", code)
	}
	old := batch("lab-a", "r2", "2026-12-13T09:00:00Z")
	old.Version = 99
	if code := post(t, h, tokA, old); code != http.StatusBadRequest {
		t.Errorf("unknown version: %d", code)
	}
}

func TestViewToken(t *testing.T) {
	s := &Server{Store: NewMemory(), ViewToken: "view-secret"}
	h := s.Handler()
	for _, c := range []struct {
		url  string
		code int
	}{{"/api/v1/collectors", 401}, {"/api/v1/collectors?token=view-secret", 200}, {"/healthz", 200}} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, c.url, nil))
		if rec.Code != c.code {
			t.Errorf("%s: %d, want %d", c.url, rec.Code, c.code)
		}
	}
}

func TestDiagnosesRoute(t *testing.T) {
	s := &Server{Store: NewMemory(), Tokens: map[string]string{"lab-a": tokA}}
	h := s.Handler()
	if code := post(t, h, tokA, batch("lab-a", "r1", "2026-12-13T09:00:00Z")); code != http.StatusOK {
		t.Fatalf("ingest: %d", code)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/collectors/lab-a/diagnoses", nil))
	if rec.Code != 200 || rec.Header().Get("X-Cartograph-Run") != "r1" || !bytes.Contains(rec.Body.Bytes(), []byte("example")) {
		t.Errorf("diagnoses: %d %q %s", rec.Code, rec.Header().Get("X-Cartograph-Run"), rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/collectors/nobody/diagnoses", nil))
	if rec.Code != 404 {
		t.Errorf("unknown collector: %d", rec.Code)
	}
}
