package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/infccna-hash/Cartograph/internal/events"
	"github.com/infccna-hash/Cartograph/internal/rundir"
	"github.com/infccna-hash/Cartograph/internal/topology"
)

// analyser returns the collector's per-cycle analysis: events since the
// previous run (Milestone 004), then diagnoses (Milestone 005).
func analyser(baseline *topology.Topology) func(prev, cur *rundir.Run) ([]events.Event, map[string]any) {
	return func(prev, cur *rundir.Run) ([]events.Event, map[string]any) {
		ev := events.Detect(prev, cur, baseline)
		return ev, extraAnalysis(prev, cur, ev)
	}
}

func loadBaseline(path string) (*topology.Topology, error) {
	if path == "" {
		return nil, nil
	}
	return readTopology(path)
}

// runEvents is "cartograph events --old runs/A --new runs/B".
func runEvents(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("events", flag.ExitOnError)
	oldDir := fs.String("old", "", "the earlier run folder (required)")
	newDir := fs.String("new", "", "the later run folder (required)")
	basePath := fs.String("baseline", "", "a topology.json accepted as the desired state (optional)")
	fs.Parse(args)
	if *oldDir == "" || *newDir == "" {
		return errors.New("--old and --new are required (run folders, e.g. runs/20261213T101500Z)")
	}
	prev, err := rundir.Load(*oldDir)
	if err != nil {
		return err
	}
	cur, err := rundir.Load(*newDir)
	if err != nil {
		return err
	}
	base, err := loadBaseline(*basePath)
	if err != nil {
		return err
	}
	evs := events.Detect(prev, cur, base)
	printEvents(out, evs)
	return nil
}

func printEvents(out io.Writer, evs []events.Event) {
	fmt.Fprintf(out, "%d event(s)\n", len(evs))
	for _, e := range evs {
		fmt.Fprintf(out, "  %-8s %-20s %s\n", e.Severity, e.Kind, e.Summary)
		for _, x := range e.Evidence {
			fmt.Fprintf(out, "           evidence: %s  [%s]\n", x.Detail, x.Source)
		}
	}
}
