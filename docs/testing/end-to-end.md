# End-to-end test: Cartograph on the real GNS3 lab, from Milestone 001 to 006

Everything in Cartograph has been tested against **simulated** recordings
(`testdata/`). This guide is the real test: build the GNS3 lab, run each
milestone against it in order, and compare what Cartograph says with what
the devices say. Each step builds on the one before, so do them in order.

Plan about 7 sessions of 2 hours. Write what you find in your journal
(`docs/learning/day-NNN.md`): every difference is either a bug in Cartograph
or something about the network you did not know yet.

| Step | Milestone | What you prove | Time |
|---|---|---|---|
| 0 | all | the code builds and every simulated test passes on your machine | 20 min |
| 1 | 001 | discovery finds the lab and marks every element correctly | 2 sessions |
| 2 | 002 | hosts on the right ports and VLANs, STP, inventory, SNMPv3 | 1 session |
| 3 | 003 | the collector runs on a schedule and survives a server outage | 1 session |
| 4 | 004 | each failure you cause is detected, with evidence | 1 session |
| 5 | 005 | each failure is explained correctly; the web UI shows it | 1 session |
| 6 | 006 | a fresh install with Docker, an upgrade, a backup and a restore | 1 session |

Golden rule for every step: **check by hand first, then compare with
Cartograph.** Never accept an answer from the tool you have not verified on
the device CLI at least once.

---

## Step 0: build and run the simulated tests (no lab yet)

On your Ubuntu machine:

```bash
sudo apt-get install -y golang-go git snmp     # or Go from go.dev if apt's is older than 1.21
git clone https://github.com/infccna-hash/Cartograph.git && cd Cartograph
git checkout claude/project-thread-hbtuxb      # until the pull request is merged
go version                                      # 1.21 or newer
go test ./...                                   # every package "ok"
go build -o cartograph ./cmd/cartograph
go build -o cartograph-server ./cmd/cartograph-server
go build -o netprobe ./cmd/netprobe
```

Then try each milestone on the simulated lab, so you know what "right" looks like:

```bash
./netprobe | head -30                                                   # 000: this machine's interfaces
./cartograph discover --scope 192.168.99.0/24 --scope 10.0.12.0/30 --replay testdata/lab-001   # 001
./cartograph render --in runs/<that run>/topology.json --format text
S=testdata/scenarios/switch-down
./cartograph discover --scope 192.168.99.0/24 --scope 10.0.12.0/30 --replay $S/t0   # run A
./cartograph discover --scope 192.168.99.0/24 --scope 10.0.12.0/30 --replay $S/t1   # run B
./cartograph diff     --old runs/<A>/topology.json --new runs/<B>/topology.json      # 002
./cartograph events   --old runs/<A> --new runs/<B>                                  # 004
./cartograph diagnose --old runs/<A> --new runs/<B>                                  # 005
```

- [ ] `go test ./...` passes
- [ ] the lab-001 replay prints 4 verified devices, 5 verified links
- [ ] `diagnose` on switch-down says "SW2.lab.local is down", high confidence, PC1 cut off

If any of these fail on your machine, stop and send me the output: the rest
depends on them.

---

## Step 1 (Milestone 001): discovery on lab 001

Build the lab exactly as in [docs/lab/gns3-lab-001.md](../lab/gns3-lab-001.md)
(c7200 routers, IOU L2 switches, VPCS, and your computer as the
collector at 192.168.99.100 through a tap interface).

1. Check the lab by hand ("Check the lab before running Cartograph" in that
   guide): ping, `snmpget`, `show cdp neighbors`, `show lldp neighbors`.
2. Run discovery with recording on:

   ```bash
   export CARTOGRAPH_SNMP_COMMUNITY=cartograph-ro
   sudo -E ./cartograph discover --scope 192.168.99.0/24 --scope 10.0.12.0/30 --record
   ```

