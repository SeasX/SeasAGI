#!/bin/bash
# Two-step helper for a Developer ID Application certificate.
#
# Step 1 (no arguments): generate a private key and a certificate
# signing request (CSR) in ~/developer-id/. Upload csr.pem in the
# developer portal (Certificates, Identifiers & Profiles -> + ->
# Developer ID Application) and download the issued .cer file.
#
# Step 2 (install <file.cer>): combine the downloaded certificate
# with the private key from step 1 and import both into the login
# keychain, then list the codesigning identities so you can see
# the new "Developer ID Application: ..." identity.
#
# The private key never leaves this machine; Apple only ever
# receives the CSR (which contains the public key).
set -euo pipefail

DIR="$HOME/developer-id"
EMAIL="ciogao@gmail.com"
NAME="Chitao Gao"
KEYCHAIN="$HOME/Library/Keychains/login.keychain-db"

if [ "${1:-}" = "install" ]; then
  CER="${2:?usage: bash make-developer-id-csr.sh install <certificate.cer>}"
  openssl pkcs12 -export -legacy -out "$DIR/developer-id.p12" \
    -inkey "$DIR/key.pem" -in "$CER" -passout pass:seasagi \
    -name "Developer ID Application: $NAME" 2>/dev/null \
  || openssl pkcs12 -export -out "$DIR/developer-id.p12" \
    -inkey "$DIR/key.pem" -in "$CER" -passout pass:seasagi \
    -name "Developer ID Application: $NAME"
  security import "$DIR/developer-id.p12" -k "$KEYCHAIN" -P seasagi -T /usr/bin/codesign
  echo "installed. codesigning identities now:"
  security find-identity -v -p codesigning
  exit 0
fi

mkdir -p "$DIR"
if [ ! -f "$DIR/key.pem" ]; then
  openssl genrsa -out "$DIR/key.pem" 2048 2>/dev/null
  chmod 600 "$DIR/key.pem"
fi
openssl req -new -key "$DIR/key.pem" -out "$DIR/csr.pem" \
  -subj "/emailAddress=$EMAIL/CN=$NAME"
echo "CSR written to: $DIR/csr.pem"
echo "Upload that file in the portal, download the .cer, then run:"
echo "  bash make-developer-id-csr.sh install <downloaded.cer>"
