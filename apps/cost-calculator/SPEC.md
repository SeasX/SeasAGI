# Cost Calculator — Spec V1

## Positioning

Free tool, SeasAGI brand (not CloudWise ETP). Listed on Anthropic Explore
as an acquisition entry point. No lead capture inside the Artifact — the
CTA is an external link and an exportable routing preset only.

## Users

Developers and small teams choosing between Claude / GPT / Gemini /
DeepSeek / GLM / Kimi / Qwen, or already paying a token bill that does not
match the unit-price math they did up front.

## Inputs

- Tasks per month, or daily requests × 30
- Average input tokens and output tokens per task
- Failure / retry rate — default 15%
- Cache hit rate — default 30%
- Preset task types (coding agent, support chat, content, general chat)
  that fill the three numbers above
- Models to compare (multi-select, 20-model shortlist in V1)
- Routing mix: flagship model, cheap model, share of tasks routed cheap —
  default 70%

## Outputs

- Cost per finished task per model (the headline number)
- Monthly cost per model, at official list price
- Routed-mix monthly cost and the saving vs flagship-only
- One plain-language verdict: where the money actually goes
  (retries / no cache / flagship on everything)

## Formula

See `engine/cost-engine.js` — it is the spec. Attempts = 1/(1 − retry
rate). Cached input is billed at the model's cache-read price when the
snapshot has one, otherwise at 10% of the input price.

## Price data

- Source: `pricing/model-prices.yaml`, `price` field only
- Never: `server_price` overrides, MaaS prices, or any $ unit price that is
  not a vendor's published list price
- Snapshot: `engine/prices.snapshot.json`, stamped with its date

## SeasAGI module (phase 2, interface reserved)

Same engine, same inputs — except the inputs come from the client's local
usage logs instead of form fields: real retry counts, real cache hits,
real per-session token counts. Extra output: estimated vs actual, side by
side. Final step (phase 3): apply the recommended routing mix, and import
a routing preset exported from the Artifact.

## Build note for Explore

Explore Artifacts are single files. The shipping `index.html` inlines the
snapshot and the engine. Keep `engine/` as the source; inline at release
time, and bump the date stamp in the page footer when you do.

## Red lines

- All public copy in Neeke's voice, no AI flavour
- MaaS pricing in any copy: discounts only, never $ unit prices
- No Veo anywhere
