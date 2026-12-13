#!/usr/bin/env python3
"""Generate Cartograph's SYNTHETIC test scenarios.

Nothing here was recorded from real devices. The walk files are modeled on
what Cisco IOSv (routers) and IOSvL2 (switches) return over SNMP in GNS3:
same MIBs, same table indexes, same `snmpbulkwalk -On` text format. They let
the tests check Cartograph's logic without a lab. Real recordings of the GNS3
lab go in testdata/lab-001-real/ and are tested the same way.

Run from the repository root:   python3 testdata/gen/labgen.py

Outputs:
  testdata/lab-001/                    the Milestone 001 lab (VLAN 1 only)
  testdata/lab-002/                    lab-001 + VLAN 10 with two Linux servers
  testdata/scenarios/<name>/t0, t1     the same lab at two moments: t0 healthy,
                                       t1 five minutes later, with one failure
"""
import copy
import os
import shutil

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))  # testdata/

IOSV_DESCR = ("Cisco IOS Software, IOSv Software (VIOS-ADVENTERPRISEK9-M), Version 15.9(3)M6, "
              "RELEASE SOFTWARE (fc1)\nTechnical Support: http://www.cisco.com/techsupport\n"
              "Copyright (c) 1986-2022 by Cisco Systems, Inc.")
L2_DESCR = ("Cisco IOS Software, vios_l2 Software (vios_l2-ADVENTERPRISEK9-M), Experimental Version "
            "15.2(20200924:215240)\nCopyright (c) 1986-2020 by Cisco Systems, Inc.")

COLLECTOR_MAC = "0c:4d:7e:aa:00:64"
PC1_MAC = "00:50:79:66:68:00"
SRV1_MAC = "0c:4d:7e:bb:00:0a"
SRV2_MAC = "0c:4d:7e:bb:00:14"


# ---------------------------------------------------------------------------
# Lab model
# ---------------------------------------------------------------------------
def port(idx, descr, short, typ=6, ip=None, mac=None, up=True, admin=True, mtu=1500, speed=1000):
    return dict(idx=idx, descr=descr, name=short, type=typ, ip=ip, mac=mac, oper=up, admin=admin,
                mtu=mtu, speed=speed, mode=None, vlan=None, in_err=0, out_err=0)


def router(node, sysname, ips):
    ps = []
    for i in range(4):
        sh = f"Gi0/{i}"
        ip = ips.get(sh)
        ps.append(port(i + 1, f"GigabitEthernet0/{i}", sh, ip=ip, mac=f"50:00:00:{node:02x}:00:{i:02x}",
                       up=bool(ip), admin=bool(ip)))
    ps.append(port(5, "Null0", "Nu0", typ=1, speed=10000))
    ps.append(port(6, "Loopback0", "Lo0", typ=24, ip=ips.get("Lo0"), mtu=1514, speed=8000))
    return dict(sysname=sysname, descr=IOSV_DESCR, oid="1.3.6.1.4.1.9.1.1041", ports=ps, kind="router",
                model="IOSv", serial=f"9V{node:08d}", sw="15.9(3)M6", ospf=[], arp=[], vlans=[], fdb={}, stp={})


def switch(node, sysname, vlan_ip):
    ps = []
    names = [f"0/{i}" for i in range(4)] + [f"1/{i}" for i in range(4)]
    for i, n in enumerate(names):
        p = port(i + 1, "GigabitEthernet" + n, "Gi" + n, mac=f"50:00:00:{node:02x}:00:{i:02x}", up=False)
        p["mode"], p["vlan"] = "access", 1
        ps.append(p)
    ps.append(port(9, "Null0", "Nu0", typ=1, speed=10000))
    ps.append(port(10, "Vlan1", "Vl1", typ=53, ip=vlan_ip, mac=f"50:00:00:{node:02x}:80:01"))
    return dict(sysname=sysname, descr=L2_DESCR, oid="1.3.6.1.4.1.9.1.1208", ports=ps, kind="switch",
                model="IOSvL2", serial=f"9L{node:08d}", sw="15.2(20200924:215240)", ospf=[], arp=[],
                vlans=[(1, "default")], fdb={}, stp={})


