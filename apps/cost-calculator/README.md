# SeasAGI Cost Calculator

A free calculator for Anthropic Explore. It is a SeasAGI acquisition entry
point, not a paid product.

It does not compare token unit prices. It compares **cost per finished
task** — with failed retries and cache hits in the math. A cheap model that
fails and retries is not cheap. A flagship on every trivial task is not
smart. The bill at the end of the month is the only number that matters.

## Two layers, one engine

| Layer | Where | Data | Job |
|---|---|---|---|
| Artifact MVP | `artifact/index.html` (Explore, seasagi.ai) | typed in by hand, price snapshot | acquisition: run the hypothetical numbers, export a routing preset |
| SeasAGI module | SeasAGI client (later phase) | real local gateway logs | retention: show the real bill, apply the routing mix in one click |

Both layers use `engine/cost-engine.js`. Formulas are written once.
Prices are written nowhere here — see below.

## Prices

Single source of truth: `pricing/model-prices.yaml` in this repo.

`engine/prices.snapshot.json` is generated from the `price` field of that
file for a curated shortlist (20 models in the MVP). The internal
`server_price` overrides are never included. The snapshot carries its
generation date; regenerate it when prices change, do not hand-edit it.

## Run the tests

```sh
node tests/cost-engine.test.js
```

## Run the Artifact locally

Open `artifact/index.html` in a browser. It is a single self-contained
file — the engine and the snapshot are inlined in the copy that ships to
Explore (see SPEC.md for the build note).

## Links

- SeasAGI: https://seasagi.ai
- GitHub: https://github.com/SeasX/SeasAGI
