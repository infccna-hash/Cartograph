package snmp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// ErrNoResponse is returned when a target does not answer SNMP at all
// (timeout, wrong community, SNMP disabled, ACL). We cannot tell those
// apart from the outside, so we never claim to know which one it was.
var ErrNoResponse = errors.New("no SNMP response")

// Replay serves walks from recorded files instead of the network.
// It reads <dir>/<target-ip>.walk; a target without a file behaves like a
// device that does not answer SNMP.
type Replay struct {
	Dir string

	mu    sync.Mutex
	cache map[string][]Varbind
}

// NewReplay returns a Walker backed by the walk files in dir.
func NewReplay(dir string) *Replay {
	return &Replay{Dir: dir, cache: map[string][]Varbind{}}
}

func (r *Replay) load(target string) ([]Varbind, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if vbs, ok := r.cache[target]; ok {
		return vbs, nil
	}
	path := filepath.Join(r.Dir, target+".walk")
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		r.cache[target] = nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	vbs, err := ParseWalk(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	// Agents return OIDs in order, and walks depend on that, so sort.
	sort.SliceStable(vbs, func(i, j int) bool { return CompareOID(vbs[i].OID, vbs[j].OID) < 0 })
	r.cache[target] = vbs
	return vbs, nil
}

// Walk implements Walker.
func (r *Replay) Walk(ctx context.Context, target, root string) ([]Varbind, error) {
	vbs, err := r.load(target)
	if err != nil {
		return nil, err
	}
	if vbs == nil {
		return nil, fmt.Errorf("%s: %w (replay: no %s.walk file)", target, ErrNoResponse, target)
	}
	var out []Varbind
	for _, vb := range vbs {
		if HasPrefix(vb.OID, root) {
			out = append(out, vb)
		}
	}
	return out, nil
}

// Recorder wraps another Walker and saves every answer it sees, so a live
// discovery run can be replayed later with Replay. Call Save at the end.
type Recorder struct {
	Inner Walker

	mu   sync.Mutex
	seen map[string][]Varbind // target -> all varbinds returned
}

// NewRecorder returns a Recorder around inner.
func NewRecorder(inner Walker) *Recorder {
	return &Recorder{Inner: inner, seen: map[string][]Varbind{}}
}

// Walk implements Walker.
func (r *Recorder) Walk(ctx context.Context, target, root string) ([]Varbind, error) {
	vbs, err := r.Inner.Walk(ctx, target, root)
	if err == nil {
		r.mu.Lock()
		r.seen[target] = append(r.seen[target], vbs...)
		r.mu.Unlock()
	}
	return vbs, err
}

// Save writes one <ip>.walk file per target into dir.
func (r *Recorder) Save(dir string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for target, vbs := range r.seen {
		sort.SliceStable(vbs, func(i, j int) bool { return CompareOID(vbs[i].OID, vbs[j].OID) < 0 })
		name := strings.ReplaceAll(target, "/", "_") + ".walk"
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		werr := WriteWalk(f, vbs)
		cerr := f.Close()
		if werr != nil {
			return werr
		}
		if cerr != nil {
			return cerr
		}
	}
	return nil
}
