// Package events turns two consecutive observations of the network into
// events: "interface down", "OSPF neighbor lost", "errors rising"...
//
// An event is an OBSERVATION of change, not a diagnosis. "R1 Gi0/0 went
// down" is an event; "the cable is cut" is a diagnosis (package diagnose).
// Keeping them apart is the constitution's rule: don't confuse collecting
// data with understanding the network.
package events

import "github.com/infccna-hash/Cartograph/internal/topology"

// Severity levels.
const (
	SevInfo     = "info"
	SevWarning  = "warning"
	SevCritical = "critical"
)

// Event is one detected change.
type Event struct {
	// Key identifies the same event across runs, so it is stored once:
	// "<kind>|<device>|<subject>|<run>".
	Key        string `json:"key"`
	Kind       string `json:"kind"` // see the Kind* constants in detect.go
	Severity   string `json:"severity"`
	Device     string `json:"device"`            // topology device ID
	DeviceName string `json:"device_name"`       // for people
	Subject    string `json:"subject,omitempty"` // port, neighbor, link ID...
	Summary    string `json:"summary"`
	ObservedAt string `json:"observed_at"` // when the "after" observation was made
	Before     string `json:"before,omitempty"`
	After      string `json:"after,omitempty"`

	Evidence []topology.Evidence `json:"evidence"`
}
