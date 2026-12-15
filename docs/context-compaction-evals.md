# Context compaction evals

SeasAGI compacts older session history client-side before forwarding a
request (`internal/ctxcompact`). Compaction that saves tokens by dropping
the one fact the session turns on is worse than no compaction, so
retention is measured, not assumed.

## Method

- Harness: `internal/ctxeval`. 24 fixture sessions (debugging, feature
  implementation, migration; synthetic but shaped like real coding-agent
  sessions), each with 4 key facts planted inside long older turns —
  96 facts in total.
- Baseline settings are deliberately tight (max 900 estimated tokens,
  user budget 500, assistant/tool budget 350, keep-recent 2) so every
  fixture actually compacts. Production defaults are far looser; the
  baseline measures behaviour under pressure.
- The deterministic judge counts a fact as retained when it still
  appears verbatim after compaction. An LLM judge can be plugged in via
  `EvaluateWithJudge` for semantic retention; its score is reported
  separately and never mixed into the deterministic baseline.
- Evals are not a PR gate (three-tier separation: unit tests gate,
  system evals inform). A dropping number is a finding, not a build
  failure.

## Baseline (2026-12-14)

- **Key-fact retention: 0.417 (40/96 facts)**
- Average token saving over compacted samples: 55.3%
- All 24 samples compacted under the baseline settings.

## Reading the baseline

The current compactor evicts whole messages once per-role budgets are
exceeded, so a fact buried inside a long turn is lost with the turn.
Saving 55% of tokens while keeping 42% of planted facts is the honest
starting point: the next quality step is fact-aware summarization of
evicted turns (extract-then-evict) rather than larger budgets, which
would just spend the savings. Re-run the baseline after any change to
`internal/ctxcompact` and record the new pair of numbers here.
