// Package server is Cartograph's central platform: it receives batches from
// collectors, keeps their history, and answers questions about it over an
// HTTP API (and serves the web UI).
package server

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/infccna-hash/Cartograph/internal/api"
	"github.com/infccna-hash/Cartograph/internal/events"
	"github.com/infccna-hash/Cartograph/internal/store"
	"github.com/infccna-hash/Cartograph/internal/topology"
)

// ErrNotFound is returned when a collector or run does not exist.
var ErrNotFound = errors.New("not found")

// StoredEvent is an event plus where it came from.
type StoredEvent struct {
	Collector string `json:"collector"`
	RunID     string `json:"run_id"`
	events.Event
}

// StoredFact is a fact plus the collector that observed it.
type StoredFact struct {
	Collector string `json:"collector"`
	store.Record
}

// EventQuery filters events. Zero values mean "any".
type EventQuery struct {
	Collector string
	Device    string
	Since     time.Time
	Limit     int
}

// FactQuery filters facts. Attribute matches as a prefix ("if." = all interfaces).
type FactQuery struct {
	Collector string
	Subject   string
	Attribute string
	Limit     int
}

// Store is where the server keeps everything. Two implementations:
// Memory (tests, quick demos; lost on restart) and Postgres (real use).
type Store interface {
	Ingest(ctx context.Context, b *api.Batch, receivedAt time.Time) (stored bool, err error)
	Collectors(ctx context.Context) ([]api.Collector, error)
	Runs(ctx context.Context, collector string, limit int) ([]api.RunInfo, error)
	// Topology returns a run's topology; runID "" means the latest run.
	Topology(ctx context.Context, collector, runID string) (*topology.Topology, string, error)
	// Extra returns a named analysis result of a run ("" = latest run).
	Extra(ctx context.Context, collector, runID, name string) (json.RawMessage, string, error)
	Events(ctx context.Context, q EventQuery) ([]StoredEvent, error)
	Facts(ctx context.Context, q FactQuery) ([]StoredFact, error)
	Close() error
}

// ---------------------------------------------------------------------------
// Memory store
// ---------------------------------------------------------------------------

// Memory keeps everything in RAM.
type Memory struct {
	mu     sync.RWMutex
	runs   map[string][]memRun // collector -> runs, oldest first
	events []StoredEvent
	facts  []StoredFact
}

type memRun struct {
	info  api.RunInfo
	topo  *topology.Topology
	extra map[string]json.RawMessage
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory { return &Memory{runs: map[string][]memRun{}} }

// Ingest implements Store.
func (m *Memory) Ingest(_ context.Context, b *api.Batch, at time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.runs[b.Collector] {
		if r.info.RunID == b.RunID {
			return false, nil
		}
	}
	info := api.RunInfo{Collector: b.Collector, RunID: b.RunID, ReceivedAt: at.UTC().Format(time.RFC3339)}
	if b.Topology != nil {
		info.GeneratedAt, info.Summary = b.Topology.GeneratedAt, b.Topology.Summary
	}
	m.runs[b.Collector] = append(m.runs[b.Collector], memRun{info, b.Topology, b.Extra})
	sort.SliceStable(m.runs[b.Collector], func(i, j int) bool {
		return m.runs[b.Collector][i].info.GeneratedAt < m.runs[b.Collector][j].info.GeneratedAt
	})
	for _, e := range b.Events {
		m.events = append(m.events, StoredEvent{b.Collector, b.RunID, e})
	}
	for _, f := range b.Facts {
		m.facts = append(m.facts, StoredFact{b.Collector, f})
	}
	return true, nil
}

// Collectors implements Store.
func (m *Memory) Collectors(context.Context) ([]api.Collector, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []api.Collector{}
	for id, runs := range m.runs {
		last := runs[len(runs)-1].info
		out = append(out, api.Collector{ID: id, LastSeen: last.ReceivedAt, LastRun: last.RunID, Runs: len(runs)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Runs implements Store (newest first).
func (m *Memory) Runs(_ context.Context, collector string, limit int) ([]api.RunInfo, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	runs, ok := m.runs[collector]
	if !ok {
		return nil, ErrNotFound
	}
	out := []api.RunInfo{}
	for i := len(runs) - 1; i >= 0 && (limit <= 0 || len(out) < limit); i-- {
		out = append(out, runs[i].info)
	}
	return out, nil
}

// Topology implements Store.
func (m *Memory) Topology(_ context.Context, collector, runID string) (*topology.Topology, string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	runs := m.runs[collector]
	for i := len(runs) - 1; i >= 0; i-- {
		if (runID == "" || runs[i].info.RunID == runID) && runs[i].topo != nil {
			return runs[i].topo, runs[i].info.RunID, nil
		}
	}
	return nil, "", ErrNotFound
}

// Extra implements Store.
func (m *Memory) Extra(_ context.Context, collector, runID, name string) (json.RawMessage, string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	runs := m.runs[collector]
	for i := len(runs) - 1; i >= 0; i-- {
		if runID == "" || runs[i].info.RunID == runID {
			if v, ok := runs[i].extra[name]; ok {
				return v, runs[i].info.RunID, nil
			}
			if runID != "" {
				break
			}
		}
	}
	return nil, "", ErrNotFound
}

// Events implements Store (newest first).
func (m *Memory) Events(_ context.Context, q EventQuery) ([]StoredEvent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []StoredEvent{}
	for i := len(m.events) - 1; i >= 0; i-- {
		e := m.events[i]
		if (q.Collector != "" && e.Collector != q.Collector) || (q.Device != "" && e.Device != q.Device) {
			continue
		}
		if !q.Since.IsZero() {
			if t, err := time.Parse(time.RFC3339, e.ObservedAt); err == nil && t.Before(q.Since) {
				continue
			}
		}
		out = append(out, e)
		if q.Limit > 0 && len(out) >= q.Limit {
			break
		}
	}
	return out, nil
}

// Facts implements Store (newest first).
func (m *Memory) Facts(_ context.Context, q FactQuery) ([]StoredFact, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []StoredFact{}
	for i := len(m.facts) - 1; i >= 0; i-- {
		f := m.facts[i]
		if (q.Collector != "" && f.Collector != q.Collector) || (q.Subject != "" && f.Subject != q.Subject) ||
			(q.Attribute != "" && !strings.HasPrefix(f.Attribute, q.Attribute)) {
			continue
		}
		out = append(out, f)
		if q.Limit > 0 && len(out) >= q.Limit {
			break
		}
	}
	return out, nil
}

// Close implements Store.
func (m *Memory) Close() error { return nil }
