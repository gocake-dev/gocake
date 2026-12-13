#!/usr/bin/env bash
# scripts/verify.sh: the single definition of "is this tree good?"
#
# Usage:
#   scripts/verify.sh quick                 gofmt, build, vet, golangci-lint, db-check, fast unit tests
#   scripts/verify.sh lint                  golangci-lint only
#   scripts/verify.sh docs                  docscheck (pages/samples/packages/llms) + hugo + docscheck links
#   scripts/verify.sh acceptance [app [db]] black-box acceptance suites (blog, depot; sqlite, mysql, postgres)
#   scripts/verify.sh full                  quick + -race across 3 DBs + hygiene + acceptance + docs (+ vuln if installed)
#
# Exit status 0 means every step of the chosen mode passed. Machine-readable
# summary (summary.env) and report (report.md) are written to .ralph/verify,
# or to .cache/verify when .ralph is not writable.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 2

# shellcheck disable=SC1091
. "$ROOT/scripts/env.sh"

# Ensure dedicated cache test servers (Redis, Memcached) are up when available.
"$ROOT/scripts/cache-setup.sh" > /dev/null 2>&1 || true

MODULE="github.com/gocake-dev/gocake"
APPS="blog depot"
DBS="sqlite mysql postgres"

MODE="${1:-quick}"
case "$MODE" in
  quick | lint | docs | acceptance | full) ;;
  -h | --help | help)
    sed -n '2,15p' "$ROOT/scripts/verify.sh" | sed 's/^# \{0,1\}//'
    exit 0
    ;;
  *)
    echo "usage: scripts/verify.sh [quick|lint|docs|acceptance [app [db]]|full]" >&2
    exit 2
    ;;
esac

OUT="$ROOT/.ralph/verify"
if ! { mkdir -p "$OUT" && : > "$OUT/.write-test" && rm -f "$OUT/.write-test"; } 2> /dev/null; then
  OUT="$ROOT/.cache/verify"
  mkdir -p "$OUT"
fi

REPORT="$OUT/report.md"
SUMMARY="$OUT/summary.env"
if [ "$MODE" != full ]; then
  REPORT="$OUT/report-$MODE.md"
  SUMMARY="$OUT/summary-$MODE.env"
fi
: > "$REPORT"
: > "$SUMMARY.tmp"
mkdir -p "$OUT/bin"

set_gate() { printf '%s=%s\n' "$1" "$2" >> "$SUMMARY.tmp"; }

TIMEOUT_BIN="$(command -v timeout || command -v gtimeout || true)"
limit() { # seconds command...
  local secs="$1"
  shift
  if [ -n "$TIMEOUT_BIN" ]; then
    "$TIMEOUT_BIN" --kill-after=15 "$secs" "$@"
  else
    perl -e 'alarm shift; exec @ARGV or die "exec: $!"' "$secs" "$@"
  fi
}

step() {
  local name="$1"
  shift
  local log="$OUT/$name.log" start rc secs
  start="$(date +%s)"
  if "$@" > "$log" 2>&1; then
    rc=0
  else
    rc=$?
  fi
  secs=$(($(date +%s) - start))
  if [ "$rc" -eq 0 ]; then
    printf 'PASS  %-16s %ss\n' "$name" "$secs"
    printf -- '- PASS %s (%ss)\n' "$name" "$secs" >> "$REPORT"
  else
    printf 'FAIL  %-16s %ss (exit %s)\n' "$name" "$secs" "$rc"
    tail -n 30 "$log"
    {
      printf -- '- FAIL %s (exit %s). Last lines of output:\n\n```\n' "$name" "$rc"
      tail -n 45 "$log"
      printf '```\n\n'
    } >> "$REPORT"
  fi
  return "$rc"
}

gate() {
  local var="$1"
  shift
  if step "$@"; then
    set_gate "$var" pass
  else
    set_gate "$var" fail
    FAILED=1
  fi
}

# shellcheck disable=SC2329
go_files() {
  git ls-files -co --exclude-standard -- '*.go' 2> /dev/null |
    grep -vE '^(reference|\.cache|\.ralph|\.worktrees)/' |
    while IFS= read -r f; do
      [ -f "$f" ] && printf '%s\n' "$f"
    done || true
}

