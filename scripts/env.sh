# scripts/env.sh: shared environment for local builds, tests, and linters.
# Sourced, not executed. Expects ROOT to be the repository root.

export GOCACHE="$ROOT/.cache/go-build"
export GOMODCACHE="$ROOT/.cache/go-mod"
export GOFLAGS="-modcacherw"
export GOPATH="$ROOT/.cache/gopath"
export GOPROXY="${GOPROXY:-https://proxy.golang.org}"
export GOTOOLCHAIN="local"

# Memory and concurrency defaults for Go builds, tests, and golangci-lint.
export GOMEMLIMIT="${GOMEMLIMIT:-3GiB}"
export GOMAXPROCS="${GOMAXPROCS:-4}"
export GOGC="${GOGC:-50}"
export GO_BUILD_PARALLEL="${GO_BUILD_PARALLEL:-2}"
export GO_TEST_PARALLEL="${GO_TEST_PARALLEL:-2}"
export LINT_CONCURRENCY="${LINT_CONCURRENCY:-2}"

# Local database servers used by multi-dialect tests besides SQLite.
# Created by scripts/db-setup.sh; tests create and drop gocake_* databases.
export GOCAKE_DB_PASSWORD="${GOCAKE_DB_PASSWORD:-gocake}"
export GOCAKE_PG_HOST="${GOCAKE_PG_HOST:-127.0.0.1}"
export GOCAKE_PG_PORT="${GOCAKE_PG_PORT:-5432}"
export GOCAKE_MYSQL_HOST="${GOCAKE_MYSQL_HOST:-127.0.0.1}"
export GOCAKE_MYSQL_PORT="${GOCAKE_MYSQL_PORT:-3306}"
export GOCAKE_TEST_POSTGRES_URL="postgres://gocake:${GOCAKE_DB_PASSWORD}@${GOCAKE_PG_HOST}:${GOCAKE_PG_PORT}"
export GOCAKE_TEST_MYSQL_URL="mysql://gocake:${GOCAKE_DB_PASSWORD}@${GOCAKE_MYSQL_HOST}:${GOCAKE_MYSQL_PORT}"

export PATH="$PATH:${HOME}/go/bin"
export GOLANGCI_LINT_CACHE="$ROOT/.cache/golangci-lint"
export HUGO_CACHEDIR="$ROOT/.cache/hugo"

# Optional dedicated Redis / Memcached instances for cache integration tests
# (started by scripts/cache-setup.sh).
export GOCAKE_TEST_REDIS_URL="${GOCAKE_TEST_REDIS_URL:-redis://127.0.0.1:6390/0}"
export GOCAKE_TEST_MEMCACHED="${GOCAKE_TEST_MEMCACHED:-127.0.0.1:11222}"