3. Go through the **acceptance checklist** in the lab guide, line by line.
   In short:
   - [ ] 4 verified devices (R1, R2, SW1, SW2)
   - [ ] R3 **reported** (seen by R2's CDP, outside the scope) and never contacted: `sudo tcpdump -ni tap0 host 10.0.23.3` stays silent during a run
   - [ ] 5 verified links, ports matching `show cdp neighbors` on both ends
   - [ ] R2 Gi3/0 to R3 Gi1/0 one-sided (reported)
   - [ ] PC1 and the collector observed
   - [ ] 3 segments: 192.168.99.0/24, 10.0.12.0/30, 10.0.23.0/24
4. Render the map and compare it with your GNS3 canvas:
   `./cartograph render --in runs/<run>/topology.json --format mermaid` (paste into mermaid.live).
5. Do the "Break it on purpose" exercises in the lab guide (wrong community,
   SNMP ACL, LLDP off): Cartograph must say what it could not see, never guess.
6. **Send the recording back**: copy `runs/<run>/recording/` to
   `testdata/lab-001-real/` in the repo (or attach it in our project). The test
   `TestRealLabRecording` picks it up automatically, so your real lab becomes a
   permanent regression test.

---

## Step 2 (Milestone 002): VLANs, host placement, STP, inventory, SNMPv3

Add the changes in [docs/lab/gns3-lab-002.md](../lab/gns3-lab-002.md)
(VLAN 10, SRV1, SRV2, router on a stick, optional SNMPv3 user).

```bash
sudo -E ./cartograph discover --scope 192.168.99.0/24 --scope 10.0.12.0/30 --scope 192.168.10.0/24 --record
./cartograph diff --old runs/<step-1 run>/topology.json --new runs/<this run>/topology.json
```

- [ ] each host's port matches `show mac address-table` (ping from the host first so its MAC is fresh)
- [ ] VLAN 10 "SERVERS" with SRV1 and SRV2; access ports match `show vlan brief`
- [ ] the port Cartograph marks STP blocking is the BLK port in `show spanning-tree vlan 1`
- [ ] model and serial match `show inventory`
- [ ] the diff lists exactly the new subnet, the two servers and their links
- [ ] SNMPv3: the same result with `--snmp-version 3 --v3-user carto ...`, and **no** answer with a wrong password
- [ ] experiment: move SRV1 to another port, run again, `diff` says it moved

---

## Step 3 (Milestone 003): continuous collection and the server

Follow [docs/monitoring.md](../monitoring.md) sections 1 to 6 (PostgreSQL,
secrets, TLS, server, collector, queries). Use `--interval 1m` in the lab so
you do not wait long.

- [ ] the collector logs one run per minute and `sync: sent 1 batch(es)`
- [ ] `/api/v1/collectors/<id>/runs` lists them
- [ ] a wrong `CARTOGRAPH_COLLECTOR_TOKEN` is refused (401), and the collector keeps the batch
- [ ] **offline-first**: stop the server for 3 cycles, start it again: all 3 runs arrive, in order, none twice ("Check offline-first yourself")
- [ ] counters: `/api/v1/facts?subject=192.168.99.1&attribute=if.1.counters` grows over time

---

## Step 4 (Milestone 004): cause failures, check the events

With the collector running every minute, first save a baseline once the lab
is healthy and checked:

```bash
cp <data>/runs/<latest>/topology.json baseline.json
# restart the collector with --baseline baseline.json
```

Then do each failure from the table in
[docs/failure-detection.md](../failure-detection.md#the-failure-scenarios),
**one at a time**: wait for 2 quiet cycles, break it, wait 1 to 2 cycles,
read the events, repair, wait for the recovery events.

| Failure | Do it in GNS3 | Expected events (at least) |
|---|---|---|
| link down | delete or suspend the R1 Gi1/0 to R2 Gi1/0 link | interface-down on both, neighbor-lost, ospf-adjacency-down both ways |
| admin shutdown | R2: `interface Gi1/0`, `shutdown` | interface-shutdown on R2, interface-down on R1, neighbor-lost, OSPF down |
| OSPF MTU mismatch | R2 Gi1/0: `ip mtu 1400` | mtu-changed, OSPF down (state EXSTART/EXCHANGE) |
| subnet mismatch | R2 Gi1/0: `ip address 10.0.12.6 255.255.255.252` | address-changed, OSPF down |
| switch down | stop SW2 | device-unreachable SW2, its neighbors' ports down, PC1 unreachable |
| errors | hard to make in GNS3; skip, or use a link filter with packet corruption | errors-increasing |

For each one:

- [ ] `./cartograph events --old <data>/runs/<before> --new <data>/runs/<after>` lists the expected events and **nothing unrelated**
- [ ] every event shows its evidence, and you can find the same thing on the CLI (`show interfaces`, `show ip ospf neighbor`, `show cdp neighbors`)
- [ ] after the repair: interface-up / ospf-adjacency-up / device-recovered / baseline-restored
- [ ] record the broken state: `sudo -E ./cartograph discover ... --record`, and keep the healthy one before it. Each pair becomes `testdata/scenarios/<name>-real/{t0,t1}`

---

## Step 5 (Milestone 005): diagnoses and the web UI

Repeat the failures from step 4 (or use the run folders you already have):

```bash
./cartograph diagnose --old <data>/runs/<before> --new <data>/runs/<after>
```

Expected results are in [docs/diagnosis.md](../diagnosis.md#expected-results-on-the-recorded-scenarios).
For each failure:

- [ ] exactly one diagnosis, with the right cause and confidence (link down: high; MTU: high; switch down: high, PC1 cut off)
- [ ] no "unexplained" item (if there is one, that is a missing rule: send me the two run folders)
- [ ] the "Check by hand" commands, run on the devices, confirm it
- [ ] the recommendation would actually fix it (apply it yourself, then confirm the next run is clean)
- [ ] a trick case: block SNMP on SW2 with an ACL instead of stopping it. Cartograph must say **"stopped answering SNMP but its links are up"** (medium), not "SW2 is down"

Web UI: open the server's address in a browser (`https://<server>:8443/`
with your setup from step 3; give the view token).

- [ ] Overview: device and host counts match step 1 and 2
- [ ] Topology: the map matches GNS3; click R1 and compare the interface table with `show ip interface brief`
- [ ] break a link: within a cycle or two, Diagnoses shows it, the Events tab lists the events, and cut-off devices turn red on the map

---

## Step 6 (Milestone 006): install like another engineer would

On a **fresh** Ubuntu VM (not your development machine), follow
[docs/install.md](../install.md) exactly, without using anything you know
that is not written there. Every place you had to guess is a documentation bug.

- [ ] `docker compose up -d --build` starts db, server and collector
- [ ] the UI on http://127.0.0.1:8080 shows the lab within one interval
- [ ] backup with `pg_dump`, then `docker compose down -v`, `up -d`, restore: the run history is back
- [ ] upgrade: `git checkout` a newer commit, `docker compose up -d --build`: history kept, collector reconnects
- [ ] the collector container has only NET_RAW: `docker inspect <collector> --format '{{.HostConfig.CapAdd}} {{.HostConfig.CapDrop}}'`

---

## When everything passes

1. Add your real recordings to `testdata/` (step 1, step 4) and run `go test ./...`.
2. Tick the checklists in the lab guides and write the results in your journal.
3. Tag the release: `git tag v0.1.0 && git push --tags`, and move the
   CHANGELOG entry from "unreleased" to the date.

If a step fails, note: the step, the command, what you expected, what
Cartograph said, and what the device CLI said. Send me that with the run
folders (or the `recording/` folder), and I will turn it into a test first,
then a fix.
