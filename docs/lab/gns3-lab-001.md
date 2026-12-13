# GNS3 lab 001: the Milestone 001 validation network

This is the lab Cartograph's Milestone 001 is checked against. It is small on
purpose: four managed devices, one device outside the scope, two hosts,
a redundant link and two IP subnets. Every element tests one rule of the
topology builder.

The simulated version of this lab lives in `testdata/lab-001/` and runs in
the unit tests. Building the real one and comparing the two is the
acceptance test.

## Images

| Lab role | GNS3 image | Why this one |
|---|---|---|
| R1, R2, R3 | **c7200** (Dynamips), IOS 15.x, e.g. `c7200-adventerprisek9-mz.153-*` | runs OSPF, SNMP, CDP and LLDP; light enough for a laptop |
| SW1, SW2 | **IOU L2** 15.1a (`i86bi-linux-l2-*`) | a real IOS layer 2 switch: VLANs, STP, MAC table, BRIDGE-MIB |
| PC1 | VPCS | a host with no SNMP, to test "observed" |
| collector | **your own Ubuntu computer**, joined to the lab through a GNS3 Cloud node on a `tap0` interface | runs `cartograph` |

Do not use older images such as the c3745 with IOS 12.4: they lack LLDP and
some of the MIBs Cartograph reads, and would make the checks noisy.

If you have IOSv and IOSvL2 instead, the lab works the same; only the port
names change (IOSv: Gi0/0 to Gi0/3; IOSvL2: Gi0/0 to Gi3/3). The simulated
recordings in `testdata/` use IOSv names. Cartograph never assumes a port
name: it matches "Et0/0", "Eth0/0" and "Ethernet0/0" as the same port, and
takes names from each device's own interface table.

### Adapters

- **c7200**: in the node's *Configure* dialog, *Slots*, put a **PA-GE** in
  slots 1, 2 and 3 (one Gigabit port each: Gi1/0, Gi2/0, Gi3/0). Leave
  slot 0 as it is; it is not used. R1 needs slots 1 and 2, R3 only slot 1.
- **c7200 CPU**: set the **Idle-PC** value (right-click the router, *Idle-PC*,
  pick a value marked with `*`). Without it, each router uses 100% of a CPU core.
- **IOU L2**: the default of 2 Ethernet adapters gives Et0/0 to Et0/3 and
  Et1/0 to Et1/3. This lab uses Et0/0 to Et0/3; lab 002 adds Et1/0.

## Topology

```
                     10.0.12.0/30  (OSPF area 0)
          R1 Gi1/0 ───────────────────────── Gi1/0 R2 Gi3/0 ──── Gi1/0 R3
          Gi2/0 .1                                  Gi2/0 .2      10.0.23.0/24
            │                                         │            (OUTSIDE the scope)
            │  192.168.99.0/24  (management, VLAN 1)  │
          Et0/0                                     Et0/0
           SW1 Et0/1 ═══════════════════════ Et0/1 SW2
           .11 Et0/2 ═══════════════════════ Et0/2 .12      (two links: STP blocks one)
          Et0/3                                     Et0/3
            │                                         │
       Cloud (tap0)                                PC1 (VPCS)
       collector = your computer                   192.168.99.50
       192.168.99.100
```

| Cable | End A | End B |
|---|---|---|
| 1 | R1 Gi1/0 | R2 Gi1/0 |
| 2 | R1 Gi2/0 | SW1 Et0/0 |
| 3 | R2 Gi2/0 | SW2 Et0/0 |
| 4 | R2 Gi3/0 | R3 Gi1/0 |
| 5 | SW1 Et0/1 | SW2 Et0/1 |
| 6 | SW1 Et0/2 | SW2 Et0/2 |
| 7 | SW1 Et0/3 | Cloud, tap0 |
| 8 | SW2 Et0/3 | PC1 e0 |

### What each piece tests

| Element | Expected result in Cartograph |
|---|---|
| R1, R2, SW1, SW2 answer SNMP | 4 **verified** devices |
| R1, R2 are reachable at two addresses each | each is polled once, not counted twice |
| every cable between them runs CDP (and LLDP where the image has it) | 5 **verified** links (SW1-SW2 twice) |
| R3 is announced by R2, but 10.0.23.3 is outside `--scope` | R3 is **reported**, and is never contacted |
| PC1 and the collector have no SNMP | 2 **observed** hosts |
| shared IP subnets | 3 **inferred** segments: 192.168.99.0/24, 10.0.12.0/30, 10.0.23.0/24 |

A link is verified when **both ends** report each other through CDP **or**
LLDP. CDP alone is enough on an all-Cisco lab, so if one of your images
refuses `lldp run`, nothing in the checklist changes: Cartograph notes that
LLDP is missing on that device instead of guessing.

## Device configuration

Paste these in configuration mode (`configure terminal`). The SNMP community
is read-only (`RO`) and ACL 10 allows only the collector to use it: always
limit SNMP to your management stations.

If a device answers `% Invalid input` to `lldp run`, skip that line: the
image has no LLDP, and CDP covers it.

