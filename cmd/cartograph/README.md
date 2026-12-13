# cartograph discover / diff (Milestones 001-002)

`cartograph` finds the devices in a network, reads them over SNMP, and builds a
topology map in which every device and link says how sure Cartograph is, and
why. It only reads; it never changes a device.

```bash
go build -o cartograph ./cmd/cartograph

# Try it now, without any lab: replay the simulated GNS3 lab
./cartograph discover --scope 192.168.99.0/24 --scope 10.0.12.0/30 --replay testdata/lab-001

# Against a real network
export CARTOGRAPH_SNMP_COMMUNITY=cartograph-ro
sudo ./cartograph discover --scope 192.168.99.0/24 --scope 10.0.12.0/30 --record

# Show a saved run again
./cartograph render --in runs/<run-id>/topology.json --format text      # or mermaid, dot

# What changed between two runs?
./cartograph diff --old runs/<earlier>/topology.json --new runs/<later>/topology.json
```

The full lab walkthrough (topology, IOS configs, acceptance checklist and
experiments) is in [docs/lab/gns3-lab-001.md](../../docs/lab/gns3-lab-001.md).

## Options of `discover`

| Option | Default | Meaning |
|---|---|---|
| `--scope CIDR` | required | networks Cartograph may contact; repeat for several. Nothing outside is ever sent a packet. |
| `--seed IP` | | poll this address even if it does not answer ping (must be in scope) |
| `--community` | `$CARTOGRAPH_SNMP_COMMUNITY` | SNMPv2c read-only community |
| `--snmp-version 3`, `--v3-user`, `--v3-auth`, `--v3-priv` | 2c, , SHA, AES | SNMPv3; passwords in `CARTOGRAPH_SNMP_AUTH_PASS` and `CARTOGRAPH_SNMP_PRIV_PASS` |
| `--snmp-timeout`, `--snmp-retries`, `--snmp-port` | 2s, 1, 161 | SNMP tuning |
| `--ping-timeout` | 1s | wait for late ping replies, per round (2 rounds) |
| `--arp` | `/proc/net/arp` | the collector's ARP cache |
| `--out` | `runs` | where run folders go |
| `--record` | off | save every raw answer under `<run>/recording/` |
| `--replay DIR` | | use a recording instead of the network |
| `--max-hosts` | 4096 | refuse bigger scopes (a typo like `/8` must not become a network scan) |

## How it works

```
 scope ──► 1 ICMP sweep ──► live addresses ─┐
           2 local ARP cache ──► MACs       │
                                            ▼
           3 SNMP poll (wave 1) ──► system, interfaces, IPs, ARP, LLDP, CDP,
                                    VLANs, MAC tables, STP, inventory
                    │
                    └─► neighbors' management IPs inside the scope ──► wave 2, 3...
                                            │
                                            ▼
           4 topology builder ──► devices + links + segments, each with status and evidence
                                            │
                     facts.jsonl ◄──────────┴──────────► topology.json / .mmd / .dot
```

### The four statuses

The most important idea in this milestone. Cartograph never presents a guess
as a fact, so everything it draws carries one of these:

| Status | Meaning | Example |
|---|---|---|
| **verified** | two independent observations agree | R1 lists SW1 on Gi0/1 **and** SW1 lists R1 on Gi0/0 |
| **reported** | one first-hand observation, not confirmed | only R2 lists R3 (R3 is outside the scope, so we cannot ask it) |
| **observed** | something is at this address, identity unknown | PC1 answers ping but has no SNMP |
| **inferred** | a conclusion from reasoning, not seen | R1 and SW1 are both in 192.168.99.0/24, so they *should* share a broadcast domain; PC1's MAC is learned on SW2's edge port Gi1/0, so PC1 is *probably* plugged in there |

Each element also has an `evidence` list: the source (`snmp:192.168.99.1:lldpRemTable`,
`icmp:192.168.99.50`, `file:/proc/net/arp`), the time, and a sentence saying
what was seen. If you doubt a line in the map, the evidence tells you exactly
which command reproduces it.

## Reading the code (suggested order, about 3 study sessions)

| # | File | What it teaches |
|---|---|---|
| 1 | `internal/snmp/varbind.go` | what SNMP, OIDs, MIBs and walks are; the `Walker` interface that lets tests run without a network |
| 2 | `internal/snmp/walkfile.go` | the `snmpwalk -On` text format; record and replay |
| 3 | `internal/collect/oids.go` | every OID Cartograph reads, with its MIB name: look each one up |
| 4 | `internal/collect/device.go` | ifTable (admin vs oper status), ipAddrTable (mask to prefix), ARP cache |
| 5 | `internal/collect/neighbors.go` | LLDP and CDP: why they prove a direct cable, how their tables are indexed |
| 5b | `internal/collect/bridge.go` | VLANs, the MAC address table, spanning tree, per-VLAN community indexing |
| 6 | `internal/sweep/` | ping sweep (why silence proves nothing) and the ARP cache |
| 7 | `internal/topology/build.go` | the decisions: when is a link verified, reported, or in conflict |
| 7b | `internal/topology/layer2.go` | placing hosts on edge ports; marking STP-blocked links |
| 7c | `internal/diff/diff.go` | comparing two runs: added, removed, moved, status changed |
| 8 | `internal/discover/discover.go` | the whole run, and the scope rule (authorization) |
| 9 | `internal/discover/discover_test.go` | the acceptance test and the failure scenarios |

Exercises:

1. In `testdata/gen/labgen.py`, add a SW3 cabled to SW2 Gi0/3, run
   `python3 testdata/gen/labgen.py` and `go test ./internal/discover -update`,
   and read the diff of `expected-topology.json`. Did the new link come out verified?
2. Write a test where R1 reports SW1 on Gi0/1 but SW1 reports R1 on a
   *different* port. What does Cartograph say? (Hint: `checkPortConflicts`.)
3. Run `snmpbulkwalk -On` against a real switch, save the output as
   `<ip>.walk` in a folder, and point `--replay` at it.

## Known limits of this version

- IPv4 only.
- A host is placed on a switch port only if its MAC is in some ARP table
  (router, switch SVI or the collector), so Cartograph can link MAC and IP.
- A device that blocks ping is only polled if a neighbor announces it or you
  pass it with `--seed`.
- Two addresses of the same router may both be polled when they are in the
  same wave; the duplicate is merged by sysName and noted, not counted twice.
- The simulated labs in `testdata/` are generated by `testdata/gen/labgen.py`,
  modeled on IOSv; they are not recordings of real devices. The real-lab
  recording is still to come.
