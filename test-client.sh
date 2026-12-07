#!/usr/bin/env bash
# test-client.sh — SeasAGI-Client unit tests + build verification + client E2E
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CLIENT_DIR="$SCRIPT_DIR/SeasAGI-Client/src-app"
E2E_DIR="$SCRIPT_DIR/E2ETest"

echo "=========================================="
echo "  SeasAGI-Client Test Suite"
echo "=========================================="

# ── Go build ──
echo ""
echo "[1/5] Go build ..."
cd "$CLIENT_DIR"
if ! go build ./... 2>&1; then
  echo "❌ Go build FAILED"
  exit 1
fi
echo "✅ Go build passed"

# ── Go unit tests ──
echo ""
echo "[2/5] Go unit tests ..."
if ! go test ./internal/... -count=1 -timeout 120s 2>&1; then
  echo "❌ Go unit tests FAILED"
  exit 1
fi
echo "✅ Go unit tests passed"

# ── Go vet ──
echo ""
echo "[3/5] Go vet ..."
if ! go vet ./... 2>&1; then
  echo "❌ Go vet FAILED"
  exit 1
fi
echo "✅ Go vet passed"

# ── Frontend TypeScript type check ──
echo ""
echo "[4/5] TypeScript type check ..."
cd "$CLIENT_DIR/frontend"
if ! npx tsc --noEmit 2>&1; then
  echo "❌ TypeScript type check FAILED"
  exit 1
fi
echo "✅ TypeScript type check passed"

# ── E2E: client headless gateway black-box cases (compile and launch the real client process) ──
echo ""
echo "[5/5] E2E — client cases ..."
if [ -d "$E2E_DIR" ]; then
  cd "$E2E_DIR"
  if ! go test ./e2e -run '^TestClient' -count=1 -timeout 1800s 2>&1; then
    echo "❌ Client E2E FAILED"
    exit 1
  fi
  echo "✅ Client E2E passed"
else
  echo "  skipped (E2ETest not found)"
fi

echo ""
echo "=========================================="
echo "  All client tests passed ✅"
echo "=========================================="
