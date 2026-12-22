# Changelog

All notable changes to SeasAGI are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project
uses [Semantic Versioning](https://semver.org/).

How this file is maintained (see `docs/release-process.md` for the full
cadence):

- Every user-visible change lands in `## [Unreleased]` in the same pull
  request that makes the change, under one of: Added, Changed, Deprecated,
  Removed, Fixed, Security.
- At release time the Unreleased section is renamed to the version and
  date, and a fresh empty Unreleased section is opened.
- Per-version detail lives in `ReleaseNotes/vX.Y.Z.md`; this file is the
  short index across versions. Entries here stay one line each and link
  to the release notes for the long form.

## [Unreleased]

## [0.3.0] - 2026-12-14

Theme: nothing silent, nothing scattered. Detail:
[ReleaseNotes/v0.3.0.md](ReleaseNotes/v0.3.0.md)

### Added

- Settings → Security lists every tool config changed by one-click
  takeover, with one-click restore-all (per-tool results, drift refused).
- `docs/quickstart.md` and `docs/security-model.md`, linked from the
  README documentation section.
- Token Market drawers: create-listing and listing-detail open inside the
  market page; scan & trade is an in-page overlay.

### Changed

- Version is 0.3.0 everywhere; `SeasAGI-Client/scripts/version.txt` is
  the single source the build stamps from.
- Logs page merges request logs, diagnostics, performance audit, and
  MITM intercept logs into four tabs; `/diagnostics` redirects there.
- Usage page gains execution-analysis and eval tabs; the workbench is
  renamed Routing and keeps combos, optimization, and templates.
- Token Market's nine routes collapse into one page with six tabs; the
  old routes redirect into it with parameters intact.
- README platform claims corrected: desktop installers are macOS and
  Windows; the Linux client builds from source; Linux server binaries
  ship in every release. The one-click setup matrix lists all 12 tools.

### Fixed

- platform-api no longer exits silently when required production secrets
  are missing or weak; it prints the offending variable names to stderr.

## [0.2.7] - 2026-12-14

Theme: one-click setup for coding tools. Detail:
[ReleaseNotes/v0.2.7.md](ReleaseNotes/v0.2.7.md)

### Added

- One-click setup (write or guided) for coding tools, with backup,
  drift detection, and revert; correct base URL per protocol.

[Unreleased]: https://github.com/SeasX/SeasAGI/compare/0.3.0...HEAD
[0.3.0]: https://github.com/SeasX/SeasAGI/compare/0.2.7...0.3.0
[0.2.7]: https://github.com/SeasX/SeasAGI/releases/tag/0.2.7
