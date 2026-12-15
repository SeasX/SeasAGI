# Community and integration surface

## Capability manifest

`docs/capability-manifest.json` is the machine-readable summary of what
SeasAGI speaks: gateway protocols and paths, the pricing-table version
and model count, platform support, and licenses. Directory sites and
integration partners can consume it directly instead of scraping the
README.

The manifest is generated from the sources of truth, never edited by
hand: the version comes from `SeasAGI-Client/scripts/version.txt` and
the pricing figures from `pricing/model-prices.yaml`. Regenerate it in
the same commit whenever either source changes, and bump nothing in it
manually.

## Integration listings

Listings (awesome lists, gateway directories, tool registries) should
link the official repository and the capability manifest. The one-line
description to use:

> SeasAGI — a local LLM API gateway. One endpoint for every coding tool,
> smart routing and failover, keys stay in your local keychain.

## Discord

A Discord server is the planned intake channel for release feedback and
integration questions. Opening it is an account action by the project
owner; until it exists, GitHub Issues is the intake channel and this
file is where the Discord invite link will be recorded once live.
