# Network Probe v0.1

A small Go CLI for Ubuntu Linux that reports, as JSON:

- every network interface: name, index, admin state, operational state, MAC, MTU
- every IPv4 address with prefix length, netmask, network and broadcast address
- the default gateway(s), read from `/proc/net/route`

Every value is a **fact** with a `status` (`known` / `unknown`), a `source` (the API or file it came from) and an `observed_at` timestamp. If something cannot be observed, the probe says `unknown` with a `note`. It never guesses. Standard library only, no root needed.

## Layout

Paths are from the root of the Cartograph repo.

```
go.mod                          module github.com/infccna-hash/Cartograph
cmd/netprobe/main.go            CLI: builds the report, prints JSON, never crashes
internal/probe/fact.go          the Fact type (value + status + source + timestamp)
internal/probe/interfaces.go    interfaces, admin/oper state, MAC, IPv4 + subnet math
internal/probe/route.go         /proc/net/route parser, default gateway
internal/probe/route_test.go    unit tests for the parser (fake input, same result anywhere)
docs/probe/sample-output.json   real output from a test VM
docs/learning/day-001.md        journal for Day 1
```

Why this layout: `cmd/<name>/` holds one folder per program (Cartograph will have more, such as collectors and a server). `internal/` holds packages only this repo may import; Go enforces that.

## Build and run on Ubuntu

```bash
sudo apt install golang-go      # or install Go 1.21+ from go.dev/dl
git clone https://github.com/infccna-hash/Cartograph.git
cd Cartograph
go test ./...                   # run the unit tests
go build -o netprobe ./cmd/netprobe
./netprobe                      # pretty JSON on stdout
./netprobe | jq '.default_gateway'          # optional: sudo apt install jq
./netprobe | jq '.interfaces[] | {name, ip: .ipv4.value[]?.cidr}'
```

You can also run it without building a file: `go run ./cmd/netprobe`.

## Check the probe against the OS (do this, it is the point)

Never trust a tool you have not verified. Compare each field with the Linux command that shows the same thing:

| Probe field | Linux command |
|---|---|
| interfaces, MAC, MTU, admin state | `ip -br link` |
| IPv4 + prefix | `ip -br addr` |
| oper_state | `cat /sys/class/net/<name>/operstate` |
| default gateway | `ip route show default` and `cat /proc/net/route` |

Then change the world and watch the probe change:

1. `sudo ip link set <iface> down` then run the probe: admin and oper state go `down`. Bring it back with `up`.
2. Unplug the cable / disconnect the NIC in GNS3 or VirtualBox: admin stays `up`, oper goes `down` (or `lowerlayerdown`). That is the difference between the two states.
3. `sudo ip route del default` (on a lab VM!): `default_gateway` becomes an empty list with a note. Restore with `sudo ip route add default via <gw>` or `sudo netplan apply`.

## What to study (one 2h session)

1. **`internal/probe/fact.go` (10 min).** Why every value carries source + time, and why `unknown` is better than a guess. This is the constitution in code.
2. **`internal/probe/interfaces.go`, admin vs oper state (20 min).** `IFF_UP` = "someone turned it on" (Cisco `no shutdown`). `operstate` = "the link actually works" (Cisco "line protocol is up"). Find the matching rows in `show ip interface brief` on a router in GNS3.
3. **`describeIPv4` (30 min).** Do the math by hand for `192.168.10.77/26`: mask, network (AND), broadcast (OR with inverted mask). Then edit the test file or add a test to check your answer.
4. **`internal/probe/route.go` (30 min).** Open `/proc/net/route`, decode the gateway hex by hand (reverse the 4 bytes: `0101A8C0` → `C0.A8.01.01` → 192.168.1.1). Understand why the default route is `0.0.0.0/0` and why the lowest metric wins.
5. **Connect it to ARP (20 min).** Ping something outside your subnet, then `ip neigh`: you will see the **gateway's** MAC, not the remote host's. That is Day 1's ARP lesson meeting the routing table.
6. **Journal (10 min).** Fill in `docs/learning/day-001.md`.

## Known limits of v0.1 (on purpose)

- IPv4 only. IPv6 is ignored, not reported as missing.
- Linux only. On other OSes the `/sys` and `/proc` facts come back `unknown`.
- `/proc/net/route` hex decoding assumes a little-endian CPU (every normal x86/ARM Ubuntu box).
- One snapshot per run, no history, no remote hosts. Those come in later milestones.

## Ideas for v0.2

Read the ARP table from `/proc/net/arp` (IP → MAC → interface), add link speed from `/sys/class/net/<if>/speed`, and add a `--compact` flag.
