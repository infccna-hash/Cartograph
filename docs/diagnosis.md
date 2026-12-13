# Diagnosis and the web UI (Milestone 005)

Milestone 004 says **what changed** (events). Milestone 005 says **why**:
the most likely cause, the evidence for it, what was ruled out, who is
affected, how to check it by hand, and what an administrator could do.

Cartograph stays at autonomy levels 2 to 4 (Understand, Investigate,
Recommend). It never changes the network: every recommendation is for you.

```bash
# inside the collector: automatic, written to runs/<id>/diagnoses.json and sent to the server
./cartograph collect ...

# by hand, between two run folders
./cartograph diagnose --old runs/<before> --new runs/<after>

# on a single run: only the static checks (MTU or subnet mismatch on a live link)
./cartograph diagnose --new runs/<run>
```

## How a diagnosis is made

The engine is `internal/diagnose/diagnose.go`. Each failure pattern is one
plain Go function (a "rule") that you can read top to bottom. A rule:

1. looks for its symptom in the events,
2. checks the current state for what would confirm it or rule it out,
3. **claims** the events it explains, so one root cause is reported once
   instead of as five separate alarms,
4. says how confident it is: **high** (the evidence matches and the usual
   alternatives are excluded), **medium** (it fits, but something could
   not be checked), **low** (a lead, not a conclusion).

Rules run from the broadest cause to the narrowest. A dead switch explains
its neighbors' ports going down, the lost LLDP/CDP links and the OSPF
adjacency that ran across it, so "device down" runs first and claims them.
Any event no rule explains is still shown, as a low-confidence
"unexplained" item: nothing is silently dropped.

| Rule | Symptom | What decides it | Confidence |
|---|---|---|---|
| device down | `device-unreachable` | every neighbor port facing it also went down → device stopped; neighbor ports still up → only its management plane (SNMP ACL, community, CPU) | high / medium |
| admin shutdown | `interface-shutdown` | `ifAdminStatus` went down: someone typed `shutdown` | high |
| link down | `interface-down` | both ends down while both are admin up → cable/port/GNS3 link; only one end → that port | high / medium |
| OSPF MTU mismatch | adjacency stuck in EXSTART/EXCHANGE | both interfaces up, `ifMtu` differs | high |
| subnet mismatch | adjacency lost | both interfaces up, addresses in different subnets | high |
| OSPF other | adjacency lost | none of the above: area, timers, authentication, network type | medium |
| interface errors | `errors-increasing` | always physical: cable, noise, duplex mismatch | medium |
| host unreachable | `host-unreachable` | its switch port down → unplugged or off; port up → firewall, hung, new address | medium / low |
| static checks | none (current state) | MTU or subnet differs across a verified, up link | high |

> NETWORKING NOTE: the most useful evidence is often what did **not**
> change. A switch that lost power takes its neighbors' ports down with it;
> a switch whose SNMP was blocked does not. A link cut leaves both ends
> admin up; a `shutdown` changes ifAdminStatus. Rules compare these.

## Impact

For a failed link or device, Cartograph rebuilds the previous run's map,
removes what failed, and walks it from the collector. Devices reachable
before and not after are **cut off**. This is a physical-connectivity
estimate: it knows the cables, not the routing tables, so a redundant path
on paper may still be unused if OSPF or STP does not converge onto it. The
summary says so.

## Expected results on the recorded scenarios

`go test ./internal/diagnose/` checks that each scenario gives exactly this:

The simulated scenarios use IOSv port names (R1-R2 on Gi0/0). In the real
lab with c7200 routers and IOU switches, the same link is R1 Gi1/0 to R2
Gi1/0 and PC1 hangs off SW2 Et0/3 (see [gns3-lab-001.md](lab/gns3-lab-001.md)).

| Scenario | Diagnosis | Confidence | Cut off |
|---|---|---|---|
| healthy | none | | |
| link-down | link R1 Gi0/0 ↔ R2 Gi0/0 down | high | nobody (the management LAN is a second path) |
| admin-shutdown | R2 Gi0/0 shut down by configuration | high | nobody |
| ospf-mtu-mismatch | OSPF MTU mismatch R1 ↔ R2 | high | |
| subnet-mismatch | IP subnet mismatch R1 ↔ R2 | high | |
| interface-errors | physical-layer errors on SW2 Gi1/0 | medium | |
| switch-down | SW2 is down | high | PC1 (192.168.99.50) |

It also checks that every event of each failure scenario is claimed by a
real rule (none left "unexplained"), and that every diagnosis has evidence
and at least one recommendation.

## Adding a rule

1. Break something in GNS3, record two runs (`--record`), add them as a
   scenario folder under `testdata/scenarios/<name>/{t0,t1}`.
2. Run `./cartograph diagnose`: if the result is "unexplained", that is your
   new rule's symptom.
3. Write the rule as a new function, call it from `Run` at the right place
   in the order, and add the expected line to `TestScenarioDiagnoses`.

## Web UI

`cartograph-server` serves a small web interface at `/`, built with React
and TypeScript (`web/src/`) and embedded in the Go binary, so there is
nothing else to install. Pages:

- **Overview**: counts, open problems, recent runs, warnings.
- **Topology**: the latest map. Solid green = verified link, dashed =
  one-sided, dotted = host placed from a MAC table, orange = STP blocking.
  The collector has a blue outline; devices cut off by a current problem are
  red. Click a device for its interfaces and evidence.
- **Diagnoses**: each diagnosis laid out as above.
- **Events**: everything that changed, newest first, with evidence.

It refreshes every 30 seconds. If `CARTOGRAPH_VIEW_TOKEN` is set, it asks
for the token once and keeps it for the browser tab only.

API: `GET /api/v1/collectors/{id}/diagnoses` (latest run, or `?run=<id>`).

To change the UI:

```bash
cd web
npm ci
npm run dev      # http://localhost:5173, forwards /api to a server on 127.0.0.1:8080
npm run build    # writes web/dist, which "go build" embeds
```

The built `web/dist` is committed so that building the Go binary does not
need Node.js. Commit it again after `npm run build`.
