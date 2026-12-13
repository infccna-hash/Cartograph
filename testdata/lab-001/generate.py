#!/usr/bin/env python3
"""Generate the SYNTHETIC lab-001 scenario used by Cartograph's tests.

These walk files were NOT recorded from real devices. They are modeled on
what Cisco IOSv / IOSvL2 return in GNS3 (same MIBs, same index layout, same
output format as `snmpbulkwalk -On`), so the parsing and topology code can be
tested without a lab. When the real GNS3 lab runs, record it with
`cartograph discover --record` and add that recording as lab-001-real.

Run from the repository root:  python3 testdata/lab-001/generate.py
"""
import os

HERE = os.path.dirname(os.path.abspath(__file__))
IOSV_DESCR = ("Cisco IOS Software, IOSv Software (VIOS-ADVENTERPRISEK9-M), Version 15.9(3)M6, "
              "RELEASE SOFTWARE (fc1)\nTechnical Support: http://www.cisco.com/techsupport\n"
              "Copyright (c) 1986-2022 by Cisco Systems, Inc.")
L2_DESCR = ("Cisco IOS Software, vios_l2 Software (vios_l2-ADVENTERPRISEK9-M), Experimental Version "
            "15.2(20200924:215240)\nCopyright (c) 1986-2020 by Cisco Systems, Inc.")

# ---------------------------------------------------------------------------
# The lab. Port tuples: (ifIndex, long name, short name, ip/prefix or None, oper)
# ---------------------------------------------------------------------------
def router_ports(node, ips):
    names = [("GigabitEthernet0/0", "Gi0/0"), ("GigabitEthernet0/1", "Gi0/1"),
             ("GigabitEthernet0/2", "Gi0/2"), ("GigabitEthernet0/3", "Gi0/3")]
    ports = []
    for i, (lng, sh) in enumerate(names):
        ip = ips.get(sh)
        ports.append(dict(idx=i + 1, descr=lng, name=sh, ip=ip, type=6, mtu=1500, speed=1000,
                          mac=f"50:00:00:{node:02x}:00:{i:02x}",
                          admin=1 if ip else 2, oper=1 if ip else 2))
    ports.append(dict(idx=5, descr="Null0", name="Nu0", ip=None, type=1, mtu=1500, speed=10000,
                      mac=None, admin=1, oper=1))
    ports.append(dict(idx=6, descr="Loopback0", name="Lo0", ip=ips.get("Lo0"), type=24, mtu=1514,
                      speed=8000, mac=None, admin=1, oper=1))
    return ports


def switch_ports(node, vlan_ip, up):
    ports = []
    names = [f"0/{i}" for i in range(4)] + [f"1/{i}" for i in range(4)]
    for i, n in enumerate(names):
        sh = "Gi" + n
        ports.append(dict(idx=i + 1, descr="GigabitEthernet" + n, name=sh, ip=None, type=6, mtu=1500,
                          speed=1000, mac=f"50:00:00:{node:02x}:00:{i:02x}", admin=1,
                          oper=1 if sh in up else 2))
    ports.append(dict(idx=9, descr="Null0", name="Nu0", ip=None, type=1, mtu=1500, speed=10000,
                      mac=None, admin=1, oper=1))
    ports.append(dict(idx=10, descr="Vlan1", name="Vl1", ip=vlan_ip, type=53, mtu=1500, speed=1000,
                      mac=f"50:00:00:{node:02x}:80:01", admin=1, oper=1))
    return ports


