#!/usr/bin/env bash
# test-server.sh — SeasAGI-Server unit tests + build verification + server E2E
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SERVER_DIR="$SCRIPT_DIR/SeasAGI-Server"
E2E_DIR="$SCRIPT_DIR/E2ETest"
# The enterprise repo may be alongside this repo (workspace root) or nested; both layouts are supported.
ENTERPRISE_DIR="$SCRIPT_DIR/SeasAGI-Server-Enterprise"
if [ ! -d "$ENTERPRISE_DIR" ] && [ -d "$SCRIPT_DIR/../SeasAGI-Server-Enterprise" ]; then
  ENTERPRISE_DIR="$(cd "$SCRIPT_DIR/../SeasAGI-Server-Enterprise" && pwd)"
fi

echo "=========================================="
echo "  SeasAGI-Server Test Suite"
echo "=========================================="

FAIL=0

# ── Platform API ──
echo ""
echo "[1/5] Platform API — build + test ..."
cd "$SERVER_DIR/platform-api"
if ! go build ./... 2>&1; then
  echo "❌ Platform API build FAILED"
  FAIL=1
else
  echo "✅ Platform API build passed"
  if ! go test ./internal/... -count=1 -timeout 120s 2>&1; then
    echo "❌ Platform API tests FAILED"
    FAIL=1
  else
    echo "✅ Platform API tests passed"
  fi
fi

# ── Relay Gateway ──
echo ""
echo "[2/5] Relay Gateway — build + test ..."
cd "$SERVER_DIR/relay-gateway"
if ! go build ./... 2>&1; then
  echo "❌ Relay Gateway build FAILED"
  FAIL=1
else
  echo "✅ Relay Gateway build passed"
  if ! go test ./internal/... -count=1 -timeout 120s 2>&1; then
    echo "❌ Relay Gateway tests FAILED"
    FAIL=1
  else
    echo "✅ Relay Gateway tests passed"
  fi
fi

# ── Enterprise edition (if present) ──
echo ""
if [ -d "$ENTERPRISE_DIR" ]; then
  echo "[3/5] Enterprise Server — build + test ..."
  if [ -d "$ENTERPRISE_DIR/platform-api" ]; then
    cd "$ENTERPRISE_DIR/platform-api"
    if ! go build ./... 2>&1; then
      echo "❌ Enterprise Platform API build FAILED"
      FAIL=1
    else
      echo "✅ Enterprise Platform API build passed"
      if ! go test ./internal/... -count=1 -timeout 120s 2>&1; then
        echo "❌ Enterprise Platform API tests FAILED"
        FAIL=1
      else
        echo "✅ Enterprise Platform API tests passed"
      fi
    fi
  fi
  if [ -d "$ENTERPRISE_DIR/relay-gateway" ]; then
    cd "$ENTERPRISE_DIR/relay-gateway"
    if ! go build ./... 2>&1; then
      echo "❌ Enterprise Relay Gateway build FAILED"
      FAIL=1
    else
      echo "✅ Enterprise Relay Gateway build passed"
      if ! go test ./internal/... -count=1 -timeout 120s 2>&1; then
        echo "❌ Enterprise Relay Gateway tests FAILED"
        FAIL=1
      else
        echo "✅ Enterprise Relay Gateway tests passed"
      fi
    fi
  fi
else
  echo "[3/5] Enterprise Server — skipped (not found)"
fi

# ── Admin frontend ──
echo ""
echo "[4/5] Admin frontend — TypeScript type check ..."
if [ -d "$SERVER_DIR/src-admin" ]; then
  cd "$SERVER_DIR/src-admin"
  if ! npx tsc --noEmit 2>&1; then
    echo "❌ Admin frontend type check FAILED"
    FAIL=1
  else
    echo "✅ Admin frontend type check passed"
  fi
else
  echo "  skipped (not found)"
fi

# ── E2E: community/enterprise black-box cases (compile and launch real platform-api / relay-gateway) ──
echo ""
echo "[5/5] E2E — community + enterprise ..."
if [ -d "$E2E_DIR" ]; then
  cd "$E2E_DIR"
  if ! go test ./e2e -run '^(TestCommunity|TestSmoke)' -count=1 -timeout 1800s 2>&1; then
    echo "❌ Community E2E FAILED"
    FAIL=1
  else
    echo "✅ Community E2E passed"
  fi
else
  echo "  Community E2E skipped (E2ETest not found)"
fi
if [ -d "$ENTERPRISE_DIR/e2e" ]; then
  cd "$ENTERPRISE_DIR/e2e"
  if ! go test ./... -count=1 -timeout 1800s 2>&1; then
    echo "❌ Enterprise E2E FAILED"
    FAIL=1
  else
    echo "✅ Enterprise E2E passed"
  fi
else
  echo "  Enterprise E2E skipped (not found)"
fi

echo ""
echo "=========================================="
if [ "$FAIL" -eq 0 ]; then
  echo "  All server tests passed ✅"
else
  echo "  Some server tests FAILED ❌"
fi
echo "=========================================="
exit $FAIL
