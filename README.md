# Cartograph

Cartograph is a vendor-independent, offline-first platform for network discovery and diagnosis.

Small local collectors, written in Go, observe the network (interfaces, routes, neighbors, devices) and build a picture of it that an operator can trust. Later they will sync to a central platform that maps the topology, watches for failures and explains them.

## First rule: never invent facts

Every value Cartograph reports carries its evidence: what was seen, where it was seen (the file, API or command), and when. If something cannot be observed, Cartograph says `unknown` and why. It never guesses, because every later layer (topology, diagnosis, recommendations) builds on these facts, and a wrong fact is worse than a missing one.

## What is here today

| Component | Status | Docs |
|---|---|---|
| **netprobe**: reports this Linux host's interfaces, IPv4 addresses and default gateway as JSON | v0.1 | [cmd/netprobe/README.md](cmd/netprobe/README.md) |
| **cartograph discover**: finds the devices in a network (ICMP, ARP, SNMP, LLDP, CDP) and maps the topology, marking each device and link verified, reported, observed or inferred, with evidence | v0.1 (Milestone 001) | [cmd/cartograph/README.md](cmd/cartograph/README.md) |
| **cartograph collect**: runs discovery on a schedule, reads counters and OSPF neighbors, keeps local history, syncs through an offline-first outbox | v0.1 (Milestone 003) | [docs/monitoring.md](docs/monitoring.md) |
| **cartograph-server**: central store (PostgreSQL) and HTTP API for all collectors | v0.1 (Milestone 003) | [docs/monitoring.md](docs/monitoring.md) |
| **cartograph events**: what changed between two runs (link down, OSPF lost, errors...), with evidence | v0.1 (Milestone 004) | [docs/failure-detection.md](docs/failure-detection.md) |
| **cartograph diagnose** and the **web UI**: why it changed, with evidence, impact and recommendations | v0.1 (Milestone 005) | [docs/diagnosis.md](docs/diagnosis.md) |


What comes next, milestone by milestone: [ROADMAP.md](ROADMAP.md). The GNS3 lab used to validate discovery: [docs/lab/gns3-lab-001.md](docs/lab/gns3-lab-001.md).

## Quick start (Ubuntu)

```bash
git clone https://github.com/infccna-hash/Cartograph.git
cd Cartograph
go test ./...                        # run all tests
go build -o netprobe ./cmd/netprobe  # build the probe
./netprobe                           # print the JSON report

go build -o cartograph ./cmd/cartograph
# no lab needed: replay the simulated GNS3 lab in testdata/lab-001
./cartograph discover --scope 192.168.99.0/24 --scope 10.0.12.0/30 --replay testdata/lab-001
```

Needs Go 1.21 or newer. netprobe uses the standard library only; cartograph adds two dependencies, `github.com/gosnmp/gosnmp` (SNMP) and `golang.org/x/net` (ICMP).

### Everything at once (Docker)

```bash
cp .env.example .env && nano .env      # set the secrets and your --scope
docker compose up -d --build           # PostgreSQL + server + collector
# UI on http://127.0.0.1:8080
```

Install, upgrade and backup: [docs/install.md](docs/install.md). Testing the whole thing on the GNS3 lab, step by step from Milestone 001: [docs/testing/end-to-end.md](docs/testing/end-to-end.md). What changed: [CHANGELOG.md](CHANGELOG.md).

## Repository layout

```
cmd/            one folder per program: netprobe, cartograph (collector + CLI), cartograph-server
internal/       Go packages shared by those programs (Go forbids other repos from importing them)
web/            the browser UI (React + TypeScript), embedded into cartograph-server
docs/learning/  daily learning journal (day-001.md, day-002.md, ...)
docs/probe/     probe sample output and notes
docs/lab/       GNS3 validation labs, with device configs and acceptance checklists
testdata/       recorded or simulated network scenarios replayed by the tests
```
