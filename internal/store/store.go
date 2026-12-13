// Package store keeps facts on local disk as JSON Lines: one JSON object per
// line, appended, never rewritten.
//
// Why a plain file and not a database (yet)? The charter says collectors must
// keep working offline and sync later. An append-only file is the simplest
// possible local queue: it survives crashes (at worst the last line is cut),
// you can read it with `less` or `jq`, and a later milestone can ship it to
// the central PostgreSQL store line by line.
package store

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/infccna-hash/Cartograph/internal/probe"
)

// Record is one fact about one subject.
//
//	{"run":"20261213T101500Z","subject":"192.168.99.1","attribute":"snmp.sysName",
//	 "value":"R1.lab.local","status":"known","source":"snmp:192.168.99.1:sysName",
//	 "observed_at":"2026-12-13T10:15:02Z"}
//
// probe.Fact is embedded, so its fields (value, status, source, observed_at,
// note) appear at the top level of the JSON object.
type Record struct {
	Run       string `json:"run"`
	Subject   string `json:"subject"`   // usually the IP address the fact is about
	Attribute string `json:"attribute"` // what the fact is: "snmp.sysName", "icmp.echo_reply"...
	probe.Fact
}

// Writer appends records to a file.
type Writer struct {
	f   *os.File
	enc *json.Encoder
}

// Create opens path for appending (creating it if needed).
func Create(path string) (*Writer, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	return &Writer{f: f, enc: json.NewEncoder(f)}, nil
}

// Append writes records, one per line.
func (w *Writer) Append(recs ...Record) error {
	for _, r := range recs {
		if err := w.enc.Encode(r); err != nil { // Encode adds the newline
			return err
		}
	}
	return nil
}

// Close flushes the file to disk and closes it.
func (w *Writer) Close() error {
	if err := w.f.Sync(); err != nil {
		w.f.Close()
		return err
	}
	return w.f.Close()
}

// Read loads every record from r. A cut-off last line (crash while writing)
// is reported as an error with its line number.
func Read(r io.Reader) ([]Record, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var out []Record
	line := 0
	for sc.Scan() {
		line++
		if len(sc.Bytes()) == 0 {
			continue
		}
		var rec Record
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			return out, fmt.Errorf("line %d: %w", line, err)
		}
		out = append(out, rec)
	}
	return out, sc.Err()
}
