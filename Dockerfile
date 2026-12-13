# Cartograph container images. Two targets, built from the same source:
#
#   docker build --target server    -t cartograph-server .
#   docker build --target collector -t cartograph-collector .
#
# docker-compose.yml builds both; see docs/install.md.

# --- 1. the web UI (React + TypeScript) -----------------------------------
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# --- 2. the Go programs ----------------------------------------------------
FROM golang:1.24-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Use the UI built in stage 1, not whatever web/dist was committed.
COPY --from=web /src/web/dist ./web/dist
RUN go build -trimpath -ldflags="-s -w" -o /out/cartograph ./cmd/cartograph \
 && go build -trimpath -ldflags="-s -w" -o /out/cartograph-server ./cmd/cartograph-server \
 && go build -trimpath -ldflags="-s -w" -o /out/netprobe ./cmd/netprobe

# --- 3a. central server ------------------------------------------------------
# distroless: no shell, no package manager, runs as an unprivileged user.
FROM gcr.io/distroless/static-debian12:nonroot AS server
COPY --from=build /out/cartograph-server /cartograph-server
EXPOSE 8080
ENTRYPOINT ["/cartograph-server", "--listen", "0.0.0.0:8080"]

# --- 3b. collector -----------------------------------------------------------
# Runs as root INSIDE the container only to open ICMP sockets; compose drops
# every capability except NET_RAW. Use host networking so it sees the lab
# networks and the host's ARP cache (/proc/net/arp).
FROM gcr.io/distroless/static-debian12 AS collector
COPY --from=build /out/cartograph /cartograph
COPY --from=build /out/netprobe /netprobe
VOLUME /data
ENTRYPOINT ["/cartograph", "collect", "--data", "/data"]
