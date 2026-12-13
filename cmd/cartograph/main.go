// Command cartograph discovers a network and draws its topology.
//
//	cartograph discover --scope 192.168.99.0/24 --community <ro-community>
//	cartograph discover --scope 192.168.99.0/24 --replay testdata/lab-001
//	cartograph render   --in runs/<id>/topology.json --format text|mermaid|dot
//
// Every run writes a folder runs/<run-id>/ with:
//
//	facts.jsonl     every observation, with source and timestamp (the evidence)
//	devices.json    the raw SNMP snapshot of each device
//	topology.json   the map: devices, links, segments, each with a status
//	topology.mmd    the map as a Mermaid diagram
//	topology.dot    the map as a Graphviz diagram
//	recording/      (with --record) the raw answers, replayable with --replay
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/infccna-hash/Cartograph/internal/diff"
	"github.com/infccna-hash/Cartograph/internal/discover"
	"github.com/infccna-hash/Cartograph/internal/probe"
	"github.com/infccna-hash/Cartograph/internal/rundir"
	"github.com/infccna-hash/Cartograph/internal/snmp"
	"github.com/infccna-hash/Cartograph/internal/sweep"
	"github.com/infccna-hash/Cartograph/internal/topology"
)

const version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "discover":
		err = runDiscover(os.Args[2:])
	case "render":
		err = runRender(os.Args[2:], os.Stdout)
	case "diff":
		err = runDiff(os.Args[2:], os.Stdout)
	case "collect":
		err = runCollect(os.Args[2:])
	case "events":
		err = runEvents(os.Args[2:], os.Stdout)
	case "diagnose":
		err = runDiagnose(os.Args[2:], os.Stdout)
	case "version", "--version":
		fmt.Println("cartograph", version)
	case "help", "-h", "--help":
		usage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage(os.Stderr)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cartograph:", err)
		os.Exit(1)
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `cartograph `+version+`: discover a network and map its topology (read-only)

Commands:
  discover   sweep, poll and map the networks in --scope
  render     print a saved topology.json as text, Mermaid or Graphviz
  diff       compare two topology.json files: what changed?
  collect    run discovery on a schedule, keep history, sync to the server
  events     compare two run folders: interface down, OSPF lost, errors rising...
  diagnose   explain what went wrong between two runs, with evidence and advice
  version    print the version

Run "cartograph <command> -h" for the options of a command.
`)
}

// listFlag lets a flag be given several times: --scope a --scope b.
type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

