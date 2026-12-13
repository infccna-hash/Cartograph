# GNS3 lab 002: VLANs, servers and SNMPv3 (Milestone 002)

Lab 002 is lab 001 plus a server VLAN. It checks that Cartograph puts every
host on the right switch port and VLAN, and shows the spanning tree standby
link. Build lab 001 first ([gns3-lab-001.md](gns3-lab-001.md)); the changes
below are all additive.

```
   R1 Gi2/0 ──(trunk: VLAN 1 untagged, VLAN 10 tagged)── Et0/0 SW1
   R1 Gi2/0.10 = 192.168.10.1/24   (router on a stick: inter-VLAN routing)

   SW1 Et1/0 (access VLAN 10) ── SRV1  VPCS  192.168.10.10/24  gw .1
   SW2 Et1/0 (access VLAN 10) ── SRV2  VPCS  192.168.10.20/24  gw .1
```

| Element | Expected result in Cartograph |
|---|---|
| VLAN 10 "SERVERS" on both switches | listed under VLANs, with SRV1 and SRV2 as its hosts |
| SRV1, SRV2 have no SNMP | observed hosts, **placed** on SW1 Et1/0 and SW2 Et1/0 (inferred, from the MAC table) |
| PC1 and the collector | placed on SW2 Et0/3 and SW1 Et0/3 |
| two SW1-SW2 cables | one is marked "STP blocking: standby path" |
| ENTITY-MIB | model and serial number for every Cisco device |

## Configuration changes

### SW1 and SW2

```
vlan 10
 name SERVERS
interface Ethernet1/0
 description server
 switchport mode access
 switchport access vlan 10
```

On **SW1 only**, the port to R1 becomes a trunk so R1 can route between VLANs:

```
interface Ethernet0/0
 switchport trunk encapsulation dot1q
 switchport mode trunk
```

### R1: router on a stick

```
interface GigabitEthernet2/0.10
 encapsulation dot1Q 10
 ip address 192.168.10.1 255.255.255.0
router ospf 1
 network 192.168.10.0 0.0.0.255 area 0
```

NETWORKING NOTE: a trunk carries several VLANs over one cable by adding an
802.1Q tag (4 bytes, holding the VLAN number) to each frame. VLAN 1 is the
*native* VLAN here: its frames cross the trunk untagged, which is why R1's
plain Gi2/0 keeps working. The subinterface Gi2/0.10 handles frames tagged 10.

### Servers

Two VPCS nodes (any host without SNMP will do):

```
ip 192.168.10.10/24 192.168.10.1     (SRV1; SRV2 is 192.168.10.20)
save
```

The collector reaches 192.168.10.0/24 through R1: add the route on your
computer with `sudo ip route add 192.168.10.0/24 via 192.168.99.1`.

### SNMPv3 (optional, but do it once)

On every Cisco device (SNMPv3 with AES needs a crypto image, the ones named
`k9`; if `priv aes 128` is refused, the image has no crypto):

```
snmp-server group CARTO v3 priv access 10
snmp-server user carto CARTO v3 auth sha CartoAuth123 priv aes 128 CartoPriv123
```

Then run with `--snmp-version 3`:

```bash
export CARTOGRAPH_SNMP_AUTH_PASS=CartoAuth123 CARTOGRAPH_SNMP_PRIV_PASS=CartoPriv123
sudo -E ./cartograph discover --snmp-version 3 --v3-user carto \
  --scope 192.168.99.0/24 --scope 10.0.12.0/30 --scope 192.168.10.0/24 --record
```

The per-VLAN MAC tables are read with the SNMPv3 context `vlan-<id>`. If the
MAC tables come back empty with v3, add `context vlan-1` and `context vlan-10`
lines to the group (`snmp-server group CARTO v3 priv context vlan-10 access 10`).
With v2c they are read as community `<community>@<vlan>`, which needs no
extra configuration.

## Run and check

```bash
sudo ./cartograph discover --scope 192.168.99.0/24 --scope 10.0.12.0/30 --scope 192.168.10.0/24 --record
./cartograph diff --old runs/<lab-001 run>/topology.json --new runs/<this run>/topology.json
```

Check against the switches:

- [ ] `show mac address-table` on SW1 and SW2: each host's MAC is on the port Cartograph placed it on
- [ ] `show vlan brief`: VLAN 10 with Et1/0 on both switches
- [ ] `show spanning-tree vlan 1`: the port in BLK state is the one Cartograph marks as blocking
- [ ] `show inventory`: model and serial match
- [ ] the diff against your lab-001 run lists exactly the new VLAN 10 subnet, the two servers and their links

Experiment: move SRV1's cable from SW1 Et1/0 to SW1 Et1/1 (set Et1/1 to VLAN
10 first), wait for the MAC to be relearned (ping from SRV1), and run again.
`cartograph diff` should report "SRV1 moved from SW1 Et1/0 to SW1 Et1/1".