### R1 (c7200)

```
hostname R1
ip domain-name lab.local
no ip domain-lookup
!
interface GigabitEthernet1/0
 description to R2 Gi1/0
 ip address 10.0.12.1 255.255.255.252
 no shutdown
interface GigabitEthernet2/0
 description to SW1 Et0/0
 ip address 192.168.99.1 255.255.255.0
 no shutdown
interface Loopback0
 ip address 1.1.1.1 255.255.255.255
!
router ospf 1
 router-id 1.1.1.1
 network 1.1.1.1 0.0.0.0 area 0
 network 10.0.12.0 0.0.0.3 area 0
 network 192.168.99.0 0.0.0.255 area 0
!
cdp run
lldp run
access-list 10 permit 192.168.99.100
snmp-server community cartograph-ro RO 10
snmp-server ifindex persist
end
write memory
```

### R2 (c7200)

```
hostname R2
ip domain-name lab.local
no ip domain-lookup
!
interface GigabitEthernet1/0
 description to R1 Gi1/0
 ip address 10.0.12.2 255.255.255.252
 no shutdown
interface GigabitEthernet2/0
 description to SW2 Et0/0
 ip address 192.168.99.2 255.255.255.0
 no shutdown
interface GigabitEthernet3/0
 description to R3 Gi1/0
 ip address 10.0.23.2 255.255.255.0
 no shutdown
interface Loopback0
 ip address 2.2.2.2 255.255.255.255
!
router ospf 1
 router-id 2.2.2.2
 network 2.2.2.2 0.0.0.0 area 0
 network 10.0.12.0 0.0.0.3 area 0
 network 10.0.23.0 0.0.0.255 area 0
 network 192.168.99.0 0.0.0.255 area 0
!
cdp run
lldp run
access-list 10 permit 192.168.99.100
snmp-server community cartograph-ro RO 10
snmp-server ifindex persist
end
write memory
```

### R3 (c7200, no SNMP needed: it must stay outside the scope)

```
hostname R3
ip domain-name lab.local
no ip domain-lookup
interface GigabitEthernet1/0
 description to R2 Gi3/0
 ip address 10.0.23.3 255.255.255.0
 no shutdown
router ospf 1
 network 10.0.23.0 0.0.0.255 area 0
cdp run
lldp run
end
write memory
```

### SW1 (IOU L2)

```
hostname SW1
ip domain-name lab.local
no ip domain-lookup
!
interface range Ethernet0/1 - 2
 description trunk to SW2
 switchport trunk encapsulation dot1q
 switchport mode trunk
interface Ethernet0/0
 description to R1 Gi2/0
 switchport mode access
interface Ethernet0/3
 description collector
 switchport mode access
!
interface Vlan1
 ip address 192.168.99.11 255.255.255.0
 no shutdown
ip default-gateway 192.168.99.1
!
cdp run
lldp run
access-list 10 permit 192.168.99.100
snmp-server community cartograph-ro RO 10
snmp-server ifindex persist
end
write memory
```

### SW2 (IOU L2)

The same as SW1, with these differences:

```
hostname SW2
interface Ethernet0/0
 description to R2 Gi2/0
interface Ethernet0/3
 description PC1
interface Vlan1
 ip address 192.168.99.12 255.255.255.0
```

### PC1 (VPCS)

```
ip 192.168.99.50/24 192.168.99.1
save
```

### Collector: your computer, through a tap interface

Your computer joins the lab as `192.168.99.100`, plugged into SW1 Et0/3. This
needs the GNS3 server to run **on this computer** (the "local server"); a
tap interface on your computer is not visible inside a GNS3 VM.

1. Create the tap interface (once per boot; it disappears on reboot):

   ```bash
   sudo ip tuntap add dev tap0 mode tap user "$USER"
   sudo ip addr add 192.168.99.100/24 dev tap0
   sudo ip link set tap0 up
   # reach the R1-R2 link through R1. Only this route: your normal default
   # route and internet access stay as they are.
   sudo ip route add 10.0.12.0/30 via 192.168.99.1
   ```

2. In GNS3, drag a **Cloud** node into the project. *Configure*, tab
   *TAP interfaces*, add `tap0` (if it is not listed, tick *Show special
   Ethernet interfaces* or type the name). Connect the Cloud's `tap0` to
   SW1 Et0/3.

3. Check: `ip -br addr show tap0` shows `UP` (it says `DOWN` until GNS3
   opens it: start the project first), then `ping -c 2 192.168.99.11`.

To undo: `sudo ip link delete tap0`.

Install the SNMP tools for checking by hand: `sudo apt install snmp`.

## Check the lab before running Cartograph

Never trust a tool you have not checked by hand first.

