#!/usr/bin/env bash
# Starts the server and requires /api/v1/health to answer within a time limit.
# A panic while the server wires itself up passes every test that does not build
# it, and a deferred shutdown can hang while unwinding, so "did it exit" is not
# enough.
#
#   scripts/ci/startup-smoke.sh ./prairie            a built binary
#   scripts/ci/startup-smoke.sh --image <reference>  a container image
#
# DATABASE_URL (an empty throwaway database), REDIS_URL and SECRET_KEY must be
# set. PORT (8080) and SMOKE_TIMEOUT (seconds, 180) are optional. The image runs
# on the host network, so the URLs may name 127.0.0.1 in both forms.
set -uo pipefail

: "${DATABASE_URL:?}" "${REDIS_URL:?}" "${SECRET_KEY:?}"
export PORT="${PORT:-8080}"
export GOTRACEBACK=all
timeout_s="${SMOKE_TIMEOUT:-180}"
url="http://127.0.0.1:${PORT}/api/v1/health"

usage() {
  echo "usage: $0 <server-binary> | --image <reference>" >&2
  exit 2
}

[[ $# -ge 1 ]] || usage
container=""
if [[ "$1" == "--image" ]]; then
  [[ $# -eq 2 ]] || usage
  container="prairie-startup-smoke-$$"
  command=(docker run --name "$container" --network host
    -e DATABASE_URL -e REDIS_URL -e SECRET_KEY -e PORT -e GOTRACEBACK "$2")
else
  command=("$@")
fi

healthy() {
  curl -fsS --max-time 5 "$url" >/dev/null 2>&1
}

if healthy; then
  echo "startup smoke: something already answers $url" >&2
  exit 2
fi

log="$(mktemp)"
"${command[@]}" >"$log" 2>&1 &
pid=$!

running() {
  kill -0 "$pid" 2>/dev/null
}

send() {
  if [[ -n "$container" ]]; then
    docker kill --signal="$1" "$container" >/dev/null 2>&1
  else
    kill -s "$1" "$pid" 2>/dev/null
  fi
}

# stop sends a signal, then kills a server that does not exit.
stop() {
  send "$1"
  for _ in $(seq 30); do
    running || return 0
    sleep 1
  done
  echo "startup smoke: the server ignored SIG$1 for 30s, killing it"
  send KILL
  [[ -z "$container" ]] || kill -s KILL "$pid" 2>/dev/null
}

cleanup() {
  if running; then
    stop KILL
  fi
  [[ -z "$container" ]] || docker rm -f "$container" >/dev/null 2>&1
  rm -f "$log"
}
trap cleanup EXIT

fail() {
  # SIGQUIT makes a Go server print every goroutine, which shows where a hung
  # start is stuck, including a panic still running its deferred calls.
  if running; then
    stop QUIT
  fi
  wait "$pid"
  status=$?
  echo "::group::server log"
  cat "$log"
  echo "::endgroup::"
  echo "--- panic text ---"
  # A panic that hangs in a deferred shutdown never prints its message; the
  # stack still names the call that panicked.
  grep -E -A20 '^(panic:|fatal error:)|^panic\(' "$log" | head -80 ||
    echo "none found in the log"
  echo "startup smoke FAILED: $1 (server exit status $status)" >&2
  exit 1
}

deadline=$((SECONDS + timeout_s))
until healthy; do
  running || fail "the server exited before $url answered"
  ((SECONDS < deadline)) || fail "$url did not answer within ${timeout_s}s"
  sleep 2
done
took=$((SECONDS - deadline + timeout_s))

# Work started after the listener must not take the server down straight away.
sleep 10
running && healthy || fail "the server stopped answering $url after it came up"

echo "startup smoke OK: $url answered after ${took}s"
stop TERM
exit 0
