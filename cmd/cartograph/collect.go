package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/infccna-hash/Cartograph/internal/collector"
	"github.com/infccna-hash/Cartograph/internal/discover"
	"github.com/infccna-hash/Cartograph/internal/outbox"
	"github.com/infccna-hash/Cartograph/internal/snmp"
	"github.com/infccna-hash/Cartograph/internal/sweep"
)

// runCollect is "cartograph collect": discovery on a schedule, with local
// history and sync to the central server.
func runCollect(args []string) error {
	fs := flag.NewFlagSet("collect", flag.ExitOnError)
	var scope, seeds, replays listFlag
	fs.Var(&scope, "scope", "network Cartograph may contact, CIDR (repeatable, required)")
	fs.Var(&seeds, "seed", "extra address to SNMP-poll even if it does not answer ping (repeatable)")
	fs.Var(&replays, "replay", "replay recorded scenario folders instead of the network, one per cycle (repeatable; the last one repeats)")
	snmpFlags := addSNMPFlags(fs)
	id := fs.String("id", hostname(), "this collector's ID (must match its token on the server)")
	data := fs.String("data", "cartograph-data", "folder for run history and the outbox")
	interval := fs.Duration("interval", 5*time.Minute, "time between discovery cycles")
	keep := fs.Int("keep-runs", 288, "run folders to keep locally (288 = one day at 5 min)")
	cycles := fs.Int("cycles", 0, "stop after this many cycles (0 = run until stopped)")
	server := fs.String("server", "", "central server URL, e.g. https://cartograph.lab:8443 (empty = offline only)")
	serverCA := fs.String("server-ca", "", "CA certificate (PEM) of a self-signed server")
	pingTimeout := fs.Duration("ping-timeout", time.Second, "time to wait for ping replies per round")
	arpPath := fs.String("arp", sweep.ProcNetARP, "the collector's ARP cache")
	maxHosts := fs.Int("max-hosts", discover.DefaultMaxHosts, "refuse scopes with more addresses than this")
	basePath := fs.String("baseline", "", "a topology.json accepted as the desired state; deviations become events")
	fs.Parse(args)
	baseline, err := loadBaseline(*basePath)
	if err != nil {
		return err
	}

	if len(scope) == 0 {
		return errors.New("--scope is required: Cartograph only contacts networks you explicitly allow")
	}
	c := &collector.Collector{
		ID: *id, DataDir: *data, Interval: *interval, KeepRuns: *keep, Cycles: *cycles, Log: os.Stderr,
		Options: discover.Options{Scope: scope, Seeds: seeds, ARPPath: *arpPath, MaxHosts: *maxHosts},
		Analyse: analyser(baseline),
	}
	if len(replays) > 0 {
		fmt.Fprintf(os.Stderr, "REPLAY MODE: %d recorded scenario(s), not the network\n", len(replays))
		c.Before = func(cycle int, o *discover.Options) {
			dir := replays[min(cycle, len(replays)-1)]
			o.Walker = snmp.NewReplay(filepath.Join(dir, "snmp"))
			o.Pinger = sweep.ReplayPinger{Path: filepath.Join(dir, "icmp.txt")}
			o.ARPPath = filepath.Join(dir, "arp.txt")
			o.CollectorIPs = discover.ReadCollectorFile(filepath.Join(dir, "collector.txt"))
		}
	} else {
		client, err := snmpFlags.client()
		if err != nil {
			return err
		}
		c.Options.Walker = client
		c.Options.Pinger = sweep.ICMPPinger{Timeout: *pingTimeout}
		c.Options.CollectorIPs = discover.LocalIPv4()
	}
	if *server != "" {
		token := os.Getenv("CARTOGRAPH_COLLECTOR_TOKEN")
		if token == "" {
			return errors.New("--server needs the collector's token in CARTOGRAPH_COLLECTOR_TOKEN")
		}
		cl, err := outbox.NewClient(*server, token, *serverCA)
		if err != nil {
			return err
		}
		c.Client = cl
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(os.Stderr, "collector %q: every %s, data in %s, server %s\n", c.ID, c.Interval, c.DataDir, orNone(*server))
	return c.Run(ctx)
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return "collector"
	}
	return h
}

func orNone(s string) string {
	if s == "" {
		return "none (offline)"
	}
	return s
}