# shellcheck disable=SC2329
check_fmt() {
  local files unformatted
  files="$(go_files)"
  [ -n "$files" ] || return 0
  unformatted="$(printf '%s\n' "$files" | xargs gofmt -l 2>&1)"
  if [ -n "$unformatted" ]; then
    echo "These files need gofmt:"
    echo "$unformatted"
    return 1
  fi
}

# shellcheck disable=SC2329
check_build() { limit 900 go build -p "${GO_BUILD_PARALLEL:-2}" ./...; }
# shellcheck disable=SC2329
check_vet() { limit 900 go vet -p "${GO_BUILD_PARALLEL:-2}" ./...; }

# shellcheck disable=SC2329
check_lint() {
  command -v golangci-lint > /dev/null 2>&1 || {
    echo "golangci-lint is not installed"
    return 1
  }
  if [ -n "${VERIFY_LINT_PKGS:-}" ]; then
    # shellcheck disable=SC2086
    limit 1800 golangci-lint run --allow-parallel-runners --concurrency="${LINT_CONCURRENCY:-2}" $VERIFY_LINT_PKGS
  else
    limit 1800 golangci-lint run --allow-parallel-runners --concurrency="${LINT_CONCURRENCY:-2}" ./...
  fi
}

# shellcheck disable=SC2329
lint_base_ref() {
  if git rev-parse --verify --quiet origin/main > /dev/null 2>&1; then
    printf 'origin/main'
  elif git rev-parse --verify --quiet main > /dev/null 2>&1; then
    printf 'main'
  fi
}