func runDiscover(args []string) error {
	fs := flag.NewFlagSet("discover", flag.ExitOnError)
	var scope, seeds listFlag
	fs.Var(&scope, "scope", "network Cartograph may contact, CIDR (repeatable, required), e.g. 192.168.99.0/24")
	fs.Var(&seeds, "seed", "extra address to SNMP-poll even if it does not answer ping (repeatable; must be inside scope)")
	snmpFlags := addSNMPFlags(fs)
	pingTimeout := fs.Duration("ping-timeout", time.Second, "time to wait for ping replies after each round")
	arpPath := fs.String("arp", sweep.ProcNetARP, "the collector's ARP cache to read (\"\" to skip)")
	outDir := fs.String("out", "runs", "folder for run results")
	replay := fs.String("replay", "", "replay a recorded scenario folder instead of using the network")
	record := fs.Bool("record", false, "save every raw answer under <run>/recording, so the run can be replayed later")
	maxHosts := fs.Int("max-hosts", discover.DefaultMaxHosts, "refuse scopes with more addresses than this")
	quiet := fs.Bool("quiet", false, "no progress output")
	fs.Parse(args)

	if len(scope) == 0 {
		return errors.New("--scope is required: Cartograph only contacts networks you explicitly allow")
	}

	// Milliseconds, like the collector, so two runs in the same second do
	// not overwrite each other's folder.
	runID := time.Now().UTC().Format("20060102T150405.000Z")
	opts := discover.Options{
		Scope: scope, Seeds: seeds, ARPPath: *arpPath, MaxHosts: *maxHosts, RunID: runID,
	}
	if !*quiet {
		opts.Log = os.Stderr
	}

	var recorder *snmp.Recorder
	if *replay != "" {
		// Recorded scenario: <dir>/snmp/<ip>.walk, <dir>/icmp.txt, <dir>/arp.txt
		opts.Walker = snmp.NewReplay(filepath.Join(*replay, "snmp"))
		opts.Pinger = sweep.ReplayPinger{Path: filepath.Join(*replay, "icmp.txt")}
		opts.ARPPath = filepath.Join(*replay, "arp.txt")
		if _, err := os.Stat(opts.ARPPath); err != nil {
			opts.ARPPath = ""
		}
		opts.CollectorIPs = discover.ReadCollectorFile(filepath.Join(*replay, "collector.txt"))
		fmt.Fprintf(os.Stderr, "REPLAY MODE: answers come from %s, not from the network\n", *replay)
	} else {
		client, err := snmpFlags.client()
		if err != nil {
			return err
		}
		var w snmp.Walker = client
		if *record {
			recorder = snmp.NewRecorder(w)
			w = recorder
		}
		opts.Walker = w
		opts.Pinger = sweep.ICMPPinger{Timeout: *pingTimeout}
		opts.CollectorIPs = discover.LocalIPv4()
	}

	// Ctrl-C cancels cleanly instead of killing the program mid-write.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	res, err := discover.Run(ctx, opts)
	if err != nil {
		return err
	}

	dir := filepath.Join(*outDir, runID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := writeRun(dir, res); err != nil {
		return err
	}
	if recorder != nil {
		if err := saveRecording(filepath.Join(dir, "recording"), recorder, res, opts.ARPPath); err != nil {
			return fmt.Errorf("saving recording: %w", err)
		}
	}
	printSummary(os.Stdout, res.Topology)
	fmt.Printf("\nResults in %s/ (topology.json, topology.mmd, topology.dot, facts.jsonl)\n", dir)
	return nil
}

func writeRun(dir string, res *discover.Result) error {
	return rundir.Write(dir, res.Facts, res.Devices, res.Topology)
}

func saveRecording(dir string, rec *snmp.Recorder, res *discover.Result, arpPath string) error {
	if err := rec.Save(filepath.Join(dir, "snmp")); err != nil {
		return err
	}
	var ips []string
	for ip := range res.Input.Reachable {
		ips = append(ips, ip)
	}
	sort.Strings(ips)
	icmp := "# addresses that answered ICMP echo, recorded " + probe.Now() + "\n" + strings.Join(ips, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "icmp.txt"), []byte(icmp), 0o644); err != nil {
		return err
	}
	local := "# this collector's own addresses\n" + strings.Join(res.Input.CollectorIPs, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "collector.txt"), []byte(local), 0o644); err != nil {
		return err
	}
	if arpPath != "" {
		if b, err := os.ReadFile(arpPath); err == nil {
			return os.WriteFile(filepath.Join(dir, "arp.txt"), b, 0o644)
		}
	}
	return nil
}

func runRender(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("render", flag.ExitOnError)
	in := fs.String("in", "", "topology.json to read (required)")
	format := fs.String("format", "text", "text, mermaid or dot")
	fs.Parse(args)
	if *in == "" {
		return errors.New("--in is required")
	}
	b, err := os.ReadFile(*in)
	if err != nil {
		return err
	}
	var t topology.Topology
	if err := json.Unmarshal(b, &t); err != nil {
		return fmt.Errorf("%s: %w", *in, err)
	}
	switch *format {
	case "text":
		printSummary(out, &t)
	case "mermaid":
		fmt.Fprint(out, topology.Mermaid(&t))
	case "dot":
		fmt.Fprint(out, topology.DOT(&t))
	default:
		return fmt.Errorf("unknown format %q (text, mermaid, dot)", *format)
	}
	return nil
}

