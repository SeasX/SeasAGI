[🇬🇧 English](README.md) | [🇨🇳 中文](README.zh-CN.md) | [🇯🇵 日本語](README.ja.md) | [🇰🇷 한국어](README.ko.md)

---

# SeasAGI

[![GitHub stars](https://img.shields.io/github/stars/SeasX/SeasAGI?style=flat-square)](https://github.com/SeasX/SeasAGI/stargazers) [![License](https://img.shields.io/badge/license-GPL--3.0%20%2F%20AGPL--3.0-blue?style=flat-square)](LICENSE) [![Build status](https://ci.appveyor.com/api/projects/status/4g7grmbch142stvn?svg=true)](https://ci.appveyor.com/project/Neeke/seasx-seasagi) [![Discord](https://img.shields.io/badge/Discord-join%20the%20server-5865F2?style=flat-square&logo=discord&logoColor=white)](https://discord.gg/SZNAXZ4J7M)


**Local LLM API Intelligent Gateway** — Open-source client + Server Open Core model, unified management of multiple LLM Provider channels, providing intelligent routing, session stickiness, cost optimization, full-chain observability, and team collaborative governance.

> **Install SeasAGI, point Cursor / Claude Code at `http://127.0.0.1:4318/v1`, and your keys never leave your machine.**
> One local gateway for all your providers — with automatic fallback when a provider hits a 429, and no server to set up.
> One-click takeover of the LLM API behind any agent — no manual configuration.
> Share idle subscription quota via the Token Market, and put multiple free channels to work together.

<!-- Demo GIF: record it following 推广计划/demo-gif-脚本.md, save the file as docs/demo-takeover.gif, then uncomment the line below. -->
<!-- ![SeasAGI demo — one-click setup for Claude Code, then the first request flowing through the local gateway](docs/demo-takeover.gif) -->

## Download — v0.2.7

**[Download SeasAGI v0.2.7 for macOS and Windows](https://github.com/SeasX/SeasAGI/releases)**

- macOS (Apple Silicon): [SeasAGI-0.2.7-darwin-arm64.dmg](https://github.com/SeasX/SeasAGI/releases/download/0.2.7/SeasAGI-0.2.7-darwin-arm64.dmg)
- macOS (Intel): [SeasAGI-0.2.7-darwin-amd64.dmg](https://github.com/SeasX/SeasAGI/releases/download/0.2.7/SeasAGI-0.2.7-darwin-amd64.dmg)
- Windows: the v0.2.7 Windows installer is still being built — watch the [releases page](https://github.com/SeasX/SeasAGI/releases)

Latest release: v0.2.7 (2026-12-06) — One-click setup for 11 coding tools, plus client and server usability hardening.

Linux desktop installers are not published yet — build the client from source with `SeasAGI-Client/scripts/build-linux.sh`. The server binaries for Linux are included in every release.

The desktop client **runs on its own** — all local gateway features work without a server. The server is optional, for remote channels, usage sync, and team governance.

## Documentation

- [Quick Start](docs/quickstart.md) — install, connect a tool, run the first request, and read the cost panel.
- [Security Model](docs/security-model.md) — where keys live, the MITM trust boundary, and Token Market custody.
- [Changelog](CHANGELOG.md) — what changed in each version; [Release Process](docs/release-process.md) — the biweekly cadence and the release checklist.

## Quick Start — 2 minutes

1. Download and launch the SeasAGI Client.
2. Add your provider API key in **Channel Management**.
3. Change any API client's Base URL to `http://127.0.0.1:4318/v1`
4. Use your gateway's local key in the client, not a provider key — and you're done. Try it in the built-in **Playground** first.

That's it. No environment variables, no secrets to generate, no server to deploy for the client.

## One-click setup for 12 coding tools

Open **Coding Tools** in the client: it writes the config for you (with backup, drift detection, and revert) or gives you the exact parameters to paste.

| Tool | Setup | Notes |
|---|---|---|
| Claude Code | One-click write | Config written with managed merge, backup, revert |
| Codex CLI | One-click write | Managed block in `config.toml` |
| OpenCode | One-click write | Managed merge, backup, revert |
| GitHub Copilot | One-click write | VS Code custom endpoint + CLI env |
| Hermes Agent | One-click write | Simple `model:` block in YAML |
| OpenClaw | One-click write | Managed merge, backup, revert |
| WorkBuddy | One-click write | Managed merge, backup, revert |
| Cursor | Guided | Config lives in the GUI — SeasAGI shows the exact values to paste |
| Trae | Guided | Same — paste values, nothing is written |
| Cline | Guided | Same — paste values, nothing is written |
| Qoder | Guided | Same — paste values, nothing is written |
| Freebuff | Guided | Configured in the CLI via `/byok` — SeasAGI shows the exact values |

Guided tools keep their configuration in a GUI or an encrypted store, so SeasAGI never writes those files. You get the exact base URL, key, and model id to paste instead.

Claude Code uses the gateway root `http://127.0.0.1:4318` (the SDK appends `/v1/messages`); OpenAI-compatible tools use `http://127.0.0.1:4318/v1`. Full matrix and per-tool snippets: [Coding tools setup](SeasAGI-Client/README.md#one-click-coding-tool-setup-12-tools).

## Star History

[![Star History Chart](https://api.star-history.com/svg?repos=SeasX/SeasAGI&type=Date)](https://star-history.com/#SeasX/SeasAGI&Date)

If the gateway fails to start, the client now says why — for example, the port is already in use — instead of silently staying offline.

## What you get in 30 seconds

- **One-click takeover of Cursor / Claude Code** — MITM proxy in Settings → MITM, no manual certificate setup.
- **Keys stay local** — API keys stored only in the OS Keychain, requests go direct to the provider.
- **429 auto-downgrade** — a rate-limited key is penalised and traffic falls back automatically, instead of failing your request.
- **18 providers, 6 protocol translators** — OpenAI, Azure, Anthropic, Gemini, DeepSeek, Grok, Mistral, OpenRouter, Vertex, Ollama, GLM, Kimi, MiniMax, MiMo, Doubao, Hunyuan, Tongyi, and Relay, with OpenAI Chat / Responses, Anthropic, Gemini and Vertex protocol adaptation built in.
- **Token Market** — weekly subscription sharing for unused quota, inside the client (My Subscriptions / Provider Earnings).

---

## Overview

SeasAGI is a layered AI gateway platform consisting of three sub-projects:

| Sub-project | License | Build | Description |
|-------------|---------|-------|-------------|
| `SeasAGI-Client/` | **GPL 3.0** fully open-source | [![Build status](https://ci.appveyor.com/api/projects/status/4g7grmbch142stvn?svg=true)](https://ci.appveyor.com/project/Neeke/seasx-seasagi) | Native desktop client (Wails + Go + React), local unified gateway, API Keys never uploaded |
| `SeasAGI-Server/` | **AGPL 3.0** open-source self-hostable | [![Build status](https://ci.appveyor.com/api/projects/status/4g7grmbch142stvn?svg=true)](https://ci.appveyor.com/project/Neeke/seasx-seasagi) | Community edition cloud control plane: auth / channels / provider resource pools / model catalog / Combo CRUD / usage / embedded admin dashboard / basic relay forwarding |
| `SeasAGI-Server-Enterprise/` | Closed-source | — | Enterprise edition cloud, includes multi-tenant governance / Combo governance approval / admin dashboard. See [Enterprise README](SeasAGI-Server-Enterprise/README.md) |

The client can **run independently** — all local gateway features work without a Server. The cloud is an optional value-add service providing remote accelerated channels, usage sync, team collaboration, and enterprise governance.

---

## Core Capabilities

### Client (SeasAGI-Client)

| Capability | Description |
|------------|-------------|
| **Unified API Gateway** | Local `localhost:4318`, OpenAI-compatible, seamlessly replace any API Client's Base URL |
| **Adaptive Intelligent Routing** | Fallback / Round-Robin / Sticky strategies, Combo step-chain orchestration (primary → backup → last-resort) |
| **Session Stickiness** | SHA1 hash-based session→step mapping, 30min TTL, prevents mid-conversation model switching |
| **Dynamic 429 Penalty Degradation** | PenaltyManager, 429 +3 (cap 10), success -1, 2min natural decay |
| **Cost Optimization Engine** | Per-model/channel grouped analysis + task-type differentiated suggestions + four quick-strategy one-click presets |
| **18 Executors + 6 Translators** | OpenAI / Azure / Anthropic / Gemini / DeepSeek / Grok / Mistral / OpenRouter / Vertex / Ollama / 智谱 GLM / Kimi / MiniMax / MiMo / 豆包 / 混元 / 通义 / Relay + automatic protocol adaptation |
| **Full-chain Observability** | Error classification distribution / request timeline / link diagnostics / Recharts visualization / cost estimation |
| **Auto Health-check & Fault Tolerance** | Key health check (5min probe + auto-disable) + per-key Cooldown + circuit breaker + exponential backoff |
| **Local-first · Privacy Secure** | API Keys stored only in Keychain, constant-time comparison prevents timing attacks, requests go direct to Provider |
| **Combo Optimization Workbench** | My Plans / Optimization Suggestions / Template Center / Execution Analysis — four tabs, Combo drag-and-drop sorting |
| **Token Market** | Weekly subscription marketplace for unused subscription quota: model-level pricing + weekly quota, capacity-based sharing, platform-collected fees with weekly seller payout (5% relay service fee), native protocol passthrough (OpenAI Chat / Anthropic / Responses / Gemini), upstream usage metering, breach refunds & disputes, and an A-side node mode that keeps OAuth credentials on the seller's machine |
| **Playground Instant Test** | Built-in chat test UI, Combo selector + execution chain visualization + step fallback status |
| **i18n** | Chinese / English / Japanese / Korean |

### Server Community Edition (SeasAGI-Server)

| Capability | Description |
|------------|-------------|
| Basic Auth | Login / Register / Token refresh (bcrypt + JWT HS256) |
| Basic Channel Management | Platform channel CRUD, API Keys encrypted with AES-256-GCM |
| Provider Resource Pools | Per-channel API Key / region / environment resources with health + weight + priority selection |
| Model Catalog | Model metadata (context window / price / modalities) loaded from `model-catalog.yaml` |
| Basic Combo | User-level Combo CRUD + official template fetch |
| Basic Usage Statistics | User usage, per-model/channel grouping, timeline, error distribution |
| Basic Tenant Management | Members, invite links, custom channel sync, config snapshots |
| Embedded Admin Dashboard | `/admin` SPA — Dashboard / Users / Usage / Relay Gateways / Channels / Combos |
| SQLite Backup | Online backup (`VACUUM INTO`) / SHA-256 verify / restore |
| Basic Admin API | User / Channel / Combo / Relay Gateway management |
| i18n | zh-CN / en / ja / ko |
| Relay Basic Forwarding | Request passthrough, health check, rate limiting, trace, model catalog |

---

## Architecture Overview

```text
┌─────────────────────────────────────────────────────────────┐
│                    SeasAGI-Client (GPL 3.0)                  │
│                                                             │
│  ┌──────────┐  ┌──────────┐  ┌──────────┐  ┌─────────────┐ │
│  │  Local   │  │  Router  │  │   Cost   │  │  Full-chain │ │
│  │ Gateway  │  │  Engine  │  │Optimizer │  │  Observable │ │
│  │ :4318/v1 │  │Combo/    │  │Suggestions│  │Log/Diag/    │ │
│  │ OpenAI   │  │Fallback  │  │Quick Strat│  │Chart/Cost   │ │
│  └──────────┘  └──────────┘  └──────────┘  └─────────────┘ │
│  ┌───────────┐ ┌──────────┐  ┌──────────┐  ┌─────────────┐ │
│  │18 Executor│ │6 Translator│ │ Keychain │  │ Playground  │ │
│  │ Provider  │ │Protocol  │  │Secure    │  │Instant Test │ │
│  │           │ │Adaptation│  │Storage   │  │             │ │
│  └───────────┘ └──────────┘  └──────────┘  └─────────────┘ │
└──────────────────────┬──────────────────────────────────────┘
                       │ API Protocol
┌──────────────────────┴──────────────────────────────────────┐
│                SeasAGI-Server  /  -Enterprise               │
│                                                             │
│  ┌───────────────────────┐  ┌─────────────────────────────┐ │
│  │  Community (AGPL 3.0) │  │  Enterprise (Closed-source) │ │
│  │                       │  │                             │ │
│  │  Basic Auth · Channel │  │  Billing · Plan Gatekeeping │ │
│  │  Combo CRUD · Usage   │  │  Multi-tenant · Combo Gov.  │ │
│  │  Relay Fwd · Deploy   │  │  Token Market · BYOK        │ │
│  │                       │  │  Advanced Metrics · BYOK    │ │
│  │                       │  │  Admin Dashboard · SSO/SCIM │ │
│  └───────────────────────┘  └─────────────────────────────┘ │
│  ┌─────────────────────────────────────────────────────────┐ │
│  │  relay-gateway: Relay data plane, multi-modal fwd +    │ │
│  │                 health check + trace                    │ │
│  └─────────────────────────────────────────────────────────┘ │
└─────────────────────────────────────────────────────────────┘
```

---

## Open-source / Closed-source Boundary

| Component | License | Open-source Scope |
|-----------|---------|-------------------|
| `SeasAGI-Client/` | **GPL 3.0** | Fully open-source, including local gateway, Provider executors, routing strategies, security modules, frontend UI |
| `SeasAGI-Server/` | **AGPL 3.0** | Community edition open-source, basic control plane + basic relay, self-hostable |
| `SeasAGI-Server-Enterprise/` | **Closed-source (BSL / EULA)** | Enterprise edition, carries billing, multi-tenant governance, Combo governance, admin dashboard |

---

## Repository Structure

```text
SeasAGI/
├── SeasAGI-Client/                Open-source client (GPL 3.0)
│   ├── src-app/                    Wails main source (Go + React)
│   ├── scripts/                    Build scripts
│   └── homebrew/                   Homebrew distribution formula
├── SeasAGI-Server/                Open-source server community edition (AGPL 3.0)
│   ├── platform-api/               Community control plane
│   ├── relay-gateway/              Community relay data plane
│   ├── src-admin/                  Admin dashboard frontend (7 pages)
│   ├── data/                       Model catalog (model-catalog.yaml)
│   ├── locales/                    i18n language files (zh-CN/en/ja/ko)
│   ├── deploy/                     Deploy scripts + systemd + nginx
│   └── scripts/                    Build scripts
├── src-web/                       Official website (static HTML)
│   ├── index.html                  Landing page
│   └── assets/                     Icons & images
├── test-all.sh                    Full test suite entry
├── test-client.sh                 Client tests
├── test-server.sh                 Server tests
├── SeasAGI.v5.md                  One-page summary
```

---

## Self-host the Server (optional, advanced)

Skip this section if you only want the desktop client. You only need it if you want remote channels, usage sync, or team governance.

### Self-host Server Community Edition

```bash
# Build
bash SeasAGI-Server/scripts/build.sh

# Install to Linux server (requires root)
sudo bash SeasAGI-Server/deploy/install.sh

# Configure environment variables
vi /etc/seasagi/platform-api.env
# also edit relay-gateway.env: shared JWT secrets must match

# Start services
sudo systemctl enable --now seasagi-platform-api
sudo systemctl enable --now seasagi-relay-gateway
```

#### Required Environment Variables

Production mode (`GIN_MODE=release`) refuses to start when a required secret is missing or still a `change-me*` placeholder. The community edition enforces `JWT_SECRET`, `JWT_REFRESH_SECRET`, `ADMIN_SECRET`, and `SEASAGI_DATA_KEY`; the enterprise edition additionally enforces `INTERNAL_API_TOKEN`, `SEASAGI_SNAPSHOT_KEY`, and `SEASAGI_MARKET_SIGNING_KEY`. Generate each with `openssl rand -hex 32` (use a 32-byte random string for `SEASAGI_DATA_KEY`). Development mode (`GIN_MODE=debug` or explicit `SEASAGI_ALLOW_DEV_SECRETS=1`) auto-fills temporary secrets instead.

Also set:

- `CORS_ALLOWED_ORIGINS` — comma-separated, exact-match origins; defaults to loopback only, and `*` is rejected in production.
- `MAX_REQUEST_BODY_BYTES` (platform-api, default `8388608` = 8MB) and `RELAY_MAX_REQUEST_BODY_BYTES` (relay-gateway, default `67108864` = 64MB).
- `TRACE_RETENTION_DAYS` (default `30`, `<=0` disables purging) and `TRACE_PURGE_INTERVAL_HOURS` (default `6`); traces are purged once at startup and then periodically.

#### Post-start Self-check

```bash
# 1) Health
curl -fsS http://127.0.0.1:9318/healthz

# 2) Admin API rejects anonymous access (expect 401)
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:9318/api/v1/admin/users

# 3) Cross-origin preflight from an unlisted Origin is rejected
#    (expect no Access-Control-Allow-Origin header in the response)
curl -s -D - -o /dev/null -X OPTIONS \
  -H 'Origin: https://evil.example' \
  -H 'Access-Control-Request-Method: POST' \
  http://127.0.0.1:9318/api/v1/auth/login | grep -i '^access-control-allow-origin'
```

---

## Build

### One-click Build (All Editions)

```bash
# Build Client + Server Community + Server Enterprise
bash ./build-all.sh

# Multi-platform Client
bash ./build-all.sh --platform darwin/amd64,darwin/arm64,linux/amd64
```

### Individual Build

```bash
# Client
bash SeasAGI-Client/scripts/build.sh

# Server Community Edition
bash SeasAGI-Server/scripts/build.sh

# Server Enterprise Edition
bash SeasAGI-Server-Enterprise/scripts/build.sh
```

### Build Artifacts

| Artifact | Path |
|----------|------|
| Client app | `SeasAGI-Client/src-app/build/bin/` |
| Client DMG | `SeasAGI-Client/build/` |
| Server Community binaries | `SeasAGI-Server/build/` |
| Server Enterprise binaries | `SeasAGI-Server-Enterprise/build/` |

---

## Tech Stack

| Layer | Technology |
|-------|------------|
| Frontend | React + TypeScript + Vite + Zustand + @dnd-kit + Zod + Recharts |
| Desktop Framework | Wails v2 (Go + WebView) |
| Client Backend | Go (local gateway / routing engine / cost optimization / Provider executors) |
| Server Framework | Go + Gin |
| Database | SQLite |
| Deployment | systemd + nginx |
| Client Distribution | Homebrew Cask / DMG / Binary |

---

## Documentation

- [One-page Summary](SeasAGI.v5.md)
- [System Architecture Design Doc](web-docs/系统架构设计文档.v5.md)
- [Open-source Analysis](开源分析.md)
- [Client README](SeasAGI-Client/README.md)
- [Server Community README](SeasAGI-Server/README.md)
- [Server Enterprise README](SeasAGI-Server-Enterprise/README.md)

---

## License

- `SeasAGI-Client/` — **GPL 3.0**, fully open-source
- `SeasAGI-Server/` — **AGPL 3.0**, community edition open-source self-hostable
- `SeasAGI-Server-Enterprise/` — **Closed-source (BSL / EULA)**, for commercial deployment

---

## Community

- [Discord](https://discord.gg/SZNAXZ4J7M) — Release feedback, integration questions, and chat with other users
- [GitHub Issues](https://github.com/SeasX/SeasAGI/issues) — Report bugs / Submit suggestions
- [GitHub Releases](https://github.com/SeasX/SeasAGI/releases) — Download latest version

---
