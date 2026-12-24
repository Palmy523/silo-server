#!/bin/sh
set -eu

SILO_WAIT_URL="${SILO_WAIT_URL:-http://silo:8080/api/v1/health}"
INTERVAL="${SILO_WAIT_INTERVAL_SEC:-2}"

echo "cloudflared: waiting for Silo at ${SILO_WAIT_URL}"
until curl -fsS "${SILO_WAIT_URL}" >/dev/null; do
  sleep "${INTERVAL}"
done
echo "cloudflared: Silo is up, starting tunnel"

exec cloudflared tunnel run
