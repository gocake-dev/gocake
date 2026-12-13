# scripts/env.sh: shared environment for local builds, tests, and linters.
# shellcheck shell=bash
# Sourced, not executed. Expects ROOT to be the repository root.

export GOCACHE="${GOCACHE:-$ROOT/.cache/go-build}"
if [ -z "${GOMODCACHE:-}" ]; then
  if [ -d "$ROOT/.cache/go-mod" ]; then
    export GOMODCACHE="$ROOT/.cache/go-mod"
  else
    _common_git="$(git -C "$ROOT" rev-parse --git-common-dir 2> /dev/null || true)"
    case "$_common_git" in
      /*) ;;
      *) [ -n "$_common_git" ] && _common_git="$ROOT/$_common_git" ;;
    esac
    if [ -n "$_common_git" ] && [ -d "$(dirname "$_common_git")/.cache/go-mod" ]; then
      _main_root="$(cd "$(dirname "$_common_git")" && pwd)"
      export GOMODCACHE="$_main_root/.cache/go-mod"
      unset _main_root
    else
      export GOMODCACHE="$ROOT/.cache/go-mod"
    fi
    unset _common_git
  fi
fi
export GOFLAGS="${GOFLAGS:--modcacherw}"
export GOPATH="${GOPATH:-$ROOT/.cache/gopath}"
export GOPROXY="${GOPROXY:-https://proxy.golang.org}"
export GOTOOLCHAIN="${GOTOOLCHAIN:-local}"

# Memory and concurrency defaults for Go builds, tests, and golangci-lint.
export GOMEMLIMIT="${GOMEMLIMIT:-3GiB}"
export GOMAXPROCS="${GOMAXPROCS:-4}"
export GOGC="${GOGC:-50}"
export GO_BUILD_PARALLEL="${GO_BUILD_PARALLEL:-2}"
export GO_TEST_PARALLEL="${GO_TEST_PARALLEL:-2}"
export LINT_CONCURRENCY="${LINT_CONCURRENCY:-2}"

# Worktree isolation defaults (set GOCAKE_WORKTREE_ID=wt<N> per parallel worktree).
export GOCAKE_WORKTREE_ID="${GOCAKE_WORKTREE_ID:-}"
if [ -n "$GOCAKE_WORKTREE_ID" ]; then
  export GOCAKE_TEST_DB_PREFIX="${GOCAKE_TEST_DB_PREFIX:-gocake_${GOCAKE_WORKTREE_ID}_}"
  export GOCAKE_DEV_COOKIE_SUFFIX="${GOCAKE_DEV_COOKIE_SUFFIX:-_${GOCAKE_WORKTREE_ID}}"
else
  export GOCAKE_TEST_DB_PREFIX="${GOCAKE_TEST_DB_PREFIX:-gocake_}"
fi

# Local database servers used by multi-dialect tests besides SQLite.
# Created by scripts/db-setup.sh; tests create and drop gocake_* databases.
export GOCAKE_DB_PASSWORD="${GOCAKE_DB_PASSWORD:-gocake}"
export GOCAKE_PG_HOST="${GOCAKE_PG_HOST:-127.0.0.1}"
export GOCAKE_PG_PORT="${GOCAKE_PG_PORT:-5432}"
export GOCAKE_MYSQL_HOST="${GOCAKE_MYSQL_HOST:-127.0.0.1}"
export GOCAKE_MYSQL_PORT="${GOCAKE_MYSQL_PORT:-3306}"
export GOCAKE_TEST_POSTGRES_URL="${GOCAKE_TEST_POSTGRES_URL:-postgres://gocake:${GOCAKE_DB_PASSWORD}@${GOCAKE_PG_HOST}:${GOCAKE_PG_PORT}}"
export GOCAKE_TEST_MYSQL_URL="${GOCAKE_TEST_MYSQL_URL:-mysql://gocake:${GOCAKE_DB_PASSWORD}@${GOCAKE_MYSQL_HOST}:${GOCAKE_MYSQL_PORT}}"

case ":${PATH}:" in
  *":${HOME}/go/bin:"*) ;;
  *) export PATH="$PATH:${HOME}/go/bin" ;;
esac
export GOLANGCI_LINT_CACHE="${GOLANGCI_LINT_CACHE:-$ROOT/.cache/golangci-lint}"
export HUGO_CACHEDIR="${HUGO_CACHEDIR:-$ROOT/.cache/hugo}"

# Optional dedicated Redis / Memcached instances for cache integration tests
# (started by scripts/cache-setup.sh).
export GOCAKE_TEST_REDIS_URL="${GOCAKE_TEST_REDIS_URL:-redis://127.0.0.1:6390/0}"
export GOCAKE_TEST_MEMCACHED="${GOCAKE_TEST_MEMCACHED:-127.0.0.1:11222}"
