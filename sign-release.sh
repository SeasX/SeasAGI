#!/bin/bash
# Sign a built SeasAGI .app for distribution to other Macs, using
# ONE stable identity for every shipped build.
#
# Why this kills the keychain prompt for good: macOS Keychain
# ACLs trust an app by its signature identity. Ad-hoc ("self-
# signed" in the Wails sense) builds get an identity derived from
# the binary itself, so every new version looks like a stranger
# and the receiving Mac asks for the keychain password again.
# When every shipped build carries the same certificate, the
# first install creates the keychain items under that identity
# and every later update is already trusted — no prompt, ever,
# and the user does nothing.
#
# Usage:
#   bash sign-release.sh <App>.app [identity]
#
# The identity defaults to $SEASAGI_SIGN_IDENTITY, or to the
# local self-signed "SeasAGI Local Signing" created by
# setup-local-signing.sh. That is enough to fix the keychain
# prompts. It does NOT fix Gatekeeper: a self-signed app still
# shows "unidentified developer" on other Macs (right-click ->
# Open once). A Developer ID Application identity fixes both;
# when one is used, this script adds the hardened runtime and a
# secure timestamp automatically, and if NOTARY_PROFILE is set
# (a keychain profile created once with:
#   xcrun notarytool store-credentials "seasagi-notary"
#     --apple-id <id> --team-id <team> --password <app-specific>)
# it also notarizes and staples the app.
set -euo pipefail

APP="${1:?usage: bash sign-release.sh <App>.app [identity]}"
IDENTITY="${2:-${SEASAGI_SIGN_IDENTITY:-SeasAGI Local Signing}}"

if [[ "$IDENTITY" == *"Developer ID"* ]]; then
  codesign --force --deep --options runtime --timestamp --sign "$IDENTITY" "$APP"
else
  codesign --force --deep --timestamp=none --sign "$IDENTITY" "$APP"
fi
codesign --verify --deep --strict "$APP"
echo "signed: $APP"
echo "identity: $IDENTITY"

if [ -n "${NOTARY_PROFILE:-}" ]; then
  ZIP="$APP.zip"
  ditto -c -k --keepParent "$APP" "$ZIP"
  xcrun notarytool submit "$ZIP" --keychain-profile "$NOTARY_PROFILE" --wait
  xcrun stapler staple "$APP"
  rm -f "$ZIP"
  echo "notarized and stapled"
fi
