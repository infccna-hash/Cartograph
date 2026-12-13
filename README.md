# Cartograph

Cartograph is a vendor-independent, offline-first platform for network discovery and diagnosis.

Small local collectors, written in Go, observe the network (interfaces, routes, neighbors, devices) and build a picture of it that an operator can trust. Later they will sync to a central platform that maps the topology, watches for failures and explains them.

## First rule: never invent facts

Every value Cartograph reports carries its evidence: what was seen, where it was seen (the file, API or command), and when. If something cannot be observed, Cartograph says `unknown` and why. It never guesses, because every later layer (topology, diagnosis, recommendations) builds on these facts, and a wrong fact is worse than a missing one.

## What is here today

| Component | Status | Docs |
|---|---|---|
| **netprobe**: reports this Linux host's interfaces, IPv4 addresses and default gateway as JSON | v0.1 | [cmd/netprobe/README.md](cmd/netprobe/README.md) |

## Quick start (Ubuntu)

```bash
git clone https://github.com/infccna-hash/Cartograph.git
cd Cartograph
go test ./...                        # run all tests
go build -o netprobe ./cmd/netprobe  # build the probe
./netprobe                           # print the JSON report
```

Needs Go 1.21 or newer. Standard library only, no root needed.

## Repository layout

```
cmd/            one folder per program (netprobe today; more collectors and a server later)
internal/       Go packages shared by those programs (Go forbids other repos from importing them)
docs/learning/  daily learning journal (day-001.md, day-002.md, ...)
docs/probe/     probe sample output and notes
```
