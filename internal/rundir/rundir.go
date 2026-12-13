// Package rundir writes and reads a run folder:
//
//	facts.jsonl     every observation (the evidence)
//	devices.json    raw SNMP snapshot per device
//	topology.json   the map
//	topology.mmd    Mermaid diagram
//	topology.dot    Graphviz diagram
//	events.json     changes since the previous run (collector runs only)
package rundir

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/infccna-hash/Cartograph/internal/collect"
	"github.com/infccna-hash/Cartograph/internal/store"
	"github.com/infccna-hash/Cartograph/internal/topology"
)

// Run is a run folder loaded back into memory.
type Run struct {
	Dir      string
	Topology *topology.Topology
	Devices  []*collect.Device
}

// Write saves a run.
func Write(dir string, facts []store.Record, devices []*collect.Device, t *topology.Topology) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	fw, err := store.Create(filepath.Join(dir, "facts.jsonl"))
	if err != nil {
		return err
	}
	if err := fw.Append(facts...); err != nil {
		fw.Close()
		return err
	}
	if err := fw.Close(); err != nil {
		return err
	}
	if devices == nil {
		devices = []*collect.Device{}
	}
	if err := WriteJSON(filepath.Join(dir, "devices.json"), devices); err != nil {
		return err
	}
	if err := WriteJSON(filepath.Join(dir, "topology.json"), t); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "topology.mmd"), []byte(topology.Mermaid(t)), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "topology.dot"), []byte(topology.DOT(t)), 0o644)
}

// Load reads a run folder. devices.json is optional (older runs).
func Load(dir string) (*Run, error) {
	r := &Run{Dir: dir}
	b, err := os.ReadFile(filepath.Join(dir, "topology.json"))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &r.Topology); err != nil {
		return nil, err
	}
	if b, err := os.ReadFile(filepath.Join(dir, "devices.json")); err == nil {
		if err := json.Unmarshal(b, &r.Devices); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return r, nil
}

// WriteJSON writes v as indented JSON.
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