def base_lab():
    lab = dict(
        devices={
            "R1": dict(target="192.168.99.1", node=1, **router(1, "R1.lab.local", {
                "Gi0/0": "10.0.12.1/30", "Gi0/1": "192.168.99.1/24", "Lo0": "1.1.1.1/32"})),
            "R2": dict(target="192.168.99.2", node=2, **router(2, "R2.lab.local", {
                "Gi0/0": "10.0.12.2/30", "Gi0/1": "192.168.99.2/24", "Gi0/2": "10.0.23.2/24", "Lo0": "2.2.2.2/32"})),
            "SW1": dict(target="192.168.99.11", node=3, **switch(3, "SW1.lab.local", "192.168.99.11/24")),
            "SW2": dict(target="192.168.99.12", node=4, **switch(4, "SW2.lab.local", "192.168.99.12/24")),
        },
        # R3 is outside the scope: only known from R2's neighbor tables.
        outside={"R3": dict(sysname="R3.lab.local", mac="50:00:00:05:00:00", ip="10.0.23.3", port="Gi0/0",
                            descr="GigabitEthernet0/0", via=("R2", "Gi0/2"))},
        cables=[("R1", "Gi0/0", "R2", "Gi0/0"), ("R1", "Gi0/1", "SW1", "Gi0/0"),
                ("R2", "Gi0/1", "SW2", "Gi0/0"), ("SW1", "Gi0/1", "SW2", "Gi0/1"),
                ("SW1", "Gi0/2", "SW2", "Gi0/2")],
        hosts={"collector": dict(ip="192.168.99.100", mac=COLLECTOR_MAC, sw="SW1", port="Gi1/0", vlan=1),
               "PC1": dict(ip="192.168.99.50", mac=PC1_MAC, sw="SW2", port="Gi1/0", vlan=1)},
        blocking=[("SW2", "Gi0/2")],  # STP: SW1 is root (lowest MAC), SW2 blocks its second uplink
        ping=["10.0.12.1", "10.0.12.2", "192.168.99.1", "192.168.99.2", "192.168.99.11",
              "192.168.99.12", "192.168.99.50", "192.168.99.100"],
        time=0,          # seconds since t0
        silent=set(),    # devices that do not answer SNMP or ping
        mgmt_vlans=[1],
    )
    d = lab["devices"]
    d["R1"]["ospf"] = [("10.0.12.2", "2.2.2.2", 8), ("192.168.99.2", "2.2.2.2", 8)]
    d["R2"]["ospf"] = [("10.0.12.1", "1.1.1.1", 8), ("10.0.23.3", "3.3.3.3", 8), ("192.168.99.1", "1.1.1.1", 8)]
    return lab


def add_vlan10(lab):
    """lab-002: VLAN 10 'SERVERS' with two Linux servers, routed by R1 (router on a stick)."""
    d = lab["devices"]
    sub = port(7, "GigabitEthernet0/1.10", "Gi0/1.10", typ=135, ip="192.168.10.1/24",
               mac="50:00:00:01:00:01")
    d["R1"]["ports"].append(sub)
    for sw in ("SW1", "SW2"):
        d[sw]["vlans"].append((10, "SERVERS"))
    port_of(lab, "SW1", "Gi0/0")["mode"] = "trunk"  # now carries VLAN 1 untagged + VLAN 10 tagged
    lab["hosts"]["SRV1"] = dict(ip="192.168.10.10", mac=SRV1_MAC, sw="SW1", port="Gi1/1", vlan=10)
    lab["hosts"]["SRV2"] = dict(ip="192.168.10.20", mac=SRV2_MAC, sw="SW2", port="Gi1/1", vlan=10)
    lab["ping"] += ["192.168.10.1", "192.168.10.10", "192.168.10.20"]
    lab["mgmt_vlans"] = [1, 10]


def port_of(lab, dev, short):
    return next(p for p in lab["devices"][dev]["ports"] if p["name"] == short)


