# Security Model

SeasAGI sits between your agents and your model providers, so its security model has to be explicit. This page states what the gateway can see, where keys live, and where the trust boundaries are — including the parts you should think twice about.

For reporting a vulnerability, see [SECURITY.md](../SECURITY.md).

## Local first

The desktop client is a local gateway. In local mode:

- All routing, metering, and logs stay on your machine.
- Your provider keys are used only to call the providers you configured.
- Nothing is uploaded anywhere. Connecting a SeasAGI server (for shared channels, usage sync, or team governance) is opt-in, and only then does the data you choose to sync leave the machine.

## Where keys live

- **Provider API keys** are stored in the operating system's keychain (macOS Keychain / Windows credential store). They are not written to plaintext config files, and they are not part of the app's exported settings.
- **The local access token** is what your tools use to talk to the gateway at `127.0.0.1:4318`. A tool never needs your real provider key: if a tool's config leaks, you revoke the local token, not the provider key.
- **Server side**: channel credentials stored by platform-api are encrypted at rest. platform-api refuses to start when its required secrets (`JWT_SECRET`, `JWT_REFRESH_SECRET`, `ADMIN_SECRET`, `SEASAGI_DATA_KEY`) are missing or weak, and says so on stderr instead of exiting silently.

## One-click setup and the MITM boundary

Some tools do not let you change their API base URL. For those, one-click setup offers an interception mode:

- SeasAGI generates a **local CA on your machine** and routes that tool's API traffic through the local gateway, so the tool can be taken over without vendor support.
- Decryption happens **only on your machine, only by your gateway**. Traffic is not sent to any SeasAGI server for decryption.
- The trust boundary is your machine account: a locally installed CA is powerful, so only enable interception on machines you control, and treat the CA like a credential.
- Every configuration the setup writes is backed up first, and the original can be restored from the app. Interception is per-tool and can be turned off per-tool.

If a tool supports a base-URL setting, prefer that — it needs no CA at all.

## Token Market custody

The Token Market is **not** peer-to-peer, by design. The platform (control plane) and the relay gateway (data plane) sit in the middle:

- A buyer never sees the seller's key. The buyer calls the relay with a platform token and a grant ID; the relay meters the traffic, which is what makes billing enforceable.
- In hosted mode, the seller's credential travels inside the grant snapshot encrypted, is decrypted **only in relay memory**, and is dropped on a short TTL. If a grant cannot be decrypted or verified, it is skipped — the market fails closed, it does not fail open.
- In node mode (for OAuth / subscription-type assets), credentials never leave the seller's machine at all. The relay signs forwarded requests (HMAC-SHA256 over timestamp, path, and body hash, 5-minute window) and the seller's client verifies the signature before executing locally. The platform stores only the node ID and a hashed forwarding key; the shared secret lives in the seller's keychain.
- Quota is enforced in two phases — a reserve before the request and a settle by actual usage after it — with an idempotent, persisted outbox, so a crash cannot double-charge or lose a charge.
- One deliberate exception, stated plainly: if the platform is unreachable, the relay lets traffic continue instead of cutting off users mid-request. Availability wins over strict quota in that window; the overspend is bounded by the relay's local charge against the last grant snapshot and reconciled when the platform returns.
- Only API-key allowance may be listed. Consumer subscription accounts are not listed, shared, or resold.

## What the gateway logs

Requests through the gateway produce local traces (route taken, latency, token usage, cost). Prompts and responses are your data on your machine; in local mode they are not transmitted to SeasAGI. If you connect a self-hosted server, what it retains is governed by that server's configuration — you operate it, you decide.

## Summary

| Question | Answer |
|---|---|
| Where are my provider keys? | In your OS keychain, on your machine |
| Can SeasAGI read my traffic? | Only the local gateway on your machine routes it; no hosted component sees local-mode traffic |
| What does one-click interception install? | A local CA, on your machine only, per-tool, reversible from backup |
| In the Token Market, does the buyer get my key? | Never — the relay sits in the middle and meters usage |
| What if a market grant can't be verified? | It is skipped (fail closed) |
