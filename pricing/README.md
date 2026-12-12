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

## Runtime price sync (desktop client)

The client also refreshes prices at runtime from
[models.dev](https://models.dev/api.json)
(`SeasAGI-Client/src-app/internal/usage/pricing_sync.go`). The generated table
stays the offline fallback; a price lookup checks three layers in order:

1. **User override**: rows the user saved via `SaveModelPricing` that differ
   from the built-in table.
2. **Online**: the last successful models.dev sync, cached in
   `~/.seasagi/pricing_cache.json` (mode 0600, with `source` and
   `last_updated_at`), so it survives offline restarts.
3. **Static**: `pricing_data.go`, generated from this directory.

If no name matches exactly, the lookup matches whole name segments, so
`anthropic/claude-sonnet-4-5`, `us.anthropic.claude-…-v1:0`, dotted aliases
(`claude-opus-5.5`) and dated ids still resolve. The most specific match wins.
An ambiguous name falls through to the unknown-model policy.

Online prices are authoritative. Once an override or the online snapshot
prices a model, the static table never overrides it, even when it has a row
with the same name, a dotted alias or a snapshot date. That means an upstream
price change reaches billing without a code or table change. The static table
only prices:

- models the online layers do not list (or everything before the first sync);
- a separately priced variant of the matched model that online lacks, i.e.
  the base name plus a non-numeric segment such as `claude-opus-5-5-fast` or
  `gpt-5-mini`.

Sync runs at startup and then every 24h. Users can turn it off, change the
interval, or point it at a mirror under the `pricing_sync` config key or on
the Usage page. With sync off the client makes no background price requests.
A failed sync keeps the previous snapshot. The server catalogs are not
affected; they are still generated from `model-prices.yaml`.
