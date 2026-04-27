#!/usr/bin/env bash
# test-local.sh — builds Tiding, starts 3 test backends, and runs a series
# of smoke tests to verify load balancing, health checks, and rate limiting.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BIN="$ROOT/bin/tiding"
TIDING_PORT=8080
BACKEND_PORTS=(9001 9002 9003)

# ── colour helpers ───────────────────────────────────────────────────────────
GREEN='\033[0;32m'; RED='\033[0;31m'; YELLOW='\033[1;33m'; NC='\033[0m'
pass() { echo -e "${GREEN}  ✓ $1${NC}"; }
fail() { echo -e "${RED}  ✗ $1${NC}"; EXIT_CODE=1; }
section() { echo -e "\n${YELLOW}▸ $1${NC}"; }

EXIT_CODE=0
PIDS=()

cleanup() {
  echo -e "\n${YELLOW}▸ Stopping all processes…${NC}"
  for pid in "${PIDS[@]}"; do
    kill "$pid" 2>/dev/null || true
  done
}
trap cleanup EXIT

# ── 1. Build ─────────────────────────────────────────────────────────────────
section "Building Tiding"
cd "$ROOT"
go mod tidy
go build -o "$BIN" ./cmd/tiding
pass "Build succeeded"

# ── 2. Start test backends ───────────────────────────────────────────────────
section "Starting test backends"
for port in "${BACKEND_PORTS[@]}"; do
  go run ./testbackend -port "$port" &
  PIDS+=($!)
  pass "Backend :$port started (PID $!)"
done

# Give backends a moment to bind their ports
sleep 1

# ── 3. Start Tiding ──────────────────────────────────────────────────────────
section "Starting Tiding on :$TIDING_PORT"
"$BIN" -config "$ROOT/tiding.yaml" &
PIDS+=($!)
sleep 1
pass "Tiding started (PID $!)"

# ── 4. Smoke tests ───────────────────────────────────────────────────────────
section "Smoke tests"

# 4a. Tiding liveness probe
STATUS=$(curl -s -o /dev/null -w "%{http_code}" http://localhost:$TIDING_PORT/tiding/healthz)
if [ "$STATUS" = "200" ]; then
  pass "Tiding /tiding/healthz → 200"
else
  fail "Tiding /tiding/healthz returned $STATUS (expected 200)"
fi

# 4b. Round-robin — send 9 requests and collect which backends replied
section "Round-robin distribution (9 requests)"
declare -A hits
for i in $(seq 1 9); do
  BODY=$(curl -s "http://localhost:$TIDING_PORT/")
  PORT=$(echo "$BODY" | grep -oE ':[0-9]{4}' | head -1)
  hits[$PORT]=$((${hits[$PORT]:-0} + 1))
done

for port in "${BACKEND_PORTS[@]}"; do
  count=${hits[":$port"]:-0}
  if [ "$count" -gt 0 ]; then
    pass "Backend :$port received $count requests"
  else
    fail "Backend :$port received NO requests — round-robin may be broken"
  fi
done

# 4c. X-Served-By header
section "Response headers"
HEADER=$(curl -s -I http://localhost:$TIDING_PORT/ | grep -i "x-served-by" || true)
if echo "$HEADER" | grep -qi "tiding"; then
  pass "X-Served-By: tiding header present"
else
  fail "X-Served-By header missing"
fi

# 4d. Rate limiting — fire 300 rapid requests and expect at least one 429
section "Rate limiting (300 rapid requests)"
RATE_LIMITED=0
for i in $(seq 1 300); do
  CODE=$(curl -s -o /dev/null -w "%{http_code}" http://localhost:$TIDING_PORT/)
  if [ "$CODE" = "429" ]; then
    RATE_LIMITED=1
    break
  fi
done
if [ "$RATE_LIMITED" = "1" ]; then
  pass "Got 429 Too Many Requests — rate limiter is working"
else
  fail "No 429 received after 300 rapid requests — check rate_limit config"
fi

# 4e. Health check — kill one backend and verify Tiding routes around it
section "Health check failover (killing backend :9001)"
kill "${PIDS[0]}" 2>/dev/null && PIDS=("${PIDS[@]:1}")
sleep 12   # wait for health checker interval (10s) + margin

FAILOVER_OK=1
for i in $(seq 1 5); do
  BODY=$(curl -s "http://localhost:$TIDING_PORT/")
  if echo "$BODY" | grep -q ":9001"; then
    FAILOVER_OK=0
    break
  fi
done
if [ "$FAILOVER_OK" = "1" ]; then
  pass "Tiding stopped routing to dead backend :9001"
else
  fail "Tiding still routing to dead backend :9001"
fi

# ── 5. Summary ───────────────────────────────────────────────────────────────
echo ""
if [ "$EXIT_CODE" = "0" ]; then
  echo -e "${GREEN}All tests passed!${NC}"
else
  echo -e "${RED}Some tests failed — see output above.${NC}"
fi
exit $EXIT_CODE