def finalize(lab):
    """Derive cable states, trunk modes, ARP and MAC tables from the model."""
    d = lab["devices"]
    for a, ap, b, bp in lab["cables"]:
        pa, pb = port_of(lab, a, ap), port_of(lab, b, bp)
        up = pa["admin"] and pb["admin"] and not lab.get("cut", set()) & {(a, ap), (b, bp)} \
            and a not in lab["silent_dead"] and b not in lab["silent_dead"]
        pa["oper"] = pb["oper"] = bool(up)
        if d[a]["kind"] == "switch" and d[b]["kind"] == "switch":
            pa["mode"] = pb["mode"] = "trunk"
    for h in lab["hosts"].values():
        if h.get("sw"):
            p = port_of(lab, h["sw"], h["port"])
            p["oper"], p["vlan"] = h["sw"] not in lab["silent_dead"] and not h.get("unplugged"), h["vlan"]
    if "R3" in lab["outside"]:
        port_of(lab, "R2", "Gi0/2")["oper"] = True

    # MAC tables: every switch learns each live MAC on the port toward it.
    # The path between switches uses SW1 Gi0/1 <-> SW2 Gi0/1 (Gi0/2 blocked by STP).
    def toward(sw, target_sw, target_port):
        if sw == target_sw:
            return target_port
        return "Gi0/1"
    macs = []  # (mac, vlan, switch, port)
    for h in lab["hosts"].values():
        if h.get("unplugged"):
            continue
        macs.append((h["mac"], h["vlan"], h["sw"], h["port"]))
    macs.append(("50:00:00:01:00:01", 1, "SW1", "Gi0/0"))  # R1 Gi0/1
    macs.append(("50:00:00:02:00:01", 1, "SW2", "Gi0/0"))  # R2 Gi0/1
    macs.append(("50:00:00:03:80:01", 1, "SW1", None))     # SW1 Vlan1 (self on SW1)
    macs.append(("50:00:00:04:80:01", 1, "SW2", None))
    if any(v == 10 for v, _ in d["SW1"]["vlans"]):
        macs.append(("50:00:00:01:00:01", 10, "SW1", "Gi0/0"))  # R1 Gi0/1.10
    for sw in ("SW1", "SW2"):
        if sw in lab["silent_dead"]:
            continue
        fdb = {}
        for mac, vlan, home, hp in macs:
            if home in lab["silent_dead"]:
                continue
            if home == sw and hp is None:
                fdb.setdefault(vlan, []).append((mac, None))  # self entry, status 4
            elif home == sw:
                fdb.setdefault(vlan, []).append((mac, hp))
            else:
                fdb.setdefault(vlan, []).append((mac, toward(sw, home, hp)))
        d[sw]["fdb"] = fdb
        d[sw]["stp"] = {v: {p["name"]: ("blocking" if (sw, p["name"]) in lab["blocking"] else "forwarding")
                            for p in d[sw]["ports"] if p["type"] == 6 and p["oper"]}
                        for v, _ in d[sw]["vlans"]}

    # ARP caches.
    def arp(dev, ifname, ip, mac, typ=3):
        d[dev]["arp"].append((port_of(lab, dev, ifname)["idx"], ip, mac, typ))
    for dev in d.values():
        dev["arp"] = []
    arp("R1", "Gi0/1", "192.168.99.1", "50:00:00:01:00:01", 4)
    arp("R1", "Gi0/1", "192.168.99.11", "50:00:00:03:80:01")
    arp("R1", "Gi0/1", "192.168.99.12", "50:00:00:04:80:01")
    arp("R1", "Gi0/1", "192.168.99.100", COLLECTOR_MAC)
    arp("R1", "Gi0/0", "10.0.12.2", "50:00:00:02:00:00")
    arp("R2", "Gi0/1", "192.168.99.50", PC1_MAC)
    arp("R2", "Gi0/2", "10.0.23.3", "50:00:00:05:00:00")
    arp("R2", "Gi0/0", "10.0.12.1", "50:00:00:01:00:00")
    arp("SW1", "Vl1", "192.168.99.1", "50:00:00:01:00:01")
    arp("SW1", "Vl1", "192.168.99.100", COLLECTOR_MAC)
    arp("SW2", "Vl1", "192.168.99.2", "50:00:00:02:00:01")
    arp("SW2", "Vl1", "192.168.99.50", PC1_MAC)
    if "SRV1" in lab["hosts"]:
        arp("R1", "Gi0/1.10", "192.168.10.10", SRV1_MAC)
        arp("R1", "Gi0/1.10", "192.168.10.20", SRV2_MAC)


