# Kagu

[Français](README.md) · [Installation (FR)](docs/installation.md) · [Contributing (FR)](AGENTS.md)

[![ci](https://github.com/ldesfontaine/kagu/actions/workflows/ci.yml/badge.svg?branch=dev)](https://github.com/ldesfontaine/kagu/actions/workflows/ci.yml)

Self-hosted monitoring and control plane for Linux servers: declare what should
run, compare it against reality, and execute named, signed, audited actions.
Single static Go binary with embedded SQLite and React web UI (EN/FR).

> **Pre-release (`v0.0.1`).** Linux `amd64` and `arm64` binaries are available
> in [releases](https://github.com/ldesfontaine/kagu/releases), or build from
> source.

## Overview

- **Machines & Docker**: 10 s host metrics (CPU, memory, disks, network), container state, health, logs, and networks; deployment of generated Docker Compose services from the directory.
- **Declarative directory (YAML)**: export and apply via `kagu export` / `kagu apply` (plan and confirmation before writing) and drift detection against running containers.
- **Availability & jobs**: HTTP/TCP probes with certificate checks, scheduled job monitoring via ping URLs (`/ping/<token>`), and public status pages (`/statut/<slug>`).
- **Updates & backups**: image update tracking and end-of-life status (`endoflife.date`, optional); encrypted (`age`) database backups (staged in `database-backups` on the Kagu host, then shipped to another agent or an external restic S3/SFTP target) and Proxmox VM backups (`vzdump`).
- **Alerts, audit & API**: signed webhooks (Discord, Slack, Mattermost, ntfy, JSON), SMTP, or Matrix alerts; chained audit log; scoped API tokens for an AI agent (`mcp-maison`) or CI deployments.
- **Scoped execution**: no free-form shell; each agent only runs Ed25519-signed orders allowed by its rights profile (`observe`, `manage`, `root`). If Kagu stops, Docker and systemd keep your services running.

## Architecture

| Component | Role |
| --- | --- |
| `kagu serve` | Runs on the Kagu host: web UI, JSON API, SQLite database. Does not observe its own host directly; signs Ed25519 orders sent to agents. |
| `kagu agent` | Runs on **every** host (including the Kagu host), supervised by `kagu guard` under the `kagu-agent` account. Outbound HTTPS stream authenticated with Ed25519 (no inbound port); rejects orders outside its rights. |
| Reverse proxy (Traefik) | Terminates HTTPS in front of `kagu serve` (listening on local HTTP) and optionally handles SSO in `forward` mode. |

Linux only (`amd64` verified; `arm64` cross-compiled). Detailed architecture,
encryption, and storage are documented in
[docs/projet/22-fonctionnement.md](docs/projet/22-fonctionnement.md) (French).

## Quick start

Requires Go 1.26.12+, Node.js 20.19+, `make`, and `git`.

```sh
git clone https://github.com/ldesfontaine/kagu.git
cd kagu
make run          # builds bin/kagu, creates dev/config.toml, listens on 127.0.0.1:8080
```

Open <http://127.0.0.1:8080>. A fresh install has no account; issue a setup
code as root to create it:

```sh
sudo ./bin/kagu admin setup-code -config dev/config.toml
```

Lost password: `sudo ./bin/kagu admin reset-password -config dev/config.toml`.

For server installation (`kagu setup`), adding remote machines (`kagu join`),
Traefik, SSO, backups, and Proxmox, see [docs/installation.md](docs/installation.md)
(French).

## License

[Apache 2.0](LICENSE).
