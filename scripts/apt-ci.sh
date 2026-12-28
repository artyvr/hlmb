#!/usr/bin/env bash
# Bounded `apt-get update` + `apt-get install` for GitHub Actions runners.
#
# Why: bare `apt-get update` / `apt-get install` have no per-request HTTP(S) timeout
# and no hard process timeout, so a stalled Ubuntu mirror connection can hang a CI
# step for 15+ minutes until the entire job timeout (30-45 min) kills the runner.
# Here every request times out after 20s, each apt invocation is hard-capped with
# `timeout`, and transient failures/mirror stalls are retried up to 3 times.
set -euo pipefail

if [[ "$#" -lt 1 ]]; then
  echo "::error::apt-ci.sh requires at least one package name" >&2
  exit 2
fi

APT_OPTS=(
  -o "Acquire::http::Timeout=20"
  -o "Acquire::https::Timeout=20"
  -o "Acquire::Retries=3"
  -o "Dpkg::Options::=--force-confdef"
  -o "Dpkg::Options::=--force-confold"
)

run_bounded() {
  local cap="$1"
  shift
  # shellcheck disable=SC2086
  sudo timeout --kill-after=15s "$cap" env DEBIAN_FRONTEND=noninteractive "$@"
}

update_ok=0
for attempt in 1 2 3; do
  if run_bounded 4m apt-get update "${APT_OPTS[@]}"; then
    update_ok=1
    break
  fi
  echo "::warning::apt-get update attempt ${attempt}/3 failed or timed out" >&2
  sleep 10
done
if [[ "$update_ok" -ne 1 ]]; then
  echo "::error::apt-get update failed after 3 bounded attempts" >&2
  exit 1
fi

for attempt in 1 2 3; do
  if run_bounded 6m apt-get install -y --no-install-recommends "${APT_OPTS[@]}" "$@"; then
    exit 0
  fi
  echo "::warning::apt-get install attempt ${attempt}/3 failed or timed out (packages: $*)" >&2
  if [[ "$attempt" -lt 3 ]]; then
    run_bounded 2m dpkg --configure -a || true
    sleep 10
  fi
done

echo "::error::apt-get install failed after 3 bounded attempts: $*" >&2
exit 1