# ---------------------------------------------------------------------------
# Walk file writer
# ---------------------------------------------------------------------------
def mask(prefix):
    m = (0xFFFFFFFF << (32 - prefix)) & 0xFFFFFFFF
    return ".".join(str((m >> s) & 255) for s in (24, 16, 8, 0))


def hexbytes(mac):
    return " ".join(p.upper() for p in mac.split(":"))


def q(s):
    return '"' + s.replace("\\", "\\\\").replace('"', '\\"') + '"'


def mgmt_ip(lab, dev, short):
    p = port_of(lab, dev, short)
    return p["ip"].split("/")[0] if p["ip"] else lab["devices"][dev]["target"]


def neighbors(lab, dev):
    """LLDP/CDP neighbors a device currently hears: only over cables that are up,
    and only from devices that are alive."""
    out = []
    for a, ap, b, bp in lab["cables"]:
        if not port_of(lab, a, ap)["oper"]:
            continue
        if a == dev and b not in lab["silent_dead"] and b not in lab.get("no_ldp", set()):
            out.append((ap, b, bp))
        elif b == dev and a not in lab["silent_dead"] and a not in lab.get("no_ldp", set()):
            out.append((bp, a, ap))
    for name, o in lab["outside"].items():
        if o["via"][0] == dev:
            out.append((o["via"][1], name, o["port"]))
    return out


def counters(p, t):
    """Interface counters grow with time (bytes) and errors stay put unless a
    scenario raises them."""
    rate = 125_000 if p["oper"] else 0  # about 1 Mbit/s on every live port
    base = p["idx"] * 10_000_000
    return base + rate * t, base // 2 + rate // 2 * t


