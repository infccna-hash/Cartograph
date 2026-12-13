package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/infccna-hash/Cartograph/internal/diagnose"
	"github.com/infccna-hash/Cartograph/internal/events"
	"github.com/infccna-hash/Cartograph/internal/rundir"
)

// DiagnosesFile is the name diagnoses are saved under, in the run folder
// and in the batch sent to the server.
const DiagnosesFile = "diagnoses.json"

// extraAnalysis adds named results to each run: Milestone 005's diagnoses.
func extraAnalysis(prev, cur *rundir.Run, ev []events.Event) map[string]any {
	return map[string]any{DiagnosesFile: diagnose.Run(diagnose.Input{Prev: prev, Cur: cur, Events: ev})}
}

// runDiagnose is "cartograph diagnose --old runs/A --new runs/B".
// With only --new, it runs the static checks on that single run.
func runDiagnose(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("diagnose", flag.ExitOnError)
	oldDir := fs.String("old", "", "the earlier run folder (optional: without it, only static checks run)")
	newDir := fs.String("new", "", "the run folder to diagnose (required)")
	basePath := fs.String("baseline", "", "a topology.json accepted as the desired state (optional)")
	fs.Parse(args)
	if *newDir == "" {
		return errors.New("--new is required (a run folder, e.g. runs/20261213T101500.000Z)")
	}
	cur, err := rundir.Load(*newDir)
	if err != nil {
		return err
	}
	prev := cur
	var evs []events.Event
	if *oldDir != "" {
		if prev, err = rundir.Load(*oldDir); err != nil {
			return err
		}
		base, err := loadBaseline(*basePath)
		if err != nil {
			return err
		}
		evs = events.Detect(prev, cur, base)
	}
	printDiagnoses(out, diagnose.Run(diagnose.Input{Prev: prev, Cur: cur, Events: evs}))
	return nil
}

func printDiagnoses(out io.Writer, ds []diagnose.Diagnosis) {
	if len(ds) == 0 {
		fmt.Fprintln(out, "No problem found.")
		return
	}
	for i, d := range ds {
		fmt.Fprintf(out, "\n%d. [%s, %s confidence] %s\n", i+1, strings.ToUpper(d.Severity), d.Confidence, d.Title)
		fmt.Fprintf(out, "   Why: %s\n", d.Explanation)
		for _, r := range d.RuledOut {
			fmt.Fprintf(out, "   Ruled out: %s\n", r)
		}
		if d.Impact.Summary != "" {
			fmt.Fprintf(out, "   Impact: %s\n", d.Impact.Summary)
		}
		fmt.Fprintf(out, "   Evidence (%d):\n", len(d.Evidence))
		for _, x := range d.Evidence {
			fmt.Fprintf(out, "     - %s  [%s]\n", x.Detail, x.Source)
		}
		if len(d.Verify) > 0 {
			fmt.Fprintln(out, "   Check by hand:")
			for _, v := range d.Verify {
				fmt.Fprintf(out, "     $ %s\n", v)
			}
		}
		fmt.Fprintln(out, "   Recommended (Cartograph does not do this for you):")
		for _, r := range d.Recommendations {
			fmt.Fprintf(out, "     * %s\n", r)
		}
	}
}
