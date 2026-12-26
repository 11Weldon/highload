#!/usr/bin/env bash
# Apache Bench load test: 1000+ RPS against /ingest (GET variant).
# Usage: ./loadtest/ab-ingest.sh <target-url> [seconds]
set -euo pipefail
URL="${1:?usage: ab-ingest.sh <url> [seconds]}"
SECS="${2:-300}"
CONC=100
POSTFILE="$(mktemp)"
printf 'timestamp=2026-01-01T00:00:00Z&cpu=45.5&rps=1000' > "$POSTFILE"
mkdir -p loadtest/out
ab -t "$SECS" -c "$CONC" "${URL%/}/ingest?cpu=45.5&rps=1000" 2>&1 | tee "loadtest/out/ab-$(date +%H%M%S).txt"
rm -f "$POSTFILE"