```bash
ping -c 2 192.168.99.1      # R1
ping -c 2 192.168.99.12     # SW2, across the SW1-SW2 trunk
ping -c 2 10.0.12.2         # R2, through R1: proves routing works
snmpget -v2c -c cartograph-ro 192.168.99.1 1.3.6.1.2.1.1.5.0     # R1's sysName
snmpbulkwalk -v2c -c cartograph-ro -On 192.168.99.11 1.3.6.1.4.1.9.9.23.1.2.1.1.6   # SW1's CDP neighbor names
snmpbulkwalk -v2c -c cartograph-ro -On 192.168.99.11 1.0.8802.1.1.2.1.4.1.1.9      # SW1's LLDP neighbor names
snmpbulkwalk -v2c -c cartograph-ro -On 192.168.99.1 1.3.6.1.2.1.31.1.1.1.1         # R1's interface names (expect Gi1/0, Gi2/0)
```

On each device, `show cdp neighbors` and `show lldp neighbors` are the CLI
views of the tables Cartograph reads. If the LLDP walk returns nothing but the
CLI shows neighbors, this IOS image does not expose LLDP-MIB over SNMP. That
is fine: CDP covers every Cisco-to-Cisco link, and Cartograph says so in the
device notes instead of guessing.

## Run Cartograph

Build on your computer (Go 1.21 or newer). Since your computer is the
collector, there is nothing to copy:

```bash
cd Cartograph
go build -o cartograph ./cmd/cartograph
export CARTOGRAPH_SNMP_COMMUNITY=cartograph-ro    # keeps it out of shell history
sudo -E ./cartograph discover --scope 192.168.99.0/24 --scope 10.0.12.0/30 --record
```

`sudo` is only needed if unprivileged ping is not allowed; without it
Cartograph tells you how to enable it. The run prints a summary and writes
`runs/<run-id>/`:

| File | What it is |
|---|---|
| `topology.json` | devices, links, segments, each with status and evidence |
| `topology.mmd` | Mermaid diagram: paste into https://mermaid.live |
| `topology.dot` | Graphviz: `dot -Tsvg topology.dot -o topology.svg` |
| `facts.jsonl` | every observation, one per line: `jq . facts.jsonl \| less` |
| `devices.json` | the raw SNMP snapshot of each device |
| `recording/` | every raw answer, replayable offline with `--replay` |

## Acceptance checklist

Compare the summary with the table under "What each piece tests":

- [ ] 4 verified devices: R1, R2, SW1, SW2
- [ ] R3 reported, management IP 10.0.23.3, and **no** packet sent to 10.0.23.3 (check with `sudo tcpdump -ni tap0 host 10.0.23.3` during a run: there must be nothing)
- [ ] 5 verified links with the right ports on both ends (check against `show cdp neighbors` on each device): R1 Gi1/0-R2 Gi1/0, R1 Gi2/0-SW1 Et0/0, R2 Gi2/0-SW2 Et0/0, SW1 Et0/1-SW2 Et0/1, SW1 Et0/2-SW2 Et0/2
- [ ] R2 Gi3/0 to R3 Gi1/0 reported
- [ ] PC1 (192.168.99.50) and the collector (192.168.99.100) observed
- [ ] 3 segments: 192.168.99.0/24, 10.0.12.0/30, 10.0.23.0/24
- [ ] no warnings, or each warning explained

Differences that are expected with these images, and are not bugs:

- IOU L2 often reports no serial number in ENTITY-MIB: model or serial may
  be missing for SW1 and SW2. Cartograph leaves them empty rather than
  inventing one.
- IOU Ethernet ports report 10 Mbit/s; the c7200 PA-GE ports report 1000.
- The c7200's unused slot 0 port appears in R1/R2's interface list as down.

Write down any other difference, even small. A difference is either a bug in
Cartograph or something about the network you did not know yet: both are
worth a journal entry.

## Break it on purpose

Each experiment teaches one networking idea and checks one Cartograph rule.
Run discovery after each change, then undo it.

1. **One-sided neighbor.** On SW2: `no cdp run` and `no lldp run`. The links to
   SW2 drop from verified to reported, with a note saying SW2 is the silent
   side. Why can R2 still have SW2 in its table for a while? (Look up the CDP
   holdtime, 180 s, and LLDP's, 120 s.)
2. **Stale neighbor.** On R1: `interface Gi1/0`, `shutdown`, then run
   discovery immediately, and again after 3 minutes. What does R2 report each
   time, and why is a single neighbor report never enough proof?
3. **SNMP refused.** On SW1, change the ACL so it does not permit the
   collector. SW1 becomes reported (known only from its neighbors), and its
   links can no longer be verified. Notice that from the outside, "wrong
   community", "ACL" and "SNMP off" look the same: SNMP over UDP just stays
   silent. Cartograph does not pretend to know which one it is.
4. **Gone, but remembered.** In GNS3, suspend the link to PC1 (or stop it).
   PC1 no longer answers ping, but R2 keeps it in its ARP cache (4 hours by
   default on IOS). It still appears as observed, now with ARP as its only
   evidence and no ICMP reply. An ARP entry proves PC1 was there recently,
   not that it is there now: read the evidence list, not just the status.

## Send the recording back

Zip `runs/<run-id>/recording/` and add it to the repo as
`testdata/lab-001-real/`. From then on, `go test` checks Cartograph against
your real lab on every change, without the lab running. That is constitution
rule 6: every release is tested against real network scenarios.