DEVICES = {
    "R1": dict(target="192.168.99.1", node=1, descr=IOSV_DESCR, oid="1.3.6.1.4.1.9.1.1041",
               sysname="R1.lab.local",
               ports=router_ports(1, {"Gi0/0": "10.0.12.1/30", "Gi0/1": "192.168.99.1/24", "Lo0": "1.1.1.1/32"})),
    "R2": dict(target="192.168.99.2", node=2, descr=IOSV_DESCR, oid="1.3.6.1.4.1.9.1.1041",
               sysname="R2.lab.local",
               ports=router_ports(2, {"Gi0/0": "10.0.12.2/30", "Gi0/1": "192.168.99.2/24",
                                      "Gi0/2": "10.0.23.2/24", "Lo0": "2.2.2.2/32"})),
    "SW1": dict(target="192.168.99.11", node=3, descr=L2_DESCR, oid="1.3.6.1.4.1.9.1.1208",
                sysname="SW1.lab.local",
                ports=switch_ports(3, "192.168.99.11/24", {"Gi0/0", "Gi0/1", "Gi0/2", "Gi1/0"})),
    "SW2": dict(target="192.168.99.12", node=4, descr=L2_DESCR, oid="1.3.6.1.4.1.9.1.1208",
                sysname="SW2.lab.local",
                ports=switch_ports(4, "192.168.99.12/24", {"Gi0/0", "Gi0/1", "Gi0/2", "Gi1/0"})),
}

# R3 exists in the lab but its address (10.0.23.3) is outside the scope we
# give Cartograph, so it is only known from R2's neighbor tables.
R3 = dict(sysname="R3.lab.local", mac="50:00:00:05:00:00", ip="10.0.23.3")

# Cables: (device, short port, device, short port)
CABLES = [
    ("R1", "Gi0/0", "R2", "Gi0/0"),
    ("R1", "Gi0/1", "SW1", "Gi0/0"),
    ("R2", "Gi0/1", "SW2", "Gi0/0"),
    ("SW1", "Gi0/1", "SW2", "Gi0/1"),
    ("SW1", "Gi0/2", "SW2", "Gi0/2"),
]

# ARP caches (ipNetToMediaTable): device -> [(ifIndex, ip, mac, type)]
ARP = {
    "R1": [(2, "192.168.99.1", "50:00:00:01:00:01", 4), (2, "192.168.99.11", "50:00:00:03:80:01", 3),
           (2, "192.168.99.12", "50:00:00:04:80:01", 3), (2, "192.168.99.100", "0c:4d:7e:aa:00:64", 3),
           (1, "10.0.12.2", "50:00:00:02:00:00", 3)],
    "R2": [(2, "192.168.99.50", "00:50:79:66:68:00", 3), (3, "10.0.23.3", "50:00:00:05:00:00", 3),
           (1, "10.0.12.1", "50:00:00:01:00:00", 3)],
    "SW1": [(10, "192.168.99.1", "50:00:00:01:00:01", 3), (10, "192.168.99.100", "0c:4d:7e:aa:00:64", 3)],
    "SW2": [(10, "192.168.99.2", "50:00:00:02:00:01", 3), (10, "192.168.99.50", "00:50:79:66:68:00", 3)],
}


def mask(prefix):
    m = (0xFFFFFFFF << (32 - prefix)) & 0xFFFFFFFF
    return ".".join(str((m >> s) & 255) for s in (24, 16, 8, 0))


def hexbytes(mac):
    return " ".join(p.upper() for p in mac.split(":"))


def q(s):
    return '"' + s.replace("\\", "\\\\").replace('"', '\\"') + '"'


def port(dev, short):
    return next(p for p in DEVICES[dev]["ports"] if p["name"] == short)


def mgmt_ip(dev, short):
    """The address a device announces in LLDP/CDP on a port: that port's IP,
    or (switches) the Vlan1 address."""
    p = port(dev, short)
    if p["ip"]:
        return p["ip"].split("/")[0]
    return DEVICES[dev]["target"]


def neighbors(dev):
    out = []
    for a, ap, b, bp in CABLES:
        if a == dev:
            out.append((ap, b, bp))
        elif b == dev:
            out.append((bp, a, ap))
    if dev == "R2":
        out.append(("Gi0/2", "R3", "Gi0/0"))
    return out


