#!/bin/bash
# One-time setup: create a stable self-signed code-signing identity
# for local SeasAGI builds, and optionally sign an app with it.
#
# Why: local builds are ad-hoc signed, and an ad-hoc signature's
# identity is derived from the binary itself — it changes on every
# rebuild. macOS Keychain ACLs trust an app by its signature
# identity, so every rebuild looks like a stranger and the
# keychain asks for the login password again, and "Always Allow"
# never sticks. A fixed certificate keeps one identity across
# rebuilds: allow once, never asked again.
#
# Usage:
#   bash setup-local-signing.sh             # create the identity (once)
#   bash setup-local-signing.sh <App>.app   # create if needed, then sign
#
# After signing, launch the app once and click "Always Allow" on
# the keychain prompt one last time — the ACL then holds this
# identity, and later rebuilds signed with it pass silently.
# The first codesign run may also ask for permission to use the
# new key; allow that once too.
set -euo pipefail

IDENTITY="SeasAGI Local Signing"
KEYCHAIN="$HOME/Library/Keychains/login.keychain-db"

if ! security find-identity -v -p codesigning | grep -q "$IDENTITY"; then
  TMP="$(mktemp -d)"
  trap 'rm -rf "$TMP"' EXIT
  cat > "$TMP/cert.cnf" <<EOF
[ req ]
distinguished_name = dn
x509_extensions = ext
prompt = no
[ dn ]
CN = $IDENTITY
[ ext ]
basicConstraints = critical,CA:false
keyUsage = critical,digitalSignature
extendedKeyUsage = critical,codeSigning
EOF
  openssl req -x509 -newkey rsa:2048 -keyout "$TMP/key.pem" -out "$TMP/cert.pem" \
    -days 3650 -nodes -config "$TMP/cert.cnf" 2>/dev/null
  # -legacy: OpenSSL 3's default PKCS#12 encryption cannot be read
  # by macOS `security import`; fall back when the flag is unknown.
  openssl pkcs12 -export -legacy -out "$TMP/id.p12" -inkey "$TMP/key.pem" \
    -in "$TMP/cert.pem" -passout pass:seasagi -name "$IDENTITY" 2>/dev/null \
  || openssl pkcs12 -export -out "$TMP/id.p12" -inkey "$TMP/key.pem" \
    -in "$TMP/cert.pem" -passout pass:seasagi -name "$IDENTITY"
  # Trust the new certificate for code signing in the current
  # user's trust settings, or codesign will refuse the identity
  # as untrusted. This is the step Keychain Access's Certificate
  # Assistant performs behind its GUI.
  security add-trusted-cert -r trustRoot -p codeSign -k "$KEYCHAIN" "$TMP/cert.pem"
  security import "$TMP/id.p12" -k "$KEYCHAIN" -P seasagi -T /usr/bin/codesign
  echo "created signing identity: $IDENTITY"
else
  echo "signing identity already exists: $IDENTITY"
fi

if [ $# -ge 1 ]; then
  codesign --force --deep --sign "$IDENTITY" "$1"
  echo "signed: $1"
fi
