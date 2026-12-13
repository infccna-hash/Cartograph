# Changelog

## v0.1.0 (unreleased): first integrated release

The first version that covers the whole 90-day plan: discover a network,
map it, watch it, notice failures and explain them. Tested on simulated
recordings of the GNS3 labs; **not yet validated on a real lab** (that is the
next step, see [docs/testing/end-to-end.md](docs/testing/end-to-end.md)).

### What it does

- **Discovery (001)**: ICMP sweep, ARP, SNMP v2c, LLDP and CDP. Every device
  and link is marked verified, reported, observed or inferred, with evidence.
  Output as JSON, Mermaid and Graphviz. Record and replay any run.
- **Layer 2 and inventory (002)**: VLANs, access/trunk ports, MAC tables to
  place hosts on switch ports, spanning tree state, ENTITY-MIB model and
  serial, SNMPv3 (authPriv), and `cartograph diff` between two runs.
- **Monitoring (003)**: `cartograph collect` on a schedule with local history;
  offline-first outbox; `cartograph-server` with PostgreSQL and an HTTP API;
  a token per collector.
- **Failure detection (004)**: 19 event kinds (interface, neighbor, OSPF,
  errors, device, host, baseline), each with evidence.
- **Diagnosis (005)**: rules that explain events with a confidence level,
  what was ruled out, impact (who is cut off), commands to verify and
  recommendations. Web UI (React + TypeScript) embedded in the server.
- **Packaging (006)**: Docker images and Compose, install/upgrade/backup
  guide, CI.

### Known limits

- Cisco IOS/IOSv is the only platform checked; other vendors should work for
  the standard MIBs (IF, IP, LLDP, BRIDGE, ENTITY, OSPF) but are untested.
- IPv4 only. No IPv6 discovery yet.
- OSPF is the only routing protocol read (no BGP, EIGRP).
- Impact analysis follows physical links, not routing tables: "no device cut
  off" means a path exists, not that routing has converged onto it.
- Host placement needs the switch MAC table to see the host (it ages out
  after about 5 minutes of silence); quiet hosts may be listed without a port.
- `interface-errors` rule cannot tell a bad cable from a duplex mismatch; it
  lists both.
- Web UI shows the latest run only (history is in the API).
- Diagnoses need two runs (except the static MTU/subnet checks).
- Recommendations only. Cartograph never changes the network (autonomy
  level 4 of 5 is the ceiling in this release).
