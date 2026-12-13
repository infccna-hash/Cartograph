// Network Probe v0.1
//
// Prints a JSON report of this Linux host's network interfaces and
// default gateway. Every value carries its source and a timestamp.
//
// Build (from the repo root):  go build -o netprobe ./cmd/netprobe
// Run:    ./netprobe          (no root needed)
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"

	"github.com/infccna-hash/Cartograph/internal/probe"
)

const version = "0.1.0"

// Report is the top-level JSON document.
type Report struct {
	ProbeVersion   string            `json:"probe_version"`
	CollectedAt    string            `json:"collected_at"`
	Hostname       probe.Fact        `json:"hostname"`
	OS             string            `json:"os"`
	Interfaces     []probe.Interface `json:"interfaces"`
	DefaultGateway probe.Fact        `json:"default_gateway"`
	// Errors lists problems we hit. They never stop the report.
	Errors []string `json:"errors"`
}

func main() {
	// Safety net: if any bug causes a panic, still print valid JSON
	// and exit with a non-zero code instead of a Go stack trace.
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "netprobe: internal error: %v\n", r)
			fmt.Println(`{"errors":["internal error, see stderr"]}`)
			os.Exit(2)
		}
	}()

	report := Report{
		ProbeVersion: version,
		CollectedAt:  probe.Now(),
		OS:           runtime.GOOS + "/" + runtime.GOARCH,
		Interfaces:   []probe.Interface{},
		Errors:       []string{},
	}

	if runtime.GOOS != "linux" {
		report.Errors = append(report.Errors, "this probe targets Linux; /sys and /proc facts will be unknown")
	}

	// Hostname
	if h, err := os.Hostname(); err == nil {
		report.Hostname = probe.Known(h, "go:os.Hostname")
	} else {
		report.Hostname = probe.Unknown("go:os.Hostname", err.Error())
	}

	// Interfaces
	ifaces, err := probe.CollectInterfaces()
	if err != nil {
		report.Errors = append(report.Errors, err.Error())
	} else {
		report.Interfaces = ifaces
	}

	// Default gateway
	report.DefaultGateway = probe.CollectDefaultGateway()

	// MarshalIndent = JSON with 2-space indentation, easy to read.
	out, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, "netprobe: could not encode JSON:", err)
		os.Exit(1)
	}
	fmt.Println(string(out))
}