def walk(dev, mac_style):
    d = DEVICES[dev]
    L = []
    L.append(f".1.3.6.1.2.1.1.1.0 = STRING: {q(d['descr'])}")
    L.append(f".1.3.6.1.2.1.1.2.0 = OID: .{d['oid']}")
    L.append(f".1.3.6.1.2.1.1.3.0 = Timeticks: (8640000) 1 day, 0:00:00.00")
    L.append(f".1.3.6.1.2.1.1.4.0 = \"\"")
    L.append(f".1.3.6.1.2.1.1.5.0 = STRING: {q(d['sysname'])}")
    L.append(f".1.3.6.1.2.1.1.6.0 = STRING: \"GNS3 lab-001\"")
    ps = d["ports"]
    for p in ps: L.append(f".1.3.6.1.2.1.2.2.1.2.{p['idx']} = STRING: {q(p['descr'])}")
    for p in ps: L.append(f".1.3.6.1.2.1.2.2.1.3.{p['idx']} = INTEGER: {p['type']}")
    for p in ps: L.append(f".1.3.6.1.2.1.2.2.1.4.{p['idx']} = INTEGER: {p['mtu']}")
    for p in ps:
        if p["mac"] is None:
            L.append(f".1.3.6.1.2.1.2.2.1.6.{p['idx']} = \"\"")
        elif mac_style == "hex":
            L.append(f".1.3.6.1.2.1.2.2.1.6.{p['idx']} = Hex-STRING: {hexbytes(p['mac'])} ")
        else:  # net-snmp display-hint style, e.g. 50:0:0:4:0:1
            txt = ":".join(format(int(x, 16), "x") for x in p["mac"].split(":"))
            L.append(f".1.3.6.1.2.1.2.2.1.6.{p['idx']} = STRING: {txt}")
    st = {1: "up(1)", 2: "down(2)"}
    for p in ps: L.append(f".1.3.6.1.2.1.2.2.1.7.{p['idx']} = INTEGER: {st[p['admin']]}")
    for p in ps: L.append(f".1.3.6.1.2.1.2.2.1.8.{p['idx']} = INTEGER: {st[p['oper']]}")
    for p in ps: L.append(f".1.3.6.1.2.1.31.1.1.1.1.{p['idx']} = STRING: {q(p['name'])}")
    for p in ps: L.append(f".1.3.6.1.2.1.31.1.1.1.15.{p['idx']} = Gauge32: {p['speed']}")
    for p in ps:
        alias = ""
        for lp, rd, rp in neighbors(dev):
            if lp == p["name"]:
                alias = f"to {rd} {rp}"
        L.append(f".1.3.6.1.2.1.31.1.1.1.18.{p['idx']} = " + (f"STRING: {q(alias)}" if alias else '""'))
    # ipAddrTable
    addrs = sorted([(p["ip"].split("/")[0], int(p["ip"].split("/")[1]), p["idx"]) for p in ps if p["ip"]],
                   key=lambda a: tuple(int(x) for x in a[0].split(".")))
    for ip, pre, idx in addrs: L.append(f".1.3.6.1.2.1.4.20.1.1.{ip} = IpAddress: {ip}")
    for ip, pre, idx in addrs: L.append(f".1.3.6.1.2.1.4.20.1.2.{ip} = INTEGER: {idx}")
    for ip, pre, idx in addrs: L.append(f".1.3.6.1.2.1.4.20.1.3.{ip} = IpAddress: {mask(pre)}")
    # ipNetToMediaTable
    for idx, ip, mac, t in ARP[dev]: L.append(f".1.3.6.1.2.1.4.22.1.2.{idx}.{ip} = Hex-STRING: {hexbytes(mac)} ")
    for idx, ip, mac, t in ARP[dev]: L.append(f".1.3.6.1.2.1.4.22.1.3.{idx}.{ip} = IpAddress: {ip}")
    for idx, ip, mac, t in ARP[dev]: L.append(f".1.3.6.1.2.1.4.22.1.4.{idx}.{ip} = INTEGER: {t}")

    nbrs = neighbors(dev)
    # CDP cache, index ifIndex.deviceIndex
    for col in (3, 4, 5, 6, 7, 8):
        for n, (lp, rd, rp) in enumerate(nbrs):
            idx = f"{port(dev, lp)['idx']}.{n + 1}"
            if rd == "R3":
                rname, rip, rlong, plat = R3["sysname"], R3["ip"], "GigabitEthernet0/0", "Cisco IOSv"
            else:
                rname = DEVICES[rd]["sysname"]
                rip = mgmt_ip(rd, rp)
                rlong = port(rd, rp)["descr"]
                plat = "Cisco IOSv" if rd.startswith("R") else "Cisco vios_l2"
            o = f".1.3.6.1.4.1.9.9.23.1.2.1.1.{col}.{idx}"
            if col == 3: L.append(f"{o} = INTEGER: ip(1)")
            if col == 4: L.append(f"{o} = Hex-STRING: " + " ".join(f"{int(x):02X}" for x in rip.split(".")) + " ")
            if col == 5: L.append(f"{o} = STRING: {q('Cisco IOS Software, Version 15')}")
            if col == 6: L.append(f"{o} = STRING: {q(rname)}")
            if col == 7: L.append(f"{o} = STRING: {q(rlong)}")
            if col == 8: L.append(f"{o} = STRING: {q(plat)}")
    # LLDP local ports (lldpLocPortNum = ifIndex on IOS)
    phys = [p for p in ps if p["type"] == 6]
    for p in phys: L.append(f".1.0.8802.1.1.2.1.3.7.1.2.{p['idx']} = INTEGER: 5")
    for p in phys: L.append(f".1.0.8802.1.1.2.1.3.7.1.3.{p['idx']} = STRING: {q(p['name'])}")
    for p in phys: L.append(f".1.0.8802.1.1.2.1.3.7.1.4.{p['idx']} = STRING: {q(p['descr'])}")
    # LLDP remote table, index timeMark.localPortNum.remIndex
    rows = []
    for n, (lp, rd, rp) in enumerate(nbrs):
        if rd == "R3":
            rows.append((port(dev, lp)["idx"], n + 1, R3["mac"], "Gi0/0", "GigabitEthernet0/0", R3["sysname"], R3["ip"]))
        else:
            rows.append((port(dev, lp)["idx"], n + 1, port(rd, "Gi0/0")["mac"], rp, port(rd, rp)["descr"],
                         DEVICES[rd]["sysname"], mgmt_ip(rd, rp)))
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


