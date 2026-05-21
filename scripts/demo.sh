#!/usr/bin/env bash
# scripts/demo.sh — end-to-end demonstration of one binary, three protocols.
#
# Builds the server, starts it in the background, and exercises:
#   - curl raw HTTP/JSON (Connect over HTTP/1.1, no SDK)
#   - buf curl in both Connect and gRPC modes (same endpoint)
#   - grpcurl with reflection (gRPC discoverability)
#   - the Go CLI client across the four RPC kinds
#
# Requires: bash, curl, buf, grpcurl, go.
set -euo pipefail

# --- Config -----------------------------------------------------------------
PORT="${PORT:-8080}"
BASE_URL="http://localhost:${PORT}"
TOKEN="${EXAMPLE_AUTH_TOKEN:-dev-token-please-change-me}"
export EXAMPLE_AUTH_TOKEN="$TOKEN"
export EXAMPLE_BASE_URL="$BASE_URL"

# --- Tool checks ------------------------------------------------------------
for tool in curl buf grpcurl go; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "ERROR: '$tool' not on PATH" >&2
    exit 1
  fi
done

# --- Helpers ----------------------------------------------------------------
step() { echo; echo "── [$1] $2"; }
run()  { echo "   \$ $*"; eval "$@"; }

# --- Server lifecycle -------------------------------------------------------
SERVER_PID=""
SERVER_LOG="${TMPDIR:-/tmp}/connect-dual-protocol-server.log"
cleanup() {
  if [[ -n "${SERVER_PID:-}" ]] && kill -0 "$SERVER_PID" 2>/dev/null; then
    echo
    echo "shutting down server gracefully..."
    kill -TERM "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
    echo "done. (server log: ${SERVER_LOG})"
  fi
}
trap cleanup EXIT

step "1/9" "building and starting server on :${PORT}..."
go build -o ./server ./cmd/server
ADDR=":${PORT}" ./server >"${SERVER_LOG}" 2>&1 &
SERVER_PID=$!

# Wait for /healthz to respond — gives the listener a moment to bind.
# stderr suppressed because the first iterations race the listener.
for _ in {1..20}; do
  if curl -sS -o /dev/null "${BASE_URL}/healthz" 2>/dev/null; then break; fi
  sleep 0.2
done

# --- Demo steps -------------------------------------------------------------

step "2/9" "Connect protocol — raw curl over HTTP/JSON, no SDK:"
run "curl -sS -X POST '${BASE_URL}/elven.example.v1.GreeterService/Greet' \\
     -H 'Content-Type: application/json' \\
     -H 'Authorization: Bearer ${TOKEN}' \\
     -d '{\"name\":\"Leo\",\"language\":\"pt-BR\"}'"
echo

step "3/9" "Connect protocol — buf curl (local schema):"
run "buf curl --protocol connect \\
     --schema . \\
     --header 'Authorization: Bearer ${TOKEN}' \\
     --data '{\"name\":\"Leo\",\"language\":\"pt-BR\"}' \\
     '${BASE_URL}/elven.example.v1.GreeterService/Greet'"
echo

step "4/9" "gRPC protocol — buf curl (HTTP/2 prior knowledge):"
run "buf curl --protocol grpc --http2-prior-knowledge \\
     --schema . \\
     --header 'Authorization: Bearer ${TOKEN}' \\
     --data '{\"name\":\"Leo\",\"language\":\"pt-BR\"}' \\
     '${BASE_URL}/elven.example.v1.GreeterService/Greet'"
echo

step "5/9" "gRPC reflection — grpcurl lists the service:"
# grpcurl uses gRPC reflection v1/v1alpha — both are registered server-side.
# It needs the auth header too because authn middleware wraps reflection.
run "grpcurl -plaintext -H 'Authorization: Bearer ${TOKEN}' localhost:${PORT} list"
echo

step "6/9" "Go client / Connect / unary:"
run "go run ./cmd/client connect greet --name=Leo --lang=pt-BR"

step "7/9" "Go client / gRPC / unary (same call site, different transport):"
run "go run ./cmd/client grpc greet --name=Leo --lang=pt-BR"

step "8/9" "Go client / Connect / server-streaming (5 messages, ~200ms apart):"
run "go run ./cmd/client connect stream --name=Leo --lang=pt-BR --count=5"

step "9/9" "Go client / Connect / bidi (3 round-trips, lockstep send/receive):"
run "go run ./cmd/client connect chat --names=Leo,Hugo,Ana --lang=pt-BR"
