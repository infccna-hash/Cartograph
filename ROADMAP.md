# Cartograph roadmap

This turns the project charter into milestones that each end in something
you can run, test and check against a real network. The 90-day plan has six
15-day blocks; each block below is one milestone (some are split into a and b).
The blocks are targets, not promises.

Every milestone follows the constitution:

1. Never invent network facts: missing data is `unknown`, with a reason.
2. Every diagnosis has evidence: each claim points at the facts behind it.
3. Every action has authorization: Cartograph only contacts what the operator puts in scope, and it stays read-only until Milestone 007.
4. Every change is verifiable. 5. Every failure is recoverable.
6. Every release is tested against real scenarios: recorded lab runs become regression tests.

Autonomy level for the whole first year: **Observe → Understand → Recommend**. Cartograph explains and recommends. It does not change devices.

---

## Milestone 000: Network Probe v0.1 (done)

`cmd/netprobe`: the local machine's interfaces, IPv4 addresses and default gateway as JSON facts (value, status, source, observed_at). This created the Fact model that everything else reuses.

## Milestone 001: Discover a network automatically (days 1-15, built)

**Goal:** point Cartograph at a GNS3 lab and get back a topology that matches the real wiring, with every device and link marked verified, reported, observed or inferred, and the evidence for each.

- ICMP sweep of the scope (silence = unknown, never "down")
- the collector's ARP cache
- SNMPv2c poll: system group, IF-MIB, IP addresses, the device's ARP cache, LLDP-MIB, CISCO-CDP-MIB
- follows LLDP/CDP management addresses, but only inside the scope
- facts stored locally as JSON Lines; topology as JSON, Mermaid and Graphviz
- record a live run and replay it offline: real scenarios become tests

**Acceptance test:** run against the GNS3 lab in [docs/lab/gns3-lab-001.md](docs/lab/gns3-lab-001.md) and compare the output with the lab's real cabling. Passes on the simulated lab in `testdata/lab-001` today; the real-lab run is still to do.

## Milestone 002: Inventory and layer 2 topology (days 16-30, built)

**Goal:** know what every device is and where every host plugs in.

- bridge MIB / Q-BRIDGE-MIB: switch MAC address tables, so hosts without LLDP get placed on a switch port (an "inferred" link backed by the MAC table)
- VLANs per port (access/trunk, allowed VLANs), so segments become per-VLAN broadcast domains instead of guesses from IP subnets
- STP state per port: which redundant link is blocking
- device inventory: model, serial, OS version (ENTITY-MIB)
- SNMPv3 (authPriv), so the community string is no longer sent in clear text
- **compare runs:** "what changed since the last discovery?" (first step of the digital twin)

**Acceptance test:** add VLANs, inter-VLAN routing and two Linux servers to the GNS3 lab ([docs/lab/gns3-lab-002.md](docs/lab/gns3-lab-002.md)); Cartograph places each server on the right switch port and VLAN. Passes on the simulated `testdata/lab-002`.

## Milestone 003: Monitoring (days 31-45, built)

**Goal:** the collector runs continuously and keeps history.

- `cartograph collect` daemon: periodic polls, interface counters (in/out octets, errors, discards), up/down state changes
- local queue that keeps working offline (the JSON Lines store grows into a real local queue with rotation)
- OSPF neighbor state (OSPF-MIB), routing table summary
- first central component: a small Go server with PostgreSQL that receives facts from collectors over HTTPS and stores history; sync resumes after a disconnect

Guide: [docs/monitoring.md](docs/monitoring.md).

## Milestone 004: Failure detection (days 46-60, built)

**Goal:** notice when the network departs from its normal state, with evidence.

- events: link down, neighbor lost, OSPF adjacency down, error counters rising, device unreachable
- desired vs actual: compare the current topology to a saved baseline (the digital twin)
- deliberate failure scenarios in the GNS3 lab (shut a link, wrong VLAN, mismatched subnet mask, OSPF area mismatch), each recorded as a replay test

Guide: [docs/failure-detection.md](docs/failure-detection.md). Seven simulated scenarios in `testdata/scenarios/` pass; the real-lab recordings are still to come.

## Milestone 005: Diagnosis (days 61-75, built)

**Goal:** explain a symptom: "why can PC1 not reach the server?"

- correlate events with topology dependencies ("these 12 hosts sit behind this uplink")
- rule-based diagnosis with an explicit evidence chain; every conclusion lists its facts and its confidence
- recommendations for the administrator (autonomy level 4, still no automatic changes)
- a simple web UI (React + TypeScript) to browse the topology, events and diagnoses

Guide: [docs/diagnosis.md](docs/diagnosis.md). All seven simulated scenarios are explained by the right rule; the real-lab recordings are still to come.

## Milestone 006: First integrated release (days 76-90, built)

**Goal:** something another engineer could install.

- Docker images for the collector and the central server, self-hosted
- documented install on Ubuntu, upgrade and backup
- the full GNS3 validation network passes: discovery, monitoring, every recorded failure scenario detected and explained
- release notes, known limits

Built: `Dockerfile` (server and collector targets), `docker-compose.yml`, [docs/install.md](docs/install.md), CI in `.github/workflows/ci.yml`, [CHANGELOG.md](CHANGELOG.md). Still to do before tagging v0.1.0: run [docs/testing/end-to-end.md](docs/testing/end-to-end.md) on the real GNS3 lab and add its recordings as tests.

## Later (after day 90)

- Milestone 007: Act, with authorization. Proposed changes with impact prediction, an explicit approval step, verification after the change and automatic rollback. Only after the diagnosis accuracy has been measured on recorded scenarios.
- Configuration collection over SSH and vendor APIs; more vendors (Juniper, Arista, MikroTik, Linux with lldpd)
- IPv6 everywhere (scope, sweep, IP-MIB `ipAddressTable`)