def walk(lab, dev):
    d = lab["devices"][dev]
    t = lab["time"]
    L = []
    L.append(f".1.3.6.1.2.1.1.1.0 = STRING: {q(d['descr'])}")
    L.append(f".1.3.6.1.2.1.1.2.0 = OID: .{d['oid']}")
    ticks = 8_640_000 + t * 100
    L.append(f".1.3.6.1.2.1.1.3.0 = Timeticks: ({ticks}) {ticks // 8_640_000} day, 0:00:00.00")
    L.append('.1.3.6.1.2.1.1.4.0 = ""')
    L.append(f".1.3.6.1.2.1.1.5.0 = STRING: {q(d['sysname'])}")
    L.append('.1.3.6.1.2.1.1.6.0 = STRING: "GNS3 lab"')
    ps = sorted(d["ports"], key=lambda p: p["idx"])
    for p in ps: L.append(f".1.3.6.1.2.1.2.2.1.2.{p['idx']} = STRING: {q(p['descr'])}")
    for p in ps: L.append(f".1.3.6.1.2.1.2.2.1.3.{p['idx']} = INTEGER: {p['type']}")
    for p in ps: L.append(f".1.3.6.1.2.1.2.2.1.4.{p['idx']} = INTEGER: {p['mtu']}")
    for p in ps:
        if p["mac"] is None:
            L.append(f'.1.3.6.1.2.1.2.2.1.6.{p["idx"]} = ""')
        elif dev != "SW2":
            L.append(f".1.3.6.1.2.1.2.2.1.6.{p['idx']} = Hex-STRING: {hexbytes(p['mac'])} ")
        else:  # net-snmp display-hint style (50:0:0:4:0:1): the parser must accept both
            txt = ":".join(format(int(x, 16), "x") for x in p["mac"].split(":"))
            L.append(f".1.3.6.1.2.1.2.2.1.6.{p['idx']} = STRING: {txt}")
    st = {True: "up(1)", False: "down(2)"}
    for p in ps: L.append(f".1.3.6.1.2.1.2.2.1.7.{p['idx']} = INTEGER: {st[p['admin']]}")
    for p in ps: L.append(f".1.3.6.1.2.1.2.2.1.8.{p['idx']} = INTEGER: {st[bool(p['oper'] and p['admin'])]}")
    for p in ps: L.append(f".1.3.6.1.2.1.2.2.1.13.{p['idx']} = Counter32: 0")
    for p in ps: L.append(f".1.3.6.1.2.1.2.2.1.14.{p['idx']} = Counter32: {p['in_err']}")
    for p in ps: L.append(f".1.3.6.1.2.1.2.2.1.19.{p['idx']} = Counter32: 0")
    for p in ps: L.append(f".1.3.6.1.2.1.2.2.1.20.{p['idx']} = Counter32: {p['out_err']}")
    for p in ps: L.append(f".1.3.6.1.2.1.31.1.1.1.1.{p['idx']} = STRING: {q(p['name'])}")
    for p in ps: L.append(f".1.3.6.1.2.1.31.1.1.1.6.{p['idx']} = Counter64: {counters(p, t)[0]}")
    for p in ps: L.append(f".1.3.6.1.2.1.31.1.1.1.10.{p['idx']} = Counter64: {counters(p, t)[1]}")
    for p in ps: L.append(f".1.3.6.1.2.1.31.1.1.1.15.{p['idx']} = Gauge32: {p['speed']}")
    for p in ps:
        alias = ""
        for a, ap, b, bp in lab["cables"]:
            if (a, ap) == (dev, p["name"]):
                alias = f"to {b} {bp}"
            if (b, bp) == (dev, p["name"]):
                alias = f"to {a} {ap}"
        L.append(f".1.3.6.1.2.1.31.1.1.1.18.{p['idx']} = " + (f"STRING: {q(alias)}" if alias else '""'))
    # ipAddrTable
    addrs = sorted([(p["ip"].split("/")[0], int(p["ip"].split("/")[1]), p["idx"]) for p in ps if p["ip"]],
                   key=lambda a: tuple(int(x) for x in a[0].split(".")))
    for ip, pre, idx in addrs: L.append(f".1.3.6.1.2.1.4.20.1.1.{ip} = IpAddress: {ip}")
    for ip, pre, idx in addrs: L.append(f".1.3.6.1.2.1.4.20.1.2.{ip} = INTEGER: {idx}")
    for ip, pre, idx in addrs: L.append(f".1.3.6.1.2.1.4.20.1.3.{ip} = IpAddress: {mask(pre)}")
    # ipNetToMediaTable
    for idx, ip, mac, ty in d["arp"]: L.append(f".1.3.6.1.2.1.4.22.1.2.{idx}.{ip} = Hex-STRING: {hexbytes(mac)} ")
    for idx, ip, mac, ty in d["arp"]: L.append(f".1.3.6.1.2.1.4.22.1.3.{idx}.{ip} = IpAddress: {ip}")
    for idx, ip, mac, ty in d["arp"]: L.append(f".1.3.6.1.2.1.4.22.1.4.{idx}.{ip} = INTEGER: {ty}")
    # OSPF-MIB ospfNbrTable, index = neighbor IP . 0
    for col in (1, 3, 6):
        for ip, rid, state in d["ospf"]:
            o = f".1.3.6.1.2.1.14.10.1.{col}.{ip}.0"
            L.append(f"{o} = IpAddress: {ip}" if col == 1 else
                     f"{o} = IpAddress: {rid}" if col == 3 else f"{o} = INTEGER: {state}")
    # ENTITY-MIB: chassis row 1
    L.append(f".1.3.6.1.2.1.47.1.1.1.1.2.1 = STRING: {q('Cisco ' + d['model'] + ' chassis')}")
    L.append(".1.3.6.1.2.1.47.1.1.1.1.5.1 = INTEGER: 3")
    L.append(f".1.3.6.1.2.1.47.1.1.1.1.10.1 = STRING: {q(d['sw'])}")
    L.append(f".1.3.6.1.2.1.47.1.1.1.1.11.1 = STRING: {q(d['serial'])}")
    L.append(f".1.3.6.1.2.1.47.1.1.1.1.13.1 = STRING: {q(d['model'])}")

    nbrs = neighbors(lab, dev)
    # CDP cache, index ifIndex.deviceIndex
    for col in (3, 4, 6, 7, 8):
        for n, (lp, rd, rp) in enumerate(nbrs):
            idx = f"{port_of(lab, dev, lp)['idx']}.{n + 1}"
            if rd in lab["outside"]:
                o_ = lab["outside"][rd]
                rname, rip, rlong, plat = o_["sysname"], o_["ip"], o_["descr"], "Cisco IOSv"
            else:
                rname, rip = lab["devices"][rd]["sysname"], mgmt_ip(lab, rd, rp)
                rlong = port_of(lab, rd, rp)["descr"]
                plat = "Cisco IOSv" if lab["devices"][rd]["kind"] == "router" else "Cisco vios_l2"
            o = f".1.3.6.1.4.1.9.9.23.1.2.1.1.{col}.{idx}"
            if col == 3: L.append(f"{o} = INTEGER: ip(1)")
            if col == 4: L.append(f"{o} = Hex-STRING: " + " ".join(f"{int(x):02X}" for x in rip.split(".")) + " ")
            if col == 6: L.append(f"{o} = STRING: {q(rname)}")
            if col == 7: L.append(f"{o} = STRING: {q(rlong)}")
            if col == 8: L.append(f"{o} = STRING: {q(plat)}")
    if d["kind"] == "switch":
        # Cisco VTP VLAN table and per-port VLAN membership.
        for v, name in d["vlans"]: L.append(f".1.3.6.1.4.1.9.9.46.1.3.1.1.2.1.{v} = INTEGER: 1")
        for v in (1002, 1003, 1004, 1005): L.append(f".1.3.6.1.4.1.9.9.46.1.3.1.1.2.1.{v} = INTEGER: 1")
        for v, name in d["vlans"]: L.append(f".1.3.6.1.4.1.9.9.46.1.3.1.1.4.1.{v} = STRING: {q(name)}")
        for p in ps:
            if p["type"] == 6 and p["mode"] == "trunk":
                L.append(f".1.3.6.1.4.1.9.9.46.1.6.1.1.14.{p['idx']} = INTEGER: 1")
            elif p["type"] == 6:
                L.append(f".1.3.6.1.4.1.9.9.46.1.6.1.1.14.{p['idx']} = INTEGER: 2")
        for p in ps:
            if p["type"] == 6 and p["mode"] != "trunk":
                L.append(f".1.3.6.1.4.1.9.9.68.1.2.2.1.2.{p['idx']} = INTEGER: {p['vlan']}")
    # LLDP local ports (lldpLocPortNum = ifIndex on IOS)
    phys = [p for p in ps if p["type"] == 6]
    for p in phys: L.append(f".1.0.8802.1.1.2.1.3.7.1.2.{p['idx']} = INTEGER: 5")
    for p in phys: L.append(f".1.0.8802.1.1.2.1.3.7.1.3.{p['idx']} = STRING: {q(p['name'])}")
    for p in phys: L.append(f".1.0.8802.1.1.2.1.3.7.1.4.{p['idx']} = STRING: {q(p['descr'])}")
    rows = []
    for n, (lp, rd, rp) in enumerate(nbrs):
        if rd in lab["outside"]:
            o_ = lab["outside"][rd]
            rows.append((port_of(lab, dev, lp)["idx"], n + 1, o_["mac"], o_["port"], o_["descr"], o_["sysname"], o_["ip"]))
        else:
            rows.append((port_of(lab, dev, lp)["idx"], n + 1, port_of(lab, rd, "Gi0/0")["mac"], rp,
                         port_of(lab, rd, rp)["descr"], lab["devices"][rd]["sysname"], mgmt_ip(lab, rd, rp)))
    for col in (4, 5, 6, 7, 8, 9, 10):
        for lpn, ri, cmac, rpid, rpdesc, rname, rip in rows:
            o = f".1.0.8802.1.1.2.1.4.1.1.{col}.0.{lpn}.{ri}"
            if col == 4: L.append(f"{o} = INTEGER: 4")
            if col == 5: L.append(f"{o} = Hex-STRING: {hexbytes(cmac)} ")
            if col == 6: L.append(f"{o} = INTEGER: 5")
            if col == 7: L.append(f"{o} = STRING: {q(rpid)}")
            if col == 8: L.append(f"{o} = STRING: {q(rpdesc)}")
            if col == 9: L.append(f"{o} = STRING: {q(rname)}")
            if col == 10: L.append(f"{o} = STRING: {q('Cisco IOS Software, Version 15')}")
    for lpn, ri, cmac, rpid, rpdesc, rname, rip in rows:
        L.append(f".1.0.8802.1.1.2.1.4.2.1.3.0.{lpn}.{ri}.1.4.{rip} = INTEGER: 2")
    return "\n".join(L) + "\n"


