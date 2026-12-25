# LAN Pilot

LAN Pilot is a lightweight LAN control plane and observability daemon for Linux routers and gateways. It manages DHCP reservations and DNS (`dnsmasq`), populates configurable `nftables` sets from a device inventory, supports time-boxed pause/allow overrides and schedules, keeps dynamic DNS in sync, provides Wake-on-LAN, and monitors traffic, connections, Tailscale, system health, and internet reachability — all from a single binary with an embedded web dashboard.

See [ARCHITECTURE.md](ARCHITECTURE.md) for design boundaries (what `lanpilot` owns vs. delegates to NixOS/`nftables`/AdGuard Home) and the `devices.yaml` schema.

## Features

- **Device inventory & DHCP leases**: ARP table polling joined with active `dnsmasq` leases, new/unknown device surfacing, and one-click promotion to static reservations
- **Configurable `nftables` sets**: Generic tag/device → `nftables` set mappings defined in `devices.yaml`, deduplicated and applied atomically with dry-run validation (`nft -c -f`)
- **Runtime overrides & schedules**: Temporary *Pause Internet* / *Allow Internet* overrides and recurring time-window schedules stored in SQLite (no churn in `devices.yaml`)
- **DNS management**: Static and wildcard (`address=`) DNS records rendered into `dnsmasq` with `--test` validation and reload status reporting
- **Traffic & connection visibility**: eBPF TC ingress/egress counters (`BPF_MAP_TYPE_LRU_HASH`, 16,384 entries) in SQLite TSDB, plus on-demand `/proc/net/nf_conntrack` active connections
- **Router health & Tailscale**: CPU load, memory, disk, temperature, uptime, interface link states, and read-only `tailscale status --json`
- **Internet health**: ICMP, DNS, HTTP, and TCP reachability checks with latency, jitter, packet loss, and outage history
- **Dynamic DNS & Wake-on-LAN**: WAN IP sync (Cloudflare, DuckDNS, generic HTTP) and UDP port 9 Wake-on-LAN magic packets
- **Auth & audit log**: Optional password-based session cookie auth, configurable CORS origins, and SQLite audit logging
- **Connect-RPC API** and embedded React SPA

## Requirements

- Linux host/router with kernel support for TC eBPF attach (`SchedACT`/TCX)
- Capabilities: `CAP_NET_ADMIN CAP_NET_RAW CAP_BPF CAP_PERFMON`
- Go toolchain (for backend builds), `bun` (for frontend builds), Docker (for regenerating eBPF artifacts)

## Quick Start

```bash
HOST=0.0.0.0 \
PORT=9156 \
LAN_SUBNET_CIDR=192.168.1.0/24 \
AUTH_PASSWORD=change-me \
INTERNET_CHECK_TARGETS=icmp:1.1.1.1,dns:google.com@8.8.8.8 \
go run ./cmd/lanpilot lan
```

## Configuration

| Variable | Description | Default |
| --- | --- | --- |
| `HOST` | Bind host for the HTTP server | `0.0.0.0` |
| `PORT` | Bind port for the HTTP server | `9156` |
| `AUTH_PASSWORD` | Enable simple password login for the UI and RPC API | empty (open) |
| `AUTH_PASSWORD_FILE` | Path to a file containing the admin password (NixOS/agenix friendly) | empty |
| `AUTH_SESSION_SECRET` | Optional HMAC secret for session cookies (random per boot if unset) | random |
| `CORS_ALLOWED_ORIGINS` | Comma-separated allowed CORS origins (same-origin only when empty) | empty |
| `INTERNET_CHECK_TARGETS` | Comma-separated probes (`icmp:`, `dns:`, `http:`, `tcp:`) | defaults |
| `INTERNET_CHECK_INTERVAL` | Interval between internet reachability checks | `15s` |
| `LAN_SUBNET_CIDR` | Local IPv4 subnet used for internet/local traffic classification | `10.100.0.0/16` |
| `SAMPLE_INTERVAL` | Interval for TSDB sampling | `15s` |
| `DB_PATH` | Path to the embedded SQLite database | `/var/lib/lanpilot/lanpilot.db` |
| `DHCP_LEASES_FILE` | Path to the `dnsmasq` leases file | auto-detected |
| `DEVICES_CONFIG_PATH` | Path to `devices.yaml` (devices, DNS records, `nftables_sets`) | `/var/lib/lanpilot/devices.yaml` |
| `DNSMASQ_DHCP_HOSTS_PATH` | Rendered `dnsmasq` DHCP hosts file | `<dir>/dnsmasq.dhcp-hosts` |
| `DNSMASQ_HOSTS_PATH` | Rendered `dnsmasq` hosts file | `<dir>/dnsmasq.hosts` |
| `DNSMASQ_ADDRESSES_PATH` | Rendered `dnsmasq` wildcard `address=` config | `<dir>/dnsmasq.addresses` |
| `NFTABLES_SETS_PATH` | Rendered includable `nftables` sets fragment | `<dir>/nftables-sets.nft` |
| `NFTABLES_TABLE` | Target `<family> <table>` for atomic `nft` dry-run/apply | `ip filter` |
| `DDNS_ENABLED` | Enable dynamic DNS updates | auto |
| `DDNS_PROVIDER` | DDNS provider: `cloudflare`, `duckdns`, or `generic` | empty |
| `DDNS_DOMAINS` | Comma-separated domains to update | empty |
| `DDNS_CHECK_INTERVAL` | WAN IP check interval | `5m` |
| `DDNS_IP_SOURCE` | WAN IP detection source | auto |

## Development

```bash
task buf-generate     # Regenerate Go & TS protobuf/Connect-RPC code
task go-generate      # Regenerate eBPF artifacts via Docker
task web-build        # Build web SPA and sync to internal/web/dist/
task go-build         # Build Linux amd64 binary (depends on go-generate + web-build)
go test ./...         # Run unit tests
```
