# Headless mode and SDKs

## Headless daemon

The desktop binary doubles as a headless gateway — no window, no tray,
no MITM. It exists for servers, CI, and automation.

```bash
SEASAGI_HEADLESS=1 SEASAGI_HEADLESS_TOKEN=<a-strong-token> ./SeasAGI
# or: ./SeasAGI --headless   (token still comes from the env var)
```

Rules, by design:

- `SEASAGI_HEADLESS_TOKEN` is **required**. Without it the process
  exits with code 2 before opening the port. A local gateway without
  authentication would be reachable by every process on the machine,
  so headless mode is fail-closed.
- Headless mode uses ephemeral in-memory credentials and never reads
  or writes the system keychain; channels come from the isolated
  config, not from a desktop session.
- Optional: `SEASAGI_HEADLESS_CONTROL_PORT` starts the small control
  server used by automation/E2E.
- The gateway listens on `127.0.0.1:<ListenPort>` (default 4318) and
  serves the same OpenAI-compatible `/v1` surface as the desktop app.
- Stop with SIGINT/SIGTERM.

Verified behaviour (smoke test): no token → process exits 2; wrong or
missing bearer on `/v1/models` → 401; correct token → 200.

## SDK wrappers

Thin clients that know the local endpoint, so scripts do not each
re-implement base URL + token handling. Both are dependency-free and
pass extra request fields through verbatim — they wrap the wire
format, they do not hide it.

- Python: `sdk/python/` — `pip install ./sdk/python`, then
  `from seasagi import SeasAGI`. Standard library only.
- TypeScript: `sdk/typescript/seasagi.ts` — a single file, `fetch`
  only, strict-mode clean.

Both read `SEASAGI_BASE_URL` / `SEASAGI_TOKEN` from the environment
when constructor arguments are omitted.
