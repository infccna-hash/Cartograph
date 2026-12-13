package main

import (
	"github.com/infccna-hash/Cartograph/internal/events"
	"github.com/infccna-hash/Cartograph/internal/rundir"
)

// analyse compares two consecutive runs. Milestones 004 and 005 fill it in.
func analyse(prev, cur *rundir.Run) ([]events.Event, map[string]any) {
	return []events.Event{}, nil
}
