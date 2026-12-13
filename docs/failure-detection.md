# Failure detection (Milestone 004)

Every collector cycle compares the new run with the previous one and turns
the differences into **events**. An event is an observation of change ("R1
Gi0/0 went down"), never a guess about the cause; explaining causes is
Milestone 005 (diagnosis). Each event carries its evidence: the table, the
device and the time that show the change.

```bash
# inside the collector: automatic, written to runs/<id>/events.json and sent to the server
./cartograph collect ... --baseline baseline.json

# by hand, between any two run folders
./cartograph events --old runs/<before> --new runs/<after> [--baseline baseline.json]
```

## Event kinds

| Kind | Severity | Raised when | Evidence |
|---|---|---|---|
| `device-unreachable` | critical | a device that answered SNMP stops answering | last good poll, failed poll |
| `device-recovered` | info | it answers again | |
| `device-restarted` | warning | `sysUpTime` went backwards | both uptimes |
| `interface-down` | critical | `ifOperStatus` up → down while `ifAdminStatus` is still up | both statuses |
| `interface-shutdown` | warning | `ifAdminStatus` up → down (someone typed `shutdown`) | |
| `interface-up` | info | back up | |
| `neighbor-lost` / `neighbor-new` | warning / info | an LLDP/CDP link disappears / appears | |
| `link-degraded` | warning | a link goes from verified to reported (one side stopped confirming) | |
| `ospf-adjacency-down` | critical | an OSPF neighbor leaves FULL (gone, or stuck in a state) | `ospfNbrTable` |
| `ospf-adjacency-up` | info | a neighbor reaches FULL | |
| `errors-increasing` | warning | more than 10 new interface errors since the last run | `ifInErrors` / `ifOutErrors` before and after |
| `host-unreachable` | warning | a host that answered ping stops answering | |
| `host-moved` | info | a host is now learned on another switch edge port | MAC tables |
| `stp-topology-change` | warning | a link changes between blocking and forwarding | `dot1dStpPortState` |
| `address-changed` | warning | an interface's IP address or mask changes | `ipAddrTable` |
| `mtu-changed` | warning | an interface's MTU changes | `ifMtu` |
| `baseline-deviation` / `baseline-restored` | warning / info | the network starts / stops differing from the baseline | |

Counter rules: a difference is only used when the device did not restart
between the two runs (a restart resets the counters), and never when the
counter went down (someone cleared it).

## The baseline: "how the network should look"

Check a run by hand (Milestone 001 acceptance checklist), then accept it:

```bash
cp runs/<checked run>/topology.json baseline.json
```

From then on, every difference from the baseline is raised **once**, when it
appears (`baseline-deviation`), and again when it disappears
(`baseline-restored`). Update the baseline after a planned change.

## The failure scenarios

`testdata/scenarios/` holds seven recorded pairs of runs: `t0` healthy, `t1`
five minutes later with one failure. `go test ./internal/events` checks that
each produces exactly the expected events and nothing more.

The simulated scenarios use IOSv port names (R1-R2 on Gi0/0). In the real
lab with c7200 routers and IOU switches, the same link is R1 Gi1/0 to R2
Gi1/0 and PC1 hangs off SW2 Et0/3 (see [gns3-lab-001.md](lab/gns3-lab-001.md)).

| Scenario | What breaks | Reproduce it in GNS3 lab 001 |
|---|---|---|
| `healthy` | nothing (counters grow): **no event allowed** | leave it running |
| `link-down` | cable R1 Gi0/0 to R2 Gi0/0 cut | right-click the link, Delete (or suspend it) |
| `admin-shutdown` | `shutdown` on R2 Gi0/0 | `interface Gi0/0`, `shutdown` on R2 |
| `ospf-mtu-mismatch` | R2 Gi0/0 MTU 1400, OSPF stuck in EXSTART | `interface Gi0/0`, `ip mtu 1400` on R2 |
| `subnet-mismatch` | R2 Gi0/0 readdressed 10.0.12.6/30 | `ip address 10.0.12.6 255.255.255.252` on R2 Gi0/0 |
| `interface-errors` | input errors on SW2 Gi1/0 (PC1) | hard in GNS3; a "packet filter" on the link with corruption does it |
| `switch-down` | SW2 powered off | stop SW2 |

To run a scenario against your lab: start `cartograph collect --interval 1m`,
wait for two quiet cycles (no events), break one thing, wait one cycle, then
read `runs/<latest>/events.json` or the server's `/api/v1/events`. Repair it
and watch the `*-up` / `*-recovered` / `baseline-restored` events. Record each
broken lab state with `cartograph discover --record` so it can join
`testdata/scenarios/` as a real-lab regression test.

NETWORKING NOTE: in `ospf-mtu-mismatch` nothing is "down": the cable is up,
ping works, and `show ip ospf neighbor` lists the neighbor. Only its state,
EXSTART, shows that the routers cannot exchange their databases (the one
with the bigger MTU sends DBD packets the other drops). This is why
Cartograph reads protocol state and not just reachability.