// printSummary writes a short human-readable report.
func printSummary(w io.Writer, t *topology.Topology) {
	s := t.Summary
	fmt.Fprintf(w, "\nCartograph topology  (scope %s, %s)\n", strings.Join(t.Scope, ", "), t.GeneratedAt)
	fmt.Fprintf(w, "  network devices: %d (%d verified, %d reported)   hosts: %d\n",
		s.NetworkDevices, s.DevicesVerified, s.DevicesReported, s.Hosts)
	fmt.Fprintf(w, "  links: %d verified, %d reported, %d inferred   segments: %d (inferred)   VLANs: %d\n",
		s.LinksVerified, s.LinksReported, s.LinksInferred, s.Segments, len(t.VLANs))

	names := map[string]string{}
	fmt.Fprintln(w, "\nDevices")
	for _, d := range t.Devices {
		names[d.ID] = d.Name
		what := d.Platform
		if d.Model != "" {
			what = d.Model + "  serial " + d.Serial + "  " + d.Software
		}
		fmt.Fprintf(w, "  %-9s %-22s %-15s %s\n", d.Status, d.Name, d.ManagementIP, cut(what, 60))
	}
	fmt.Fprintln(w, "\nLinks")
	if len(t.Links) == 0 {
		fmt.Fprintln(w, "  (none: no LLDP/CDP neighbor data)")
	}
	for _, l := range t.Links {
		extra := ""
		if l.STPBlocked {
			extra = "  (STP blocking: standby path)"
		}
		fmt.Fprintf(w, "  %-9s %s %s  <->  %s %s   [%s]%s\n", l.Status,
			names[l.A.Device], l.A.Port, names[l.B.Device], l.B.Port, strings.Join(l.Protocols, "+"), extra)
	}
	if len(t.VLANs) > 0 {
		fmt.Fprintln(w, "\nVLANs")
		for _, v := range t.VLANs {
			var sw, hosts []string
			for _, id := range v.Switches {
				sw = append(sw, names[id])
			}
			for _, id := range v.Hosts {
				hosts = append(hosts, names[id])
			}
			fmt.Fprintf(w, "  %-5d %-12s switches: %s", v.ID, v.Name, strings.Join(sw, ", "))
			if len(hosts) > 0 {
				fmt.Fprintf(w, "   hosts: %s", strings.Join(hosts, ", "))
			}
			fmt.Fprintln(w)
		}
	}
	fmt.Fprintln(w, "\nSegments (inferred from IP configuration)")
	for _, sg := range t.Segments {
		var m []string
		for _, mem := range sg.Members {
			m = append(m, names[mem.Device]+"="+mem.IP)
		}
		fmt.Fprintf(w, "  %-18s %s\n", sg.Network, strings.Join(m, ", "))
	}
	if len(t.Warnings) > 0 {
		fmt.Fprintln(w, "\nWarnings")
		for _, x := range t.Warnings {
			fmt.Fprintln(w, "  - "+x)
		}
	}
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}

func readTopology(path string) (*topology.Topology, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var t topology.Topology
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &t, nil
}

func runDiff(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("diff", flag.ExitOnError)
	oldPath := fs.String("old", "", "the earlier topology.json (required)")
	newPath := fs.String("new", "", "the later topology.json (required)")
	asJSON := fs.Bool("json", false, "print JSON instead of text")
	fs.Parse(args)
	if *oldPath == "" || *newPath == "" {
		return errors.New("--old and --new are required")
	}
	o, err := readTopology(*oldPath)
	if err != nil {
		return err
	}
	n, err := readTopology(*newPath)
	if err != nil {
		return err
	}
	r := diff.Compare(o, n)
	if *asJSON {
		b, _ := json.MarshalIndent(r, "", "  ")
		fmt.Fprintln(out, string(b))
		return nil
	}
	fmt.Fprintf(out, "Changes from %s to %s: %d\n", r.Old, r.New, len(r.Changes))
	for _, c := range r.Changes {
		fmt.Fprintf(out, "  %-15s %-8s %s\n", c.Kind, c.Element, c.Detail)
	}
	return nil
}
