#!/usr/bin/env bash
# scripts/cache-setup.sh: start the cache servers the Cache tests use.
#
# Operator-owned. Idempotent: a server already listening is left alone. Both
# are dedicated, memory-only instances on their own ports (see scripts/env.sh),
# separate from any Redis or Memcached the machine runs for other work.
set -u
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
. "$ROOT/scripts/env.sh"

listening() { nc -z 127.0.0.1 "$1" > /dev/null 2>&1; }

redis_port="${GOCAKE_TEST_REDIS_URL##*:}"
redis_port="${redis_port%%/*}"
memcached_port="${GOCAKE_TEST_MEMCACHED##*:}"
status=0

if ! listening "$redis_port"; then
  if command -v redis-server > /dev/null 2>&1; then
    redis-server --port "$redis_port" --bind 127.0.0.1 --save '' --appendonly no \
      --daemonize yes --logfile /dev/null --dir "${TMPDIR:-/tmp}" > /dev/null
  else
    echo "redis-server is not installed" >&2
    status=1
  fi
fi

if ! listening "$memcached_port"; then
  if command -v memcached > /dev/null 2>&1; then
    memcached -d -l 127.0.0.1 -p "$memcached_port" -U 0 -m 64
  else
    echo "memcached is not installed" >&2
    status=1
  fi
fi

sleep 1
listening "$redis_port" || { echo "Redis is not listening on $redis_port" >&2; status=1; }
listening "$memcached_port" || { echo "Memcached is not listening on $memcached_port" >&2; status=1; }
exit "$status"
