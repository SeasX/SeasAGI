# Release process

SeasAGI ships on a fixed cadence so users can predict when fixes and
features land, and so a release is a checklist, not an improvisation.

## Cadence

- **Minor release every two weeks** (patch releases any time for
  security or data-loss fixes). A minor release that is not ready slips
  a full cycle instead of shipping half-done; the changelog says so.
- Version numbers are semantic: patch for fixes only, minor for
  backward-compatible features and consolidations, major for breaking
  changes (route, config, or API contract changes that redirects cannot
  paper over).

## Single source of version truth

`SeasAGI-Client/scripts/version.txt` is the version source. Build
scripts read it and stamp the binaries; `wails.json`, the frontend
package files, and the server version endpoint are updated in the same
commit as the bump. A release is not cut while any surface still reports
the previous version.

## The checklist

1. **Changelog.** Move `## [Unreleased]` in `CHANGELOG.md` to the new
   version and date; open a fresh Unreleased section. Every entry is one
   line, user-facing, under the Keep-a-Changelog categories.
2. **Release notes.** Write `ReleaseNotes/vX.Y.Z.md` in the established
   format (theme, highlights, client, server, breaking changes,
   platform support, quality). The GitHub release body is this file,
   verbatim.
3. **Version bump.** Update `version.txt` and every stamped surface
   (see above) in one commit.
4. **Gates, all green before tagging:**
   - client `go build`, `go vet`, `go test` and frontend build;
   - community server suites (platform-api, relay-gateway, shared);
   - AppVeyor six jobs (Windows / Ubuntu / macOS × client / server) on
     the release commit, on both the personal and the official repo.
5. **Build the assets.** Server binaries via
   `SeasAGI-Server/scripts/build-cross.sh`; macOS installers via
   `SeasAGI-Client/scripts/build-macos.sh` (both architectures);
   Windows installer via the decided Windows build route. Linux server
   binaries ship; the Linux client is source-built (README says so).
6. **Tag and publish.** Tag without a `v` prefix (e.g. `0.3.0`) on the
   official repo's main; create the GitHub release with the notes file
   as the body, marked Latest; attach every asset built in step 5.
7. **Verify the release page.** Asset count and sizes match the local
   builds; the download links in the README resolve; the version the
   release page advertises equals the version the binaries report.
8. **Announce.** One post per platform from the release notes'
   highlights, in the project's voice; link the release page, not a
   mirror.

## Hotfix releases

A patch release for a security or data-loss fix follows the same
checklist with two changes: the cadence is immediate, and the changelog
entry goes under Security or Fixed with the affected versions named.