def vlan_walk(lab, dev, vlan):
    """The per-VLAN BRIDGE-MIB view (community@vlan): bridge ports, MAC table, STP."""
    d = lab["devices"][dev]
    phys = [p for p in d["ports"] if p["type"] == 6 and (p["mode"] == "trunk" or p["vlan"] == vlan)]
    by_name = {p["name"]: p for p in d["ports"]}
    L = []
    for p in phys: L.append(f".1.3.6.1.2.1.17.1.4.1.2.{p['idx']} = INTEGER: {p['idx']}")
    for p in phys:
        if p["name"] in d["stp"].get(vlan, {}):
            state = {"blocking": 2, "forwarding": 5}[d["stp"][vlan][p["name"]]]
            L.append(f".1.3.6.1.2.1.17.2.15.1.3.{p['idx']} = INTEGER: {state}")
    entries = sorted(d["fdb"].get(vlan, []))
    for mac, pn in entries:
        idx = ".".join(str(int(x, 16)) for x in mac.split(":"))
        L.append(f".1.3.6.1.2.1.17.4.3.1.1.{idx} = Hex-STRING: {hexbytes(mac)} ")
    for mac, pn in entries:
        idx = ".".join(str(int(x, 16)) for x in mac.split(":"))
        L.append(f".1.3.6.1.2.1.17.4.3.1.2.{idx} = INTEGER: {by_name[pn]['idx'] if pn else 0}")
    for mac, pn in entries:
        idx = ".".join(str(int(x, 16)) for x in mac.split(":"))
        L.append(f".1.3.6.1.2.1.17.4.3.1.3.{idx} = INTEGER: {3 if pn else 4}")
    return "\n".join(L) + "\n"


