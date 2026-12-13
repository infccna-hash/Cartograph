// Package api defines what collectors send to the central server, and what
// the server answers. Both sides import it, so they cannot disagree.
package api

import (
	"encoding/json"

	"github.com/infccna-hash/Cartograph/internal/events"
	"github.com/infccna-hash/Cartograph/internal/store"
	"github.com/infccna-hash/Cartograph/internal/topology"
)

// Version of the ingest format. A server refuses batches it cannot read.
const Version = 1

// Batch is the result of one collector run. It is the unit of sync: the
// collector keeps it in its outbox until the server confirms it, and the
// server stores a (collector, run) pair only once, so resending is safe.
type Batch struct {
	Version   int                `json:"version"`
	Collector string             `json:"collector"`
	RunID     string             `json:"run_id"`
	Topology  *topology.Topology `json:"topology"`
	Facts     []store.Record     `json:"facts"`
	Events    []events.Event     `json:"events"`

	// Extra carries additional analysis results by name (for example
	// "diagnoses"), so newer collectors can send more without breaking
	// older servers, which ignore names they do not know.
	Extra map[string]json.RawMessage `json:"extra,omitempty"`
}

// SetExtra stores v under name in Extra.
func (b *Batch) SetExtra(name string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	if b.Extra == nil {
		b.Extra = map[string]json.RawMessage{}
	}
	b.Extra[name] = raw
}

// IngestResponse is the server's answer to a batch.
type IngestResponse struct {
	Stored    bool   `json:"stored"`    // false = already had it (a resend), still a success
	Duplicate bool   `json:"duplicate"` // true when the batch was already stored
	Message   string `json:"message,omitempty"`
}

// RunInfo summarizes one stored run.
type RunInfo struct {
	Collector   string           `json:"collector"`
	RunID       string           `json:"run_id"`
	GeneratedAt string           `json:"generated_at"`
	ReceivedAt  string           `json:"received_at"`
	Summary     topology.Summary `json:"summary"`
}

// Collector is one collector known to the server.
type Collector struct {
	ID       string `json:"id"`
	LastSeen string `json:"last_seen"`
	LastRun  string `json:"last_run"`
	Runs     int    `json:"runs"`
}