# shellcheck disable=SC2329
touched_go_pkgs() {
  local base="$1" files="" dir dirs=""
  if [ -n "$base" ]; then
    files="$(git diff --name-only "$base" -- '*.go' 2> /dev/null || true)"
  fi
  files="$files"$'\n'"$(git ls-files -o --exclude-standard -- '*.go' 2> /dev/null || true)"
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    [ -f "$f" ] || continue
    case "$f" in
      reference/* | .cache/* | .ralph/* | .worktrees/* | acceptance/* | scripts/*) continue ;;
    esac
    dir="$(dirname "$f")"
    if [ "$dir" = "." ]; then
      dirs="$dirs"$'\n'"."
    else
      dirs="$dirs"$'\n'"./$dir"
    fi
  done << EOF
$files
EOF
  printf '%s\n' "$dirs" | grep -v '^$' | sort -u || true
}

# shellcheck disable=SC2329
check_lint_quick() {
  command -v golangci-lint > /dev/null 2>&1 || {
    echo "golangci-lint is not installed"
    return 1
  }
  if [ -n "${VERIFY_LINT_PKGS:-}" ]; then
    # shellcheck disable=SC2086
    limit 1800 golangci-lint run --allow-parallel-runners --concurrency="${LINT_CONCURRENCY:-2}" $VERIFY_LINT_PKGS
    return $?
  fi
  if [ "${VERIFY_LINT_ALL:-0}" = 1 ]; then
    limit 1800 golangci-lint run --allow-parallel-runners --concurrency="${LINT_CONCURRENCY:-2}" ./...
    return $?
  fi
  local base pkgs=""
  base="$(lint_base_ref)"
  pkgs="$(touched_go_pkgs "$base")"
  if [ -n "$pkgs" ]; then
    local rev_args=()
    [ -n "$base" ] && rev_args=(--new-from-rev="$base")
    # shellcheck disable=SC2086
    limit 1800 golangci-lint run --allow-parallel-runners --concurrency="${LINT_CONCURRENCY:-2}" ${rev_args[@]+"${rev_args[@]}"} $pkgs
  else
    # No Go files modified relative to base; run a fast smoke lint on core.
    limit 600 golangci-lint run --allow-parallel-runners --concurrency="${LINT_CONCURRENCY:-2}" ./core
  fi
}

# Verify local PostgreSQL and MySQL servers when configured in env.sh; never skip silently.
# shellcheck disable=SC2329
check_db() {
  local rc=0
  if [ -n "${GOCAKE_TEST_POSTGRES_URL:-}" ]; then
    if ! command -v psql > /dev/null 2>&1; then
      echo "GOCAKE_TEST_POSTGRES_URL is set but psql is not installed"
      rc=1
    else
      local pg_target="${GOCAKE_TEST_POSTGRES_URL%/}/postgres"
      if ! limit 15 psql "$pg_target" -Atc "select 1" > /dev/null 2>&1; then
        echo "PostgreSQL check failed for GOCAKE_TEST_POSTGRES_URL (run scripts/db-setup.sh)"
        rc=1
      fi
    fi
  fi
  if [ -n "${GOCAKE_TEST_MYSQL_URL:-}" ]; then
    if ! command -v mysql > /dev/null 2>&1; then
      echo "GOCAKE_TEST_MYSQL_URL is set but mysql is not installed"
      rc=1
    else
      local my_auth my_user my_pass my_hostport my_host my_port
      my_auth="${GOCAKE_TEST_MYSQL_URL#mysql://}"
      my_auth="${my_auth%%/*}"
      my_user="gocake"
      my_pass="${GOCAKE_DB_PASSWORD:-gocake}"
      my_hostport="$my_auth"
      case "$my_auth" in
        *@*)
          my_hostport="${my_auth##*@}"
          local creds="${my_auth%@*}"
          my_user="${creds%%:*}"
          case "$creds" in
            *:*) my_pass="${creds#*:}" ;;
          esac
          ;;
      esac
      my_host="${my_hostport%%:*}"
      my_port="${GOCAKE_MYSQL_PORT:-3306}"
      case "$my_hostport" in
        *:*) my_port="${my_hostport#*:}" ;;
      esac
      if ! limit 15 mysql --protocol=tcp -h "$my_host" -P "$my_port" -u "$my_user" -p"$my_pass" -N -e "select 1" > /dev/null 2>&1; then
        echo "MySQL check failed for GOCAKE_TEST_MYSQL_URL (run scripts/db-setup.sh)"
        rc=1
      fi
    fi
  fi
  return "$rc"
}

# shellcheck disable=SC2329
quick_packages() {
  if [ -n "${VERIFY_QUICK_PKGS:-}" ]; then
    printf '%s\n' "$VERIFY_QUICK_PKGS"
    return 0
  fi
  if [ "${VERIFY_QUICK_ALL:-0}" = 1 ]; then
    printf '%s\n' "./..."
    return 0
  fi
  # Fast unit test packages across the framework plus database/typetest (3-DB smoke).
  # Heavy multi-minute 3-DB suites (orm/*test, migrations/*test, database/{connection,expression,query,write}test)
  # run under full mode (-race across 3 DBs).
  go list ./... | grep -vE '^github\.com/gocake-dev/gocake/(orm/.+test|migrations/.+test|database/(connection|expression|query|write)test)$'
}

# shellcheck disable=SC2329
check_unit_fast() {
  local rc=0 pkgs
  pkgs="$(quick_packages)"
  [ -n "$pkgs" ] || return 0
  # shellcheck disable=SC2086
  if limit 2400 go test -p "${GO_TEST_PARALLEL:-2}" -timeout 20m -json $pkgs > "$OUT/unit.json" 2> "$OUT/unit.stderr"; then
    rc=0
  else
    rc=$?
  fi
  if [ "$rc" -ne 0 ]; then
    cat "$OUT/unit.stderr"
    echo "Failing tests:"
    jq -r 'select(.Action == "fail" and .Test != null) | "  " + .Package + " " + .Test' "$OUT/unit.json" 2> /dev/null | sort -u | head -n 40 || true
    echo
    jq -j 'select(.Action == "output" and (.Output | test("^(\\s*---\\s+FAIL|FAIL|panic:|\\s+\\S+\\.go:\\d+:)"))) | .Output' "$OUT/unit.json" 2> /dev/null | head -n 60 || true
  fi
  return "$rc"
}

# shellcheck disable=SC2329
check_race() {
  limit 3600 go test -p "${GO_TEST_PARALLEL:-2}" -timeout 25m -count=1 -race ./...
}

# shellcheck disable=SC2329
check_hygiene() {
  local bad=0 hits
  local scope=(--include='*.go' --exclude-dir=reference --exclude-dir=acceptance --exclude-dir=scripts
    --exclude-dir=.cache --exclude-dir=.git --exclude-dir=.ralph --exclude-dir=.worktrees)

  hits="$(grep -rnE "${scope[@]}" '(//|/\*).*(TODO|FIXME|XXX)([^A-Za-z]|$)' . 2> /dev/null | head -n 30 || true)"
  if [ -n "$hits" ]; then
    echo "Placeholder comments found:"
    echo "$hits"
    bad=1
  fi

  hits="$(grep -rnE "${scope[@]}" 'panic\(.*([Nn]ot (yet )?implemented|[Uu]nimplemented|[Nn]ot supported yet)' . 2> /dev/null | head -n 30 || true)"
  if [ -n "$hits" ]; then
    echo "Stubbed code paths found:"
    echo "$hits"
    bad=1
  fi

  hits="$(grep -rnE "${scope[@]}" '[^A-Za-z_]t\.(Skip|Skipf|SkipNow)\(' . 2> /dev/null | head -n 30 || true)"
  if [ -n "$hits" ]; then
    echo "Skipped tests found (DB tests must fail instead of skipping):"
    echo "$hits"
    bad=1
  fi

  if ! head -n 1 go.mod | grep -qx "module $MODULE"; then
    echo "go.mod must declare 'module $MODULE'"
    bad=1
  fi

  hits="$(git ls-files -co --exclude-standard 2> /dev/null | grep -vE '^(reference|\.cache|\.ralph|\.worktrees)/' |
    xargs grep -nIE '/Users/[A-Za-z]|/home/[a-z][a-z0-9_-]*/|C:\\\\Users' 2> /dev/null | head -n 20 || true)"
  if [ -n "$hits" ]; then
    echo "Absolute home-directory paths found:"
    echo "$hits"
    bad=1
  fi
  return "$bad"
}