def main():
    os.makedirs(os.path.join(HERE, "snmp"), exist_ok=True)
    for dev, d in DEVICES.items():
        style = "hint" if dev == "SW2" else "hex"  # exercise both MAC formats
        with open(os.path.join(HERE, "snmp", d["target"] + ".walk"), "w") as f:
            f.write(f"# SYNTHETIC walk for {dev} (lab-001), generated by generate.py. Not a real device recording.\n")
            f.write(walk(dev, style))
    with open(os.path.join(HERE, "icmp.txt"), "w") as f:
        f.write("# SYNTHETIC: addresses that answered ICMP echo in lab-001\n")
        for ip in ["10.0.12.1", "10.0.12.2", "192.168.99.1", "192.168.99.2", "192.168.99.11",
                   "192.168.99.12", "192.168.99.50", "192.168.99.100"]:
            f.write(ip + "\n")
    with open(os.path.join(HERE, "arp.txt"), "w") as f:
        f.write("IP address       HW type     Flags       HW address            Mask     Device\n")
        for ip, mac, fl in [("192.168.99.1", "50:00:00:01:00:01", "0x2"),
                            ("192.168.99.2", "50:00:00:02:00:01", "0x2"),
                            ("192.168.99.11", "50:00:00:03:80:01", "0x2"),
                            ("192.168.99.12", "50:00:00:04:80:01", "0x2"),
                            ("192.168.99.50", "00:50:79:66:68:00", "0x2"),
                            ("192.168.99.77", "00:00:00:00:00:00", "0x0")]:
            f.write(f"{ip:<16} 0x1         {fl:<11} {mac:<21} *        ens3\n")


if __name__ == "__main__":
    main()