def write_lab(lab, out, note):
    lab.setdefault("silent_dead", set())
    finalize(lab)
    if os.path.isdir(os.path.join(out, "snmp")):
        shutil.rmtree(os.path.join(out, "snmp"))
    os.makedirs(os.path.join(out, "snmp"))
    for name, d in lab["devices"].items():
        if name in lab["silent_dead"] or name in lab.get("snmp_off", set()):
            continue
        with open(os.path.join(out, "snmp", d["target"] + ".walk"), "w") as f:
            f.write(f"# SYNTHETIC walk for {name} ({note}), generated by testdata/gen/labgen.py. Not a real recording.\n")
            f.write(walk(lab, name))
        if d["kind"] == "switch":
            for v, _ in d["vlans"]:
                with open(os.path.join(out, "snmp", f"{d['target']}@{v}.walk"), "w") as f:
                    f.write(f"# SYNTHETIC per-VLAN {v} bridge data for {name} ({note}).\n")
                    f.write(vlan_walk(lab, name, v))
    dead_ips = set()
    for name in lab["silent_dead"]:
        for p in lab["devices"][name]["ports"]:
            if p["ip"]:
                dead_ips.add(p["ip"].split("/")[0])
    for h in lab["hosts"].values():
        if h.get("unplugged") or (h.get("sw") in lab["silent_dead"]):
            dead_ips.add(h["ip"])
    with open(os.path.join(out, "icmp.txt"), "w") as f:
        f.write(f"# SYNTHETIC: addresses that answered ICMP echo ({note})\n")
        for ip in lab["ping"]:
            if ip not in dead_ips:
                f.write(ip + "\n")
    with open(os.path.join(out, "collector.txt"), "w") as f:
        f.write("# SYNTHETIC: the collector's own addresses\n192.168.99.100\n")
    with open(os.path.join(out, "arp.txt"), "w") as f:
        f.write("IP address       HW type     Flags       HW address            Mask     Device\n")
        rows = [("192.168.99.1", "50:00:00:01:00:01"), ("192.168.99.2", "50:00:00:02:00:01"),
                ("192.168.99.11", "50:00:00:03:80:01"), ("192.168.99.12", "50:00:00:04:80:01"),
                ("192.168.99.50", PC1_MAC)]
        for ip, mac in rows:
            ok = ip not in dead_ips
            f.write(f"{ip:<16} 0x1         {'0x2' if ok else '0x0':<11} {mac if ok else '00:00:00:00:00:00':<21} *        ens3\n")
        f.write(f"{'192.168.99.77':<16} 0x1         {'0x0':<11} {'00:00:00:00:00:00':<21} *        ens3\n")