# shellcheck disable=SC2329
check_vuln() {
  command -v govulncheck > /dev/null 2>&1 || return 0
  local db_args=()
  [ -n "${GOVULNDB:-}" ] && db_args=(-db "$GOVULNDB")
  limit 900 govulncheck ${db_args[@]+"${db_args[@]}"} ./...
}

upper() { printf '%s' "$1" | tr '[:lower:]-' '[:upper:]_'; }

count_tests() {
  jq -r --arg a "$2" 'select(.Test != null and (.Test | contains("/") | not) and .Action == $a) | .Test' \
    "$1" 2> /dev/null | sort -u | wc -l | tr -d ' '
}

ACCEPT_PASSED=0
ACCEPT_TOTAL=0

run_acceptance() {
  local app="$1" db_kind="$2" json rc total passed failed skipped var
  json="$OUT/acceptance-$app-$db_kind.json"
  var="ACCEPTANCE_$(upper "$app")_$(upper "$db_kind")"
  if (cd "acceptance/$app" && ACCEPTANCE_DB="$db_kind" limit 1800 go test -count=1 -json -timeout 25m .) > "$json" 2> "$OUT/acceptance-$app-$db_kind.stderr"; then
    rc=0
  else
    rc=$?
  fi
  total="$(cd "acceptance/$app" && go test -list '.*' . 2> /dev/null | grep -c '^Test' || true)"
  passed="$(count_tests "$json" pass)"
  failed="$(count_tests "$json" fail)"
  skipped="$(count_tests "$json" skip)"
  ACCEPT_PASSED=$((ACCEPT_PASSED + passed))
  ACCEPT_TOTAL=$((ACCEPT_TOTAL + total))
  set_gate "${var}_PASSED" "$passed"
  set_gate "${var}_TOTAL" "$total"

  if [ "$rc" -eq 0 ] && [ "$failed" -eq 0 ] && [ "$skipped" -eq 0 ] && [ "$passed" -eq "$total" ] && [ "$passed" -gt 0 ]; then
    set_gate "$var" pass
    printf 'PASS  %-16s %s of %s tests\n' "$app/$db_kind" "$passed" "$total"
    printf -- '- PASS acceptance:%s:%s: %s of %s tests pass\n' "$app" "$db_kind" "$passed" "$total" >> "$REPORT"
    return 0
  fi

  set_gate "$var" fail
  printf 'FAIL  %-16s %s of %s tests pass\n' "$app/$db_kind" "$passed" "$total"
  {
    printf -- '- FAIL acceptance:%s:%s: %s of %s tests pass, %s fail, %s skipped\n\n' "$app" "$db_kind" "$passed" "$total" "$failed" "$skipped"
    if [ $((passed + failed)) -eq 0 ]; then
      printf '  The suite could not start. Output:\n\n```\n'
      jq -j 'select(.Test == null and .Action == "output") | .Output' "$json" 2> /dev/null | tail -n 12 || true
      tail -n 8 "$OUT/acceptance-$app-$db_kind.stderr" 2> /dev/null || true
      printf '```\n\n'
    else
      local failing
      failing="$(jq -r 'select(.Test != null and (.Test | contains("/") | not) and .Action == "fail") | .Test' "$json" | sort -u)"
      printf '  Failing tests: %s\n\n' "$(printf '%s' "$failing" | tr '\n' ' ' | cut -c1-1500)"
    fi
  } >> "$REPORT"
  return 1
}

