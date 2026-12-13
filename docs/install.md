# Install, upgrade and back up Cartograph (Milestone 006)

Two ways to run it. Both are self-hosted: nothing calls the internet.

| | Docker Compose | Plain binaries + systemd |
|---|---|---|
| Best for | a server you want running in 5 minutes | the collector VM in a lab; learning how each piece works |
| Needs | Docker Engine with the compose plugin | Go 1.21+ to build, PostgreSQL 14+ |
| Guide | below | [monitoring.md](monitoring.md) |

Cartograph is read-only on the network: it sends ICMP echo and SNMP GET/GETBULK
to the addresses in `--scope`, and nothing else.

## Docker Compose (Ubuntu 22.04 or 24.04)

```bash
# 1. Docker (skip if installed): https://docs.docker.com/engine/install/ubuntu/
sudo apt-get install -y docker.io docker-compose-v2     # or Docker's own packages
sudo usermod -aG docker "$USER" && newgrp docker

# 2. Cartograph
git clone https://github.com/infccna-hash/Cartograph.git && cd Cartograph
git checkout v0.1.0            # a release tag, once one exists; or stay on main
cp .env.example .env
nano .env                      # change EVERY secret: openssl rand -hex 24
docker compose up -d --build
docker compose ps              # db healthy, server and collector running
docker compose logs -f collector
```

Open http://127.0.0.1:8080 on that machine. If you set
`CARTOGRAPH_VIEW_TOKEN`, the page asks for it once.

What runs:

| Service | Image | Notes |
|---|---|---|
| `db` | postgres:16-alpine | data in the `db` volume |
| `server` | built from `Dockerfile`, target `server` | distroless, unprivileged, published on **127.0.0.1:8080 only** |
| `collector` | target `collector` | host networking (to see the lab and the host's ARP cache), every capability dropped except `NET_RAW` (ping) |

Set the networks to discover with `CARTOGRAPH_SCOPE_FLAGS` in `.env`, then
`docker compose up -d` again. For SNMPv3, add the flags from
[gns3-lab-002.md](lab/gns3-lab-002.md) to the collector's `command` in
`docker-compose.yml` and the passwords to `.env`.

### Reaching the UI from another machine

The server is bound to localhost on purpose. To open it to the lab network:
set `CARTOGRAPH_VIEW_TOKEN`, change the port to `"8080:8080"`, and add TLS:
either `--tls-cert/--tls-key` on the server (see monitoring.md, section 3), or
a reverse proxy such as Caddy or nginx in front. Do not expose the API
without a view token: the topology is a map of your network.

### Collector on a different machine than the server

Usually the collector sits in the lab and the server elsewhere. On the lab
machine, run only the collector, pointing at the server:

```bash
docker compose up -d --build collector    # after editing --server in docker-compose.yml
```

or use the plain binary with systemd (monitoring.md, section 5). The
collector keeps working when the server is unreachable and sends the backlog
later (offline-first, see monitoring.md).

## Upgrade

```bash
cd Cartograph
docker compose exec -T db pg_dump -U cartograph -Fc cartograph > backup-$(date +%F).dump   # always back up first
git fetch --tags && git checkout v0.X.Y        # the new release
docker compose up -d --build
docker compose logs server | head              # "applied migration ..." if the schema changed
```

The server applies new database migrations itself at start-up
(`internal/server/migrations/`), in order, once each. Collectors and server
of different versions can talk as long as the batch format (`api.Version`,
currently 1) is the same; the server rejects other versions with a clear
error instead of storing something it does not understand.

Roll back: `git checkout` the previous tag, restore the backup taken before
the upgrade (below), `docker compose up -d --build`.

## Back up and restore

Everything that matters is in PostgreSQL. The collector's `/data` volume is a
cache plus the outbox of runs not yet sent.

```bash
# back up (safe while running)
docker compose exec -T db pg_dump -U cartograph -Fc cartograph > cartograph-$(date +%F).dump

# restore into the running database (stop the server so nothing writes meanwhile)
docker compose stop server
docker compose exec -T db pg_restore -U cartograph -d cartograph --clean --if-exists < cartograph-2026-12-13.dump
docker compose start server
```

Both commands were tested on PostgreSQL 16. Keep backups off the machine, and
test a restore once: a backup you have never restored is a hope, not a backup.

A daily backup with cron (`crontab -e`):

```
15 3 * * * cd /home/you/Cartograph && docker compose exec -T db pg_dump -U cartograph -Fc cartograph > /backups/cartograph-$(date +\%F).dump
```

## Uninstall

```bash
docker compose down        # stops, keeps the data volumes
docker compose down -v     # also deletes the database and collector data
```