# ---------------------------------------------------------------------------
# Failure scenarios (Milestone 004). Each takes the lab at t1 and breaks one thing.
# ---------------------------------------------------------------------------
def sc_healthy(lab):
    """Nothing changes except time: no event may be raised."""


def sc_link_down(lab):
    """The cable between R1 Gi0/0 and R2 Gi0/0 is cut (GNS3: delete the link)."""
    lab["cut"] = {("R1", "Gi0/0"), ("R2", "Gi0/0")}
    d = lab["devices"]
    d["R1"]["ospf"] = [n for n in d["R1"]["ospf"] if n[0] != "10.0.12.2"]
    d["R2"]["ospf"] = [n for n in d["R2"]["ospf"] if n[0] != "10.0.12.1"]


def sc_admin_shutdown(lab):
    """Someone typed 'shutdown' on R2 Gi0/0."""
    port_of(lab, "R2", "Gi0/0")["admin"] = False
    d = lab["devices"]
    d["R1"]["ospf"] = [n for n in d["R1"]["ospf"] if n[0] != "10.0.12.2"]
    d["R2"]["ospf"] = [n for n in d["R2"]["ospf"] if n[0] != "10.0.12.1"]


def sc_ospf_mtu(lab):
    """R2 Gi0/0 MTU changed to 1400: the link stays up but OSPF sticks in EXSTART."""
    port_of(lab, "R2", "Gi0/0")["mtu"] = 1400
    d = lab["devices"]
    d["R1"]["ospf"] = [(ip, rid, 5 if ip == "10.0.12.2" else s) for ip, rid, s in d["R1"]["ospf"]]
    d["R2"]["ospf"] = [(ip, rid, 5 if ip == "10.0.12.1" else s) for ip, rid, s in d["R2"]["ospf"]]


def sc_subnet_mismatch(lab):
    """R2 Gi0/0 readdressed to 10.0.12.6/30: a different subnet from R1's end."""
    port_of(lab, "R2", "Gi0/0")["ip"] = "10.0.12.6/30"
    d = lab["devices"]
    d["R1"]["ospf"] = [n for n in d["R1"]["ospf"] if n[0] != "10.0.12.2"]
    d["R2"]["ospf"] = [n for n in d["R2"]["ospf"] if n[0] != "10.0.12.1"]
    lab["ping"].remove("10.0.12.2")


def sc_errors(lab):
    """A bad cable on SW2 Gi1/0 (PC1): input errors climb fast."""
    port_of(lab, "SW2", "Gi1/0")["in_err"] = 4200


def sc_switch_down(lab):
    """SW2 loses power: no SNMP, no ping, its neighbors lose it, PC1 is cut off."""
    lab["silent_dead"] = {"SW2"}
    d = lab["devices"]
    # R1 and R2 also lose their OSPF adjacency across the management LAN.
    d["R1"]["ospf"] = [n for n in d["R1"]["ospf"] if n[0] != "192.168.99.2"]
    d["R2"]["ospf"] = [n for n in d["R2"]["ospf"] if n[0] != "192.168.99.1"]


SCENARIOS = {
    "healthy": sc_healthy, "link-down": sc_link_down, "admin-shutdown": sc_admin_shutdown,
    "ospf-mtu-mismatch": sc_ospf_mtu, "subnet-mismatch": sc_subnet_mismatch,
    "interface-errors": sc_errors, "switch-down": sc_switch_down,
}


def main():
    write_lab(base_lab(), os.path.join(ROOT, "lab-001"), "lab-001")
    l2 = base_lab()
    add_vlan10(l2)
    write_lab(l2, os.path.join(ROOT, "lab-002"), "lab-002")
    for name, fn in SCENARIOS.items():
        base = os.path.join(ROOT, "scenarios", name)
        write_lab(base_lab(), os.path.join(base, "t0"), f"scenario {name}, t0 healthy")
        lab = base_lab()
        lab["time"] = 300
        fn(lab)
        write_lab(lab, os.path.join(base, "t1"), f"scenario {name}, t1 +300 s")


if __name__ == "__main__":
    main()
