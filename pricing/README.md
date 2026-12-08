# Model pricing — one file, everything generated

`model-prices.yaml` in this directory is the **single source of truth for every
model price in the SeasAGI project**: the desktop client, the community server,
and the enterprise server. Do not edit prices anywhere else — every other copy
is generated from this file, and `gen-pricing check` will flag the drift.

## The file

One row per model, values in USD per 1M tokens (`request_fixed` is USD per
request):

```yaml
- name: gpt-5
  provider: openai
  price: {input: 1.25, output: 10, cache_read: 0.25}
  source: official list, verified 2026-12-07
```

- `price` — the canonical price (the provider's official list price). The
  client usage table, routing cost and the optimizer all derive from it.
- `server_price` — optional. When present, the server catalogs and the
  enterprise snapshot bill at this price instead of `price`. A row carries
  `server_price` only where the servers deliberately (or historically) price
  differently from list, so every such divergence is visible in this one file.
  Delete the `server_price` block to move that model to list price everywhere.
- `source` — where the price came from and when it was last verified. Update
  it when you re-check a price against a provider page.

## Regenerating

```bash
cd pricing
go run ./gen-pricing check     # report drift, write nothing
go run ./gen-pricing all       # regenerate everything
```

`all` rewrites:

| Artifact | From |
|---|---|
| `SeasAGI-Client/src-app/internal/usage/pricing_data.go` | `price` |
| enterprise `data/model-catalog.prices.snapshot` | `server_price`, else `price` |
| pricing blocks of both servers' `data/model-catalog.yaml` | `server_price`, else `price` |

The enterprise repo is expected as a sibling of this repo
(`../SeasAGI-Server-Enterprise`). If it lives elsewhere:
`go run ./gen-pricing --enterprise /path/to/SeasAGI-Server-Enterprise all`.

Catalog sync is surgical: only the numbers inside each model's `pricing:`
block are rewritten. Comments, routes, capabilities and all other metadata in
the catalog files are preserved byte for byte.

## Changing a price

1. Edit `model-prices.yaml`.
2. `go run ./gen-pricing all`
3. Run the client tests (`SeasAGI-Client/src-app`: `go test ./internal/usage/ ./internal/config/ ./internal/optimizer/`).
   `TestLookupPricing_ListPrices` locks the headline models to their verified
   list prices — if it fails, either the master edit was a mistake or the
   provider really changed the price; update the test only in the second case.
4. Commit the master file and the generated files together.

## Adding a model

Add a row to `model-prices.yaml` and regenerate. To also route or serve the
model, add its metadata entry to the server catalogs as usual — the pricing
block will be filled in by the generator on the next run.