# shellcheck disable=SC2329
build_docscheck() {
  if [ -x "$OUT/bin/docscheck" ] && [ "$OUT/bin/docscheck" -nt "$ROOT/scripts/docscheck/main.go" ]; then
    return 0
  fi
  go -C "$ROOT/scripts/docscheck" build -o "$OUT/bin/docscheck" .
}

# shellcheck disable=SC2329
docs_build() {
  command -v hugo > /dev/null 2>&1 || {
    echo "hugo is not installed"
    return 1
  }
  [ -d docs/content ] || {
    echo "docs/content is missing"
    return 1
  }
  rm -rf "$OUT/site"
  limit 600 hugo --source docs --destination "$OUT/site" --baseURL / --logLevel warn
}

run_docs() {
  step docscheck:build build_docscheck || {
    FAILED=1
    return 1
  }
  gate DOCS_TEST docs:test go -C "$ROOT/scripts/docscheck" test -race -count=1 ./...
  gate DOCS_PAGES docs:pages "$OUT/bin/docscheck" pages
  gate DOCS_SAMPLES docs:samples "$OUT/bin/docscheck" samples
  gate DOCS_PACKAGES docs:packages "$OUT/bin/docscheck" packages
  if step docs:build docs_build; then
    set_gate DOCS_BUILD pass
    gate DOCS_LLMS docs:llms "$OUT/bin/docscheck" llms "$OUT/site" --check-root
    gate DOCS_LINKS docs:links "$OUT/bin/docscheck" links "$OUT/site"
  else
    set_gate DOCS_BUILD fail
    set_gate DOCS_LLMS fail
    set_gate DOCS_LINKS fail
    FAILED=1
  fi
  if [ "${VERIFY_DOCS_WALKTHROUGH:-0}" = 1 ]; then
    gate DOCS_WALKTHROUGH docs:walkthrough limit 1200 "$OUT/bin/docscheck" walkthrough
  fi
}

run_quick() {
  QUICK=fail
  if step gofmt check_fmt &&
    step build check_build &&
    step vet check_vet &&
    step lint check_lint_quick &&
    step db-check check_db &&
    step unit-tests check_unit_fast; then
    QUICK=pass
  fi
  set_gate QUICK "$QUICK"
  [ "$QUICK" = pass ]
}

FAILED=0
case "$MODE" in
  quick)
    run_quick || FAILED=1
    ;;
  lint)
    gate LINT lint check_lint
    ;;
  docs)
    run_docs
    ;;
  acceptance)
    gate DB_CHECK db-check check_db
    for app in ${2:-$APPS}; do
      for db in ${3:-$DBS}; do
        run_acceptance "$app" "$db" || FAILED=1
      done
    done
    ;;
  full)
    run_quick || FAILED=1
    if [ "$QUICK" = pass ]; then
      gate RACE race-tests check_race
    else
      set_gate RACE skipped
      FAILED=1
    fi
    gate HYGIENE hygiene check_hygiene
    if command -v govulncheck > /dev/null 2>&1; then
      gate VULN vuln check_vuln
    else
      set_gate VULN skipped
    fi
    for app in $APPS; do
      for db in $DBS; do
        run_acceptance "$app" "$db" || FAILED=1
      done
    done
    run_docs
    ;;
esac

RESULT=pass
[ "$FAILED" -eq 0 ] || RESULT=fail
{
  printf 'MODE=%s\n' "$MODE"
  cat "$SUMMARY.tmp"
  printf 'ACCEPT_PASSED=%s\nACCEPT_TOTAL=%s\nRESULT=%s\n' "$ACCEPT_PASSED" "$ACCEPT_TOTAL" "$RESULT"
} > "$SUMMARY"
[ "$MODE" = full ] && cp "$SUMMARY" "$OUT/summary-full.env"
rm -f "$SUMMARY.tmp"

printf '\nverify %s: %s (report: %s)\n' "$MODE" "$RESULT" "${REPORT#"$ROOT"/}"
exit "$FAILED"
