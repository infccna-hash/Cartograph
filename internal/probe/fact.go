// Package probe collects facts about this machine's network configuration.
//
// DESIGN RULE (from the project constitution): never invent facts.
// Every value we report is wrapped in a Fact that says:
//   - what we saw            (Value)
//   - whether we really saw it (Status: "known" or "unknown")
//   - where we saw it        (Source: an API name or a file path)
//   - when we saw it         (ObservedAt)
//
// If we cannot find something, we do NOT guess. We return Status "unknown"
// and a Note explaining why. A wrong fact is worse than a missing one,
// because later layers (topology, diagnosis) will build on it.
package probe

import "time"

// Status values for a Fact.
const (
	StatusKnown   = "known"
	StatusUnknown = "unknown"
)

// Fact is one piece of evidence about the network.
//
// `any` means Value can hold any Go type (string, int, slice...).
// The `json:"..."` tags control the field names in the JSON output.
// `omitempty` drops the field from JSON when it is empty.
type Fact struct {
	Value      any    `json:"value"`
	Status     string `json:"status"`
	Source     string `json:"source"`
	ObservedAt string `json:"observed_at"`
	Note       string `json:"note,omitempty"`
}

// Now returns the current time in RFC 3339 format with UTC timezone,
// e.g. "2026-12-13T09:20:00Z". Using UTC avoids timezone confusion when
// facts from many machines are compared later.
func Now() string {
	return Clock().UTC().Format(time.RFC3339)
}

// Clock is the time source used by Now. It is a variable so that tests can
// replace it with a fixed time and get the same output on every run.
// Normal code never changes it.
var Clock = time.Now

// Known builds a Fact for something we actually observed.
func Known(value any, source string) Fact {
	return Fact{Value: value, Status: StatusKnown, Source: source, ObservedAt: Now()}
}

// Unknown builds a Fact for something we tried to observe but could not.
// Value is nil, which becomes `null` in JSON.
func Unknown(source, why string) Fact {
	return Fact{Value: nil, Status: StatusUnknown, Source: source, ObservedAt: Now(), Note: why}
}
