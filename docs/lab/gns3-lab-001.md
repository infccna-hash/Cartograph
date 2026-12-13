# GNS3 lab 001: the Milestone 001 validation network

This is the lab Cartograph's Milestone 001 is checked against. It is small on
purpose: four managed devices, one device outside the scope, two hosts,
a redundant link and two IP subnets. Every element tests one rule of the
topology builder.

The simulated version of this exact lab lives in `testdata/lab-001/` and runs
in the unit tests. Building the real one and comparing the two is the
acceptance test.

## Topology

```
                     10.0.12.0/30  (OSPF area 0)
          R1 Gi0/0 ───────────────────────── Gi0/0 R2 Gi0/2 ──── Gi0/0 R3
          Gi0/1 .1                                  Gi0/1 .2      10.0.23.0/24
            │                                         │            (OUTSIDE the scope)
            │  192.168.99.0/24  (management, VLAN 1)  │
          Gi0/0                                     Gi0/0
           SW1 Gi0/1 ═══════════════════════ Gi0/1 SW2
           .11 Gi0/2 ═══════════════════════ Gi0/2 .12      (two links: STP blocks one)
          Gi1/0                                     Gi1/0
            │                                         │
       collector (Ubuntu)                          PC1 (VPCS)
       192.168.99.100                              192.168.99.50
```

| Node | GNS3 template | Role |
|---|---|---|
| R1, R2, R3 | Cisco IOSv (vios-adventerprisek9) | routers, OSPF |
| SW1, SW2 | Cisco IOSvL2 (vios_l2) | layer 2 switches with a Vlan1 management address |
| collector | Ubuntu (VM appliance, or your Ubuntu host through a Cloud node) | runs `cartograph` |
| PC1 | VPCS | a host with no SNMP, to test "observed" |

### What each piece tests

| Element | Expected result in Cartograph |
|---|---|
| R1, R2, SW1, SW2 answer SNMP | 4 **verified** devices |
| R1, R2 are reachable at two addresses each | each is polled once, not counted twice |
| every cable between them runs CDP and LLDP | 5 **verified** links (SW1-SW2 twice) |
| R3 is announced by R2, but 10.0.23.3 is outside `--scope` | R3 is **reported**, and is never contacted |
| PC1 and the collector have no SNMP | 2 **observed** hosts |
| shared IP subnets | 3 **inferred** segments: 192.168.99.0/24, 10.0.12.0/30, 10.0.23.0/24 |

## Device configuration

Paste these in configuration mode (`configure terminal`). The SNMP community
is read-only (`RO`) and ACL 10 allows only the collector to use it: always
limit SNMP to your management stations.

### R1

```
hostname R1
ip domain-name lab.local
no ip domain-lookup
!
interface GigabitEthernet0/0
 description to R2 Gi0/0
 ip address 10.0.12.1 255.255.255.252
 no shutdown
interface GigabitEthernet0/1
 description to SW1 Gi0/0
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

### R2

```
hostname R2
ip domain-name lab.local
no ip domain-lookup
!
interface GigabitEthernet0/0
 description to R1 Gi0/0
 ip address 10.0.12.2 255.255.255.252
 no shutdown
interface GigabitEthernet0/1
 description to SW2 Gi0/0
 ip address 192.168.99.2 255.255.255.0
 no shutdown
interface GigabitEthernet0/2
 description to R3 Gi0/0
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

### R3 (no SNMP needed: it must stay outside the scope)

```
hostname R3
ip domain-name lab.local
interface GigabitEthernet0/0
 ip address 10.0.23.3 255.255.255.0
 no shutdown
router ospf 1
 network 10.0.23.0 0.0.0.255 area 0
cdp run
lldp run
end
write memory
```

### SW1 (SW2 is the same with `hostname SW2`, `192.168.99.12`, and "to R2 Gi0/1" / "PC1" descriptions)

