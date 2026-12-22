# Quick Start

From install to your first request through the local gateway in about two minutes. The desktop client runs entirely on your own machine — no server, no account, no sign-up.

## 1. Install

Download the client from [GitHub Releases](https://github.com/SeasX/SeasAGI/releases):

- **macOS**: `SeasAGI-<version>-darwin-arm64.dmg` (Apple Silicon) or `SeasAGI-<version>-darwin-amd64.dmg` (Intel)
- **Windows**: `SeasAGI-windows-amd64.exe`
- **Linux**: desktop installers are not published yet — build from source with `SeasAGI-Client/scripts/build-linux.sh`

The server (platform-api + relay-gateway) is optional. You only need it for remote channels, usage sync, or team governance. Everything below works with the client alone.

## 2. Add a channel

1. Launch SeasAGI. The gateway listens on `http://127.0.0.1:4318/v1`.
2. Open **Channels** and add a provider: paste your API key for OpenAI, Anthropic, DeepSeek, or any supported provider.
3. The key is stored in your operating system's Keychain — never in a plaintext config file. See [Security Model](security-model.md).

No key handy? The built-in free channels work without one, so you can try the gateway first and add your own keys later.

## 3. Point a tool at the gateway

Two ways, pick either:

**One-click setup (recommended).** Open **Programming Tools**, find your tool — Claude Code, Cursor, Codex, and 8 more are supported — and click setup. SeasAGI writes the tool's configuration for you (with a backup, so you can restore the original at any time).

**Manual.** In any OpenAI-compatible client, set:

- Base URL: `http://127.0.0.1:4318/v1`
- API key: the local access token shown in SeasAGI (not your provider key)

## 4. Run your first request

Use the tool you just connected, or open the built-in **Playground** and send a message. Then open **Logs**: your request shows up there, routed to the channel you added. If the provider returns a 429, SeasAGI automatically falls back to the next channel in the combo instead of failing the request.

Sessions are sticky: requests from the same session keep landing on the same channel for 30 minutes, so results stay reproducible.

## 5. Read the cost panel

Open **Usage**. Every request is accounted there:

- which channel served it (local BYOK, platform, or relay),
- input / output tokens,
- cost, computed from one unified price table — the same numbers everywhere in the app.

This is your own copy of the bill. It is stored locally and reconciles against your provider invoices, instead of you having to trust a hosted gateway's metering.

## Next steps

- **Combos**: chain channels with a fallback order and routing rules, so a 429 on one provider is a non-event.
- **Token Market**: buy or sell API-key allowance without ever exposing a raw key — see [Security Model](security-model.md) for how custody works.
- **Server**: for teams, deploy `SeasAGI-Server` and connect the client to it for shared channels and governance.
