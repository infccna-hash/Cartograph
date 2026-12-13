// Package collector runs discovery again and again, keeps local history,
// and syncs it to the central server whenever the server can be reached.
//
//	every --interval:
//	  1. discover (sweep, SNMP, topology)        -> runs/<id>/
//	  2. compare with the previous run            -> events (what changed)
//	  3. analyse                                  -> diagnoses (why, with evidence)
//	  4. put the batch in the outbox (on disk)
//	  5. try to send the outbox to the server     (fails? keep it, retry later)
//
// The collector never needs the server to do its job: steps 1-4 work
// offline, and results are readable locally in runs/.
package collector

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/infccna-hash/Cartograph/internal/api"
	"github.com/infccna-hash/Cartograph/internal/discover"
	"github.com/infccna-hash/Cartograph/internal/events"
	"github.com/infccna-hash/Cartograph/internal/outbox"
	"github.com/infccna-hash/Cartograph/internal/rundir"
)

// Collector holds the daemon's configuration.
type Collector struct {
	ID       string
	DataDir  string // runs/ and outbox/ live here
	Interval time.Duration
	KeepRuns int // older run folders are deleted; the outbox is never pruned
	Options  discover.Options
	Client   *outbox.Client // nil = offline only
	Log      io.Writer

	// Analyse is filled in by later milestones: compare the previous run with
	// the current one and return events, plus any extra files to write.
	Analyse func(prev, cur *rundir.Run) ([]events.Event, map[string]any)

	// Before, if set, can adjust the options of each cycle (used to replay a
	// series of recorded scenarios: cycle 0 = t0, cycle 1 = t1...).
	Before func(cycle int, o *discover.Options)
	// Cycles stops the loop after this many cycles (0 = run forever).
	Cycles int

	prev  *rundir.Run
	cycle int
}

func (c *Collector) logf(format string, a ...any) {
	if c.Log != nil {
		fmt.Fprintf(c.Log, time.Now().UTC().Format("15:04:05 ")+format+"\n", a...)
	}
}

// Run loops until ctx is cancelled. Discovery failures are logged and
// retried at the next interval: a collector must keep running.
func (c *Collector) Run(ctx context.Context) error {
	if c.prev == nil {
		c.prev = c.latestRun()
	}
	backoff := time.Duration(0)
	for {
		if c.Cycles > 0 && c.cycle >= c.Cycles {
			return nil
		}
		if _, err := c.Once(ctx); err != nil {
			c.logf("cycle failed: %v", err)
		}
		if c.Client != nil {
			n, err := outbox.Outbox{Dir: c.outboxDir()}.Flush(ctx, c.Client)
			if err != nil {
				pending, _ := outbox.Outbox{Dir: c.outboxDir()}.Pending()
				c.logf("sync: sent %d, %d still waiting (server unreachable? %v)", n, len(pending), err)
				backoff = min(max(backoff*2, 10*time.Second), c.Interval)
			} else {
				if n > 0 {
					c.logf("sync: sent %d batch(es)", n)
				}
				backoff = 0
			}
		}
		if c.Cycles > 0 && c.cycle >= c.Cycles {
			return nil
		}
		wait := c.Interval
		if backoff > 0 && backoff < wait {
			// Retry the sync sooner than the next discovery.
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(backoff):
			}
			if n, err := (outbox.Outbox{Dir: c.outboxDir()}).Flush(ctx, c.Client); err == nil && n > 0 {
				c.logf("sync: sent %d batch(es) after retry", n)
				backoff = 0
			}
			wait -= backoff
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}

// Once performs one cycle (steps 1-4) and returns the batch it queued.
func (c *Collector) Once(ctx context.Context) (*api.Batch, error) {
	runID := time.Now().UTC().Format("20060102T150405.000Z")
	opts := c.Options
	opts.RunID = runID
	if c.Before != nil {
		c.Before(c.cycle, &opts)
	}
	c.cycle++
	res, err := discover.Run(ctx, opts)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(c.DataDir, "runs", runID)
	if err := rundir.Write(dir, res.Facts, res.Devices, res.Topology); err != nil {
		return nil, err
	}
	cur := &rundir.Run{Dir: dir, Topology: res.Topology, Devices: res.Devices}
	batch := &api.Batch{Version: api.Version, Collector: c.ID, RunID: runID, Topology: res.Topology, Facts: res.Facts, Events: []events.Event{}}
	if c.Analyse != nil && c.prev != nil {
		ev, extra := c.Analyse(c.prev, cur)
		batch.Events = ev
		if err := rundir.WriteJSON(filepath.Join(dir, "events.json"), ev); err != nil {
			return nil, err
		}
		for name, v := range extra {
			if err := rundir.WriteJSON(filepath.Join(dir, name), v); err != nil {
				return nil, err
			}
			batch.SetExtra(name, v)
		}
	}
	if err := (outbox.Outbox{Dir: c.outboxDir()}).Put(batch); err != nil {
		return nil, err
	}
	s := res.Topology.Summary
	c.logf("run %s: %d devices, %d hosts, %d+%d+%d links, %d events", runID, s.NetworkDevices, s.Hosts,
		s.LinksVerified, s.LinksReported, s.LinksInferred, len(batch.Events))
	c.prev = cur
	c.prune()
	return batch, nil
}

func (c *Collector) outboxDir() string { return filepath.Join(c.DataDir, "outbox") }

func (c *Collector) runDirs() []string {
	entries, _ := os.ReadDir(filepath.Join(c.DataDir, "runs"))
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, filepath.Join(c.DataDir, "runs", e.Name()))
		}
	}
	sort.Strings(out)
	return out
}

// latestRun loads the newest run on disk, so a restarted collector compares
// against what it saw before the restart instead of starting blind.
func (c *Collector) latestRun() *rundir.Run {
	dirs := c.runDirs()
	for i := len(dirs) - 1; i >= 0; i-- {
		if r, err := rundir.Load(dirs[i]); err == nil {
			return r
		}
	}
	return nil
}

func (c *Collector) prune() {
	if c.KeepRuns <= 0 {
		return
	}
	dirs := c.runDirs()
	for len(dirs) > c.KeepRuns {
		os.RemoveAll(dirs[0])
		dirs = dirs[1:]
	}
}