```
hostname SW1
ip domain-name lab.local
no ip domain-lookup
!
interface range GigabitEthernet0/1 - 2
 description trunk to SW2
 switchport trunk encapsulation dot1q
 switchport mode trunk
interface GigabitEthernet0/0
 description to R1 Gi0/1
 switchport mode access
interface GigabitEthernet1/0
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

### PC1 (VPCS)

```
ip 192.168.99.50/24 192.168.99.1
save
```

### Collector (Ubuntu)

Give it `192.168.99.100/24` with gateway `192.168.99.1` (R1), so it can also
reach `10.0.12.0/30`. With netplan, in `/etc/netplan/01-lab.yaml`:

```yaml
network:
  version: 2
  ethernets:
    ens3:                      # your interface name: see "ip -br link"
      addresses: [192.168.99.100/24]
      routes: [{to: default, via: 192.168.99.1}]
```

then `sudo netplan apply`. Install the SNMP tools for checking by hand:
`sudo apt install snmp`.

## Check the lab before running Cartograph

Never trust a tool you have not checked by hand first.

```bash
ping -c 2 192.168.99.1      # R1
ping -c 2 10.0.12.2         # R2, through R1: proves routing works
snmpget -v2c -c cartograph-ro 192.168.99.1 1.3.6.1.2.1.1.5.0     # R1's sysName
snmpbulkwalk -v2c -c cartograph-ro -On 192.168.99.11 1.3.6.1.4.1.9.9.23.1.2.1.1.6   # SW1's CDP neighbor names
snmpbulkwalk -v2c -c cartograph-ro -On 192.168.99.11 1.0.8802.1.1.2.1.4.1.1.9      # SW1's LLDP neighbor names
```

On each device, `show cdp neighbors` and `show lldp neighbors` are the CLI
views of the tables Cartograph reads. If the LLDP walk returns nothing but the
CLI shows neighbors, this IOS image does not expose LLDP-MIB over SNMP. That
is fine: CDP covers every Cisco-to-Cisco link, and Cartograph says so in the
device notes instead of guessing.

## Run Cartograph

Build on your Ubuntu machine (Go 1.21 or newer) and copy the binary to the collector:

```bash
git clone https://github.com/infccna-hash/Cartograph.git && cd Cartograph
go test ./...
go build -o cartograph ./cmd/cartograph
scp cartograph user@192.168.99.100:      # if the collector is a separate VM
```

On the collector:

```bash
export CARTOGRAPH_SNMP_COMMUNITY=cartograph-ro    # keeps it out of shell history
sudo ./cartograph discover --scope 192.168.99.0/24 --scope 10.0.12.0/30 --record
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
- [ ] R3 reported, management IP 10.0.23.3, and **no** packet sent to 10.0.23.3 (check with `sudo tcpdump -ni ens3 host 10.0.23.3` during a run: there must be nothing)
- [ ] 5 verified links with the right ports on both ends (check against `show cdp neighbors` on each device)
- [ ] R2 Gi0/2 to R3 Gi0/0 reported
- [ ] PC1 (192.168.99.50) and the collector observed
- [ ] 3 segments: 192.168.99.0/24, 10.0.12.0/30, 10.0.23.0/24
- [ ] no warnings, or each warning explained

Write down any difference, even small. A difference is either a bug in
Cartograph or something about the network you did not know yet: both are
worth a journal entry.

## Break it on purpose

Each experiment teaches one networking idea and checks one Cartograph rule.
Run discovery after each change, then undo it.

1. **One-sided neighbor.** On SW2: `no cdp run` and `no lldp run`. The links to
   SW2 drop from verified to reported, with a note saying SW2 is the silent
   side. Why can R2 still have SW2 in its table for a while? (Look up the CDP
   holdtime, 180 s, and LLDP's, 120 s.)
2. **Stale neighbor.** On R1: `interface Gi0/0`, `shutdown`, then run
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
