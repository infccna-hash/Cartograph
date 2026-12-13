# Continuous monitoring and the central server (Milestone 003)

Milestone 001 and 002 discover the network once. Milestone 003 keeps doing it:

```
   GNS3 lab ◄── SNMP/ICMP ── cartograph collect ──HTTPS──► cartograph-server ──► PostgreSQL
                              (Ubuntu collector)            (any Linux box)
                              runs/   outbox/
```

- **`cartograph collect`** runs discovery every `--interval`, keeps each run in
  `<data>/runs/<run-id>/`, and puts a batch for the server in `<data>/outbox/`.
  It also reads interface counters (bytes, errors, discards) and OSPF neighbor
  states every cycle.
- **Offline first:** the batch is written to disk *before* sending. If the
  server or the network is down, batches wait in the outbox and go out in
  order when it comes back. Nothing is lost on a restart. Resending is safe:
  the server stores each run once.
- **`cartograph-server`** stores runs, facts and events in PostgreSQL and
  answers questions over an HTTP API (and serves the web UI from Milestone 005).
  It can be fully self-hosted; it never calls the internet.

## 1. PostgreSQL (on the server machine)

```bash
sudo apt install postgresql
sudo -u postgres createuser --pwprompt cartograph     # choose a password
sudo -u postgres createdb --owner cartograph cartograph
```

The server creates and upgrades its tables itself at start-up
(`internal/server/migrations/`).

## 2. Secrets

Each collector has its own token; a token can only send data as its own collector.

```bash
openssl rand -hex 24     # collector token: run once per collector
openssl rand -hex 24     # view token: protects the read API and the UI
```

## 3. TLS certificate (self-signed, for the lab)

```bash
openssl req -x509 -newkey rsa:3072 -nodes -days 825 \
  -keyout server.key -out server.crt -subj "/CN=cartograph.lab" \
  -addext "subjectAltName=DNS:cartograph.lab,IP:192.168.99.200"
```

Use the server's real name/IP in `subjectAltName`. Copy `server.crt` to the
collector: it is the CA the collector trusts (`--server-ca`).

## 4. Run the server

```bash
go build -o cartograph-server ./cmd/cartograph-server
export CARTOGRAPH_DB='postgres://cartograph:<password>@localhost/cartograph'
export CARTOGRAPH_TOKENS='lab-collector=<collector token>'
export CARTOGRAPH_VIEW_TOKEN='<view token>'
./cartograph-server --listen 0.0.0.0:8443 --tls-cert server.crt --tls-key server.key
```

For a quick try without PostgreSQL: `--db memory` (data is lost on stop).

## 5. Run the collector

```bash
export CARTOGRAPH_SNMP_COMMUNITY=cartograph-ro
export CARTOGRAPH_COLLECTOR_TOKEN='<collector token>'
sudo -E ./cartograph collect --id lab-collector \
  --scope 192.168.99.0/24 --scope 10.0.12.0/30 \
  --interval 1m --data /var/lib/cartograph \
  --server https://192.168.99.200:8443 --server-ca server.crt
```

Every cycle prints one line: devices, hosts, links (verified+reported+inferred)
and events. `--interval 1m` is good for a lab; 5 minutes is a sane default
for real networks (polling too often loads small devices).

### As a service (systemd)

`/etc/systemd/system/cartograph-collector.service`:

```ini
[Unit]
Description=Cartograph collector
After=network-online.target
Wants=network-online.target

[Service]
EnvironmentFile=/etc/cartograph/collector.env
ExecStart=/usr/local/bin/cartograph collect --id lab-collector --scope 192.168.99.0/24 --scope 10.0.12.0/30 --interval 1m --data /var/lib/cartograph --server https://192.168.99.200:8443 --server-ca /etc/cartograph/server.crt
AmbientCapabilities=CAP_NET_RAW
Restart=always
DynamicUser=yes
StateDirectory=cartograph

[Install]
WantedBy=multi-user.target
```

`/etc/cartograph/collector.env` (mode 600) holds `CARTOGRAPH_SNMP_COMMUNITY`
and `CARTOGRAPH_COLLECTOR_TOKEN`. `CAP_NET_RAW` lets it ping without root.

## 6. Ask the server

```bash
T='<view token>'; S=https://192.168.99.200:8443; C="--cacert server.crt -H Authorization:Bearer\ $T"
curl $C $S/api/v1/collectors
curl $C $S/api/v1/collectors/lab-collector/runs?limit=5
curl $C $S/api/v1/collectors/lab-collector/topology
curl $C "$S/api/v1/facts?subject=192.168.99.1&attribute=if.1.counters&limit=10"   # counter history
curl $C "$S/api/v1/events?since=2026-12-13T00:00:00Z"
```

## Try it without a lab

```bash
CARTOGRAPH_TOKENS=demo=demo-collector-token-123 ./cartograph-server --db memory &
CARTOGRAPH_COLLECTOR_TOKEN=demo-collector-token-123 ./cartograph collect --id demo \
  --scope 192.168.99.0/24 --scope 10.0.12.0/30 \
  --replay testdata/scenarios/link-down/t0 --replay testdata/scenarios/link-down/t1 \
  --cycles 2 --interval 2s --data /tmp/cartograph-demo --server http://127.0.0.1:8080
curl -s http://127.0.0.1:8080/api/v1/collectors/demo/runs
```

## Check offline-first yourself

1. Stop the server. Let the collector run 3 cycles: it logs
   `sync: sent 0, 3 still waiting`, and `ls <data>/outbox` shows 3 files.
2. Start the server again. Within one cycle the collector logs
   `sync: sent 3 batch(es)`, the outbox is empty, and `/runs` lists all of them.

NETWORKING NOTE: this is the same idea as store-and-forward in older
networks and as an SMTP mail queue: accept work locally, deliver it when the
next hop is reachable, and make delivery idempotent so retries are safe.
