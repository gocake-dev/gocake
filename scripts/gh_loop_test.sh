#!/usr/bin/env bash
# scripts/gh_loop_test.sh: automated tests for scripts/gh-loop.sh and scripts/verify.sh.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

# shellcheck disable=SC1091
. "$ROOT/scripts/env.sh"

PASS_COUNT=0
FAIL_COUNT=0
TEST_TMP=""

cleanup() {
  if [ -n "$TEST_TMP" ] && [ -d "$TEST_TMP" ]; then
    rm -rf "$TEST_TMP"
  fi
}
trap cleanup EXIT

pass() {
  PASS_COUNT=$((PASS_COUNT + 1))
  printf 'PASS  %s\n' "$1"
}

fail() {
  FAIL_COUNT=$((FAIL_COUNT + 1))
  printf 'FAIL  %s\n' "$1" >&2
}

assert_contains() {
  local haystack="$1" needle="$2" label="$3"
  if printf '%s' "$haystack" | grep -qF -- "$needle"; then
    pass "$label"
  else
    fail "$label (missing '$needle')"
    printf '--- output ---\n%s\n--------------\n' "$haystack" >&2
  fi
}

assert_not_contains() {
  local haystack="$1" needle="$2" label="$3"
  if printf '%s' "$haystack" | grep -qF -- "$needle"; then
    fail "$label (unexpected '$needle')"
    printf '--- output ---\n%s\n--------------\n' "$haystack" >&2
  else
    pass "$label"
  fi
}

echo "==> 1. Syntax, shellcheck, and help checks"
bash -n scripts/gh-loop.sh scripts/verify.sh scripts/env.sh scripts/gh_loop_test.sh
pass "bash -n syntax check"

if command -v shellcheck > /dev/null 2>&1; then
  shellcheck scripts/gh-loop.sh scripts/verify.sh scripts/env.sh scripts/gh_loop_test.sh
  pass "shellcheck clean"
else
  echo "SKIP  shellcheck not installed"
fi

./scripts/gh-loop.sh --help > /dev/null
./scripts/verify.sh --help > /dev/null
pass "--help exits 0"

echo "==> 2. Setting up isolated temporary git repository + mock gh"
TEST_TMP="$(cd "$(mktemp -d "${TMPDIR:-/tmp}/gh-loop-test-XXXXXX")" && pwd -P)"
mkdir -p "$TEST_TMP/bin" "$TEST_TMP/origin.git" "$TEST_TMP/repo" "$TEST_TMP/state"

git init --bare "$TEST_TMP/origin.git" > /dev/null 2>&1
git -C "$TEST_TMP/repo" init -b main > /dev/null 2>&1 || {
  git -C "$TEST_TMP/repo" init > /dev/null 2>&1
  git -C "$TEST_TMP/repo" symbolic-ref HEAD refs/heads/main
}
git -C "$TEST_TMP/repo" config user.email "ci@example.com"
git -C "$TEST_TMP/repo" config user.name "CI Runner"

mkdir -p "$TEST_TMP/repo/scripts"
cp "$ROOT/scripts/gh-loop.sh" "$ROOT/scripts/env.sh" "$TEST_TMP/repo/scripts/"
cp "$ROOT/.gitignore" "$TEST_TMP/repo/.gitignore"
cat > "$TEST_TMP/repo/go.mod" << 'EOF'
module example.com/mockrepo

go 1.27.0
EOF
cat > "$TEST_TMP/repo/AGENTS.md" << 'EOF'
# Test AGENTS
EOF
cat > "$TEST_TMP/repo/scripts/db-setup.sh" << 'EOF'
#!/usr/bin/env bash
exit 0
EOF
cat > "$TEST_TMP/repo/scripts/verify.sh" << 'EOF'
#!/usr/bin/env bash
echo "mock verify mode=${1:-quick} worktree=${GOCAKE_WORKTREE_ID:-unset}"
exit "${MOCK_VERIFY_RC:-0}"
EOF
chmod +x "$TEST_TMP/repo/scripts/gh-loop.sh" "$TEST_TMP/repo/scripts/verify.sh" "$TEST_TMP/repo/scripts/db-setup.sh"

git -C "$TEST_TMP/repo" add -A
git -C "$TEST_TMP/repo" commit -q -m "initial"
git -C "$TEST_TMP/repo" remote add origin "$TEST_TMP/origin.git"
git -C "$TEST_TMP/repo" push -q -u origin main

cat > "$TEST_TMP/issues.json" << 'EOF'
[
  {
    "number": 1,
    "state": "CLOSED",
    "title": "ci: bootstrap repo",
    "url": "https://example.com/issues/1",
    "body": "Initial setup",
    "labels": [{"name": "area:ci"}],
    "milestone": {"title": "v0.2.0"}
  },
  {
    "number": 10,
    "state": "OPEN",
    "title": "http: add streaming helper",
    "url": "https://example.com/issues/10",
    "body": "## Goal\nAdd streaming helper.\n\n## Dependencies\n- Blocked by: #1\n",
    "labels": [{"name": "status:ready"}, {"name": "area:http"}],
    "milestone": {"title": "v0.2.0"}
  },
  {
    "number": 11,
    "state": "OPEN",
    "title": "http: add second http task",
    "url": "https://example.com/issues/11",
    "body": "Blocked by: None",
    "labels": [{"name": "status:ready"}, {"name": "area:http"}],
    "milestone": {"title": "v0.2.0"}
  },
  {
    "number": 12,
    "state": "OPEN",
    "title": "jobs: worker queue",
    "url": "https://example.com/issues/12",
    "body": "Blocked by: #99",
    "labels": [{"name": "status:ready"}, {"name": "area:jobs"}],
    "milestone": {"title": "v0.2.0"}
  },
  {
    "number": 13,
    "state": "OPEN",
    "title": "mail: future milestone task",
    "url": "https://example.com/issues/13",
    "body": "Blocked by: None",
    "labels": [{"name": "status:ready"}, {"name": "area:mail"}],
    "milestone": {"title": "v0.3.0"}
  },
  {
    "number": 14,
    "state": "OPEN",
    "title": "auth: add OAuth2 PKCE",
    "url": "https://example.com/issues/14",
    "body": "Blocked by: None",
    "labels": [{"name": "status:ready"}, {"name": "area:auth"}],
    "milestone": {"title": "v0.2.0"}
  },
  {
    "number": 15,
    "state": "OPEN",
    "title": "realtime: sse endpoint",
    "url": "https://example.com/issues/15",
    "body": "Blocked by: None",
    "labels": [{"name": "status:ready"}, {"name": "area:realtime"}],
    "milestone": {"title": "v0.2.0"}
  },
  {
    "number": 98,
    "state": "OPEN",
    "title": "realtime: active in-progress lock",
    "url": "https://example.com/issues/98",
    "body": "In progress",
    "labels": [{"name": "status:in-progress"}, {"name": "area:realtime"}],
    "milestone": {"title": "v0.2.0"}
  },
  {
    "number": 99,
    "state": "OPEN",
    "title": "blocker issue still open",
    "url": "https://example.com/issues/99",
    "body": "Open blocker",
    "labels": [{"name": "status:triage"}, {"name": "area:jobs"}],
    "milestone": {"title": "v0.2.0"}
  }
]
EOF

cat > "$TEST_TMP/bin/gh" << 'EOF'
#!/usr/bin/env bash
set -euo pipefail
DATA="${MOCK_GH_ISSUES:?}"
LOG="${MOCK_GH_LOG:?}"
printf '%s\n' "$*" >> "$LOG"

sub="${1:-}"
action="${2:-}"
shift 2 || true

case "$sub:$action" in
  issue:view)
    num="${1:-}"
    jq -e --argjson n "$num" '.[] | select(.number == $n)' "$DATA"
    ;;
  issue:list)
    label="" state="open"
    while [ $# -gt 0 ]; do
      case "$1" in
        --label) label="$2"; shift ;;
        --state) state="$2"; shift ;;
        --limit|--json) shift ;;
      esac
      shift
    done
    jq --arg lbl "$label" --arg st "$state" '
      [ .[]
        | select(($st == "all") or (.state | ascii_downcase) == ($st | ascii_downcase))
        | select($lbl == "" or any(.labels[]?; .name == $lbl))
      ]' "$DATA"
    ;;
  issue:edit|issue:comment|issue:create|pr:create)
    echo "ok"
    ;;
  pr:view)
    exit 1
    ;;
  *)
    echo "mock gh unsupported: $sub $action $*" >&2
    exit 1
    ;;
esac
EOF
chmod +x "$TEST_TMP/bin/gh"

export MOCK_GH_ISSUES="$TEST_TMP/issues.json"
export MOCK_GH_LOG="$TEST_TMP/gh_calls.log"
: > "$MOCK_GH_LOG"

echo "==> 3. Testing auto dependency, milestone, area-lock, and cost-cap filtering"
auto_out="$(cd "$TEST_TMP/repo" && PATH="$TEST_TMP/bin:$PATH" ./scripts/gh-loop.sh auto --parallel 3 --milestone v0.2.0 --dry-run)"
assert_contains "$auto_out" "DISPATCH #10 areas=area:http" "auto dispatches ready #10 (closed blocker #1)"
assert_contains "$auto_out" "DISPATCH #14 areas=area:auth" "auto dispatches disjoint #14"
assert_contains "$auto_out" "SKIP #11 reason=area-lock:area:http" "auto skips #11 due to area:http lock"
assert_contains "$auto_out" "SKIP #12 reason=blocked-by:#99" "auto skips #12 due to open blocker #99"
assert_contains "$auto_out" "SKIP #13 reason=milestone" "auto skips #13 outside v0.2.0 milestone"
assert_contains "$auto_out" "SKIP #15 reason=area-lock:area:realtime" "auto skips #15 due to in-progress #98 area:realtime lock"

mkdir -p "$TEST_TMP/repo/.ralph"
printf '0.6000\n' > "$TEST_TMP/repo/.ralph/cost-total.txt"
set +e
(cd "$TEST_TMP/repo" && PATH="$TEST_TMP/bin:$PATH" RALPH_MAX_COST_USD=0.50 ./scripts/gh-loop.sh auto --dry-run > /dev/null 2>&1)
cost_rc=$?
set -e
if [ "$cost_rc" -eq 2 ]; then
  pass "auto enforces RALPH_MAX_COST_USD (exits 2)"
else
  fail "auto should exit 2 when RALPH_MAX_COST_USD exceeded (got $cost_rc)"
fi
rm -f "$TEST_TMP/repo/.ralph/cost-total.txt"

echo "==> 4. Testing run --dry-run worktree creation, .ralph/issue.md, sandbox settings, and teardown"
(cd "$TEST_TMP/repo" && PATH="$TEST_TMP/bin:$PATH" GOCAKE_HARNESS_DRY_RUN=1 ./scripts/gh-loop.sh run 10)
wt="$TEST_TMP/repo/.worktrees/issue-10"
if [ -d "$wt" ] && git -C "$TEST_TMP/repo" worktree list | grep -qF "$wt"; then
  pass "worktree .worktrees/issue-10 created"
else
  fail "worktree .worktrees/issue-10 missing"
fi
wt_branch="$(git -C "$wt" rev-parse --abbrev-ref HEAD)"
assert_contains "$wt_branch" "issue/10-http-add-streaming-helper" "worktree branch uses issue/<N>-<slug>"
assert_contains "$(cat "$wt/.ralph/issue.md")" "# Issue #10: http: add streaming helper" ".ralph/issue.md renders issue title"
assert_contains "$(cat "$wt/.ralph/issue.md")" "GOCAKE_TEST_DB_PREFIX=gocake_wt10_" ".ralph/issue.md includes worktree DB prefix"
if jq -e '.sandbox.enabled == true and .sandbox.failIfUnavailable == true and (.sandbox.network.allowedDomains | length == 0) and .sandbox.network.allowLocalBinding == true and (.sandbox.filesystem.denyRead | index("~/.config/gh") != null) and (.permissions.deny | index("Bash(gh:*)") != null)' "$wt/.ralph/settings.json" > /dev/null; then
  pass ".ralph/settings.json configures offline OS sandbox + gh credential isolation"
else
  fail ".ralph/settings.json missing expected sandbox/denial rules"
fi
assert_contains "$(cat "$wt/.ralph/iter-0.log")" "GOCAKE_WORKTREE_ID=wt10" ".ralph/iter-0.log exports GOCAKE_WORKTREE_ID=wt10"
assert_contains "$(cat "$wt/.ralph/iter-0.log")" "PORT=0" ".ralph/iter-0.log exports PORT=0"

if (cd "$TEST_TMP/repo" && PATH="$TEST_TMP/bin:$PATH" ./scripts/gh-loop.sh run 12 --dry-run > /dev/null 2>&1); then
  fail "run 12 should fail when blocked by open #99"
else
  pass "run 12 rejects open Blocked by #99"
fi

(cd "$TEST_TMP/repo" && ./scripts/gh-loop.sh teardown 10 --delete-branch)
if [ ! -d "$wt" ] && ! git -C "$TEST_TMP/repo" worktree list | grep -qF "issue-10" && ! git -C "$TEST_TMP/repo" show-ref --verify --quiet "refs/heads/$wt_branch"; then
  pass "teardown cleanly removes worktree and branch"
else
  fail "teardown left worktree or branch behind"
fi

echo "==> 5. Testing verification retry escalation (status:needs-human) and adversarial review PR flow"
cat > "$TEST_TMP/bin/mock-agent" << 'EOF'
#!/usr/bin/env bash
set -euo pipefail
cat > /dev/null
# Verify GitHub credentials are stripped from the sandboxed agent environment.
if [ -n "${GH_TOKEN:-}" ] || [ -n "${GITHUB_TOKEN:-}" ]; then
  echo "ERROR: GitHub credentials leaked into agent env" >&2
  exit 99
fi
state_dir="${MOCK_AGENT_STATE:?}"
mode="${GOCAKE_AGENT_MODE:-code}"
if [ "$mode" = "review" ]; then
  n=0
  [ -f "$state_dir/rev" ] && n="$(cat "$state_dir/rev")"
  n=$((n + 1))
  printf '%s' "$n" > "$state_dir/rev"
  case "${MOCK_REVIEW_MODE:-}" in
    no-verdict)
      printf 'Looks fine to me.\n'
      exit 0
      ;;
    malformed-verdict)
      printf 'No High/Medium issues.\nVERDICT: PASSED with notes\n'
      exit 0
      ;;
    two-verdicts)
      printf 'VERDICT: PASS\nOn reflection:\nVERDICT: PASS\n'
      exit 0
      ;;
    empty)
      exit 0
      ;;
    runner-fails)
      printf 'No High/Medium issues.\nVERDICT: PASS\n'
      exit 3
      ;;
    json-type-high-pass)
      printf '{"type":"result","result":"[HIGH] unresolved issue\\nVERDICT: PASS"}\n'
      exit 0
      ;;
    json-event-high-pass)
      printf '{"event":"result","result":{"response":"[HIGH] unresolved issue\\nVERDICT: PASS"}}\n'
      exit 0
      ;;
    json-type-two-verdicts)
      printf '{"type":"result","result":"VERDICT: PASS\\nVERDICT: PASS"}\n'
      exit 0
      ;;
    json-event-contradictory)
      printf '{"event":"result","result":{"response":"VERDICT: FAIL\\nVERDICT: PASS"}}\n'
      exit 0
      ;;
  esac
  if [ "$n" -eq 1 ]; then
    printf '[HIGH] Missing query context check\nVERDICT: FAIL\n'
  else
    printf 'No High/Medium issues.\nVERDICT: PASS\n'
  fi
  exit 0
fi
printf 'change %s\n' "$(date +%s)" >> feature.txt
git add feature.txt
git commit -q -m "agent work"
EOF
chmod +x "$TEST_TMP/bin/mock-agent"

mkdir -p "$TEST_TMP/agent-state-fail" "$TEST_TMP/agent-state-ok"
: > "$MOCK_GH_LOG"
set +e
(
  cd "$TEST_TMP/repo" &&
    PATH="$TEST_TMP/bin:$PATH" \
    GH_TOKEN="secret-should-be-stripped" \
    GITHUB_TOKEN="secret-should-be-stripped" \
    MOCK_AGENT_STATE="$TEST_TMP/agent-state-fail" \
    MOCK_VERIFY_RC=1 \
    GOCAKE_HARNESS_DRY_RUN=0 \
    GOCAKE_AGENT_CMD="$TEST_TMP/bin/mock-agent" \
    ./scripts/gh-loop.sh run 10 > /dev/null 2>&1
)
esc_rc=$?
set -e
if [ "$esc_rc" -ne 0 ] && grep -qF -- "--add-label status:needs-human" "$MOCK_GH_LOG" && grep -qF "issue comment 10" "$MOCK_GH_LOG"; then
  pass "3 consecutive verification failures escalate to status:needs-human with comment"
else
  fail "escalation to status:needs-human did not run as expected (rc=$esc_rc)"
fi
(cd "$TEST_TMP/repo" && ./scripts/gh-loop.sh teardown 10 --delete-branch)

: > "$MOCK_GH_LOG"
(
  cd "$TEST_TMP/repo" &&
    PATH="$TEST_TMP/bin:$PATH" \
    GH_TOKEN="secret-should-be-stripped" \
    GITHUB_TOKEN="secret-should-be-stripped" \
    MOCK_AGENT_STATE="$TEST_TMP/agent-state-ok" \
    MOCK_VERIFY_RC=0 \
    GOCAKE_HARNESS_DRY_RUN=0 \
    GOCAKE_AGENT_CMD="$TEST_TMP/bin/mock-agent" \
    ./scripts/gh-loop.sh run 10 > /dev/null 2>&1
)
gh_calls="$(cat "$MOCK_GH_LOG")"
assert_contains "$gh_calls" "pr create --base main --head issue/10-http-add-streaming-helper" "run opens PR after passing adversarial review fix cycle"
assert_contains "$gh_calls" "Closes #10" "PR body contains Closes #10"
assert_contains "$gh_calls" "issue edit 10 --remove-label status:in-progress --add-label status:in-review" "run updates labels to status:in-review"
if [ "$(cat "$TEST_TMP/agent-state-ok/rev")" = "2" ]; then
  pass "adversarial review triggered 1 fix cycle then passed"
else
  fail "expected 2 adversarial review passes, got $(cat "$TEST_TMP/agent-state-ok/rev" 2>/dev/null || echo 0)"
fi
(cd "$TEST_TMP/repo" && ./scripts/gh-loop.sh teardown 10 --delete-branch)

# The review gate fails closed: a runner failure or a missing, malformed, or
# repeated verdict never opens a PR, and the issue goes to status:needs-human.
for review_mode in no-verdict malformed-verdict two-verdicts empty runner-fails json-type-high-pass json-event-high-pass json-type-two-verdicts json-event-contradictory; do
  mkdir -p "$TEST_TMP/agent-state-$review_mode"
  : > "$MOCK_GH_LOG"
  set +e
  (
    cd "$TEST_TMP/repo" &&
      PATH="$TEST_TMP/bin:$PATH" \
      MOCK_AGENT_STATE="$TEST_TMP/agent-state-$review_mode" \
      MOCK_REVIEW_MODE="$review_mode" \
      MOCK_VERIFY_RC=0 \
      GOCAKE_HARNESS_DRY_RUN=0 \
      GOCAKE_AGENT_CMD="$TEST_TMP/bin/mock-agent" \
      ./scripts/gh-loop.sh run 10 > /dev/null 2>&1
  )
  closed_rc=$?
  set -e
  gh_calls="$(cat "$MOCK_GH_LOG")"
  if [ "$closed_rc" -ne 0 ]; then
    pass "review gate ($review_mode) fails the run"
  else
    fail "review gate ($review_mode) let the run succeed"
  fi
  assert_not_contains "$gh_calls" "pr create" "review gate ($review_mode) opens no PR"
  assert_contains "$gh_calls" "--add-label status:needs-human" "review gate ($review_mode) escalates to status:needs-human"
  (cd "$TEST_TMP/repo" && ./scripts/gh-loop.sh teardown 10 --delete-branch)
done

echo "==> 6. Testing audit --dry-run formatting"
cat > "$TEST_TMP/audit.json" << 'EOF'
[
  {"severity":"High","kind":"security","title":"sql: unsafe format","package":"database","detail":"Unescaped ident","remediation":"Quote ident"},
  {"severity":"Medium","kind":"bug","title":"jobs: retry off-by-one","package":"jobs","detail":"Skips final attempt","remediation":"Use <="},
  {"severity":"Low","kind":"bug","title":"cosmetic log","package":"core","detail":"Minor typo","remediation":"Fix typo"},
  {"severity":"High","kind":"security","title":"http: add streaming helper","package":"cakehttp","detail":"Duplicate title test","remediation":"N/A"}
]
EOF
audit_out="$(cd "$TEST_TMP/repo" && PATH="$TEST_TMP/bin:$PATH" GOCAKE_AUDIT_FIXTURE="$TEST_TMP/audit.json" ./scripts/gh-loop.sh audit --dry-run)"
assert_contains "$audit_out" "AUDIT_ISSUE [High] labels=type:security,status:triage,review:human title=sql: unsafe format" "audit emits High security issue"
assert_contains "$audit_out" "AUDIT_ISSUE [Medium] labels=bug,status:triage title=jobs: retry off-by-one" "audit emits Medium bug issue"
assert_not_contains "$audit_out" "cosmetic log" "audit ignores Low severity findings"
assert_not_contains "$audit_out" "title=http: add streaming helper" "audit skips duplicate open issue title"

echo "==> 7. Testing per-worktree DB isolation (concurrent Postgres & MySQL tests)"
if [ -n "${GOCAKE_TEST_POSTGRES_URL:-}" ] && [ -n "${GOCAKE_TEST_MYSQL_URL:-}" ]; then
  (GOCAKE_WORKTREE_ID=wt101 go test -count=1 ./database/typetest -run '^TestDriverSchema$' > "$TEST_TMP/db_wt101.log" 2>&1) &
  p1=$!
  (GOCAKE_WORKTREE_ID=wt102 go test -count=1 ./database/typetest -run '^TestDriverSchema$' > "$TEST_TMP/db_wt102.log" 2>&1) &
  p2=$!
  if wait "$p1" && wait "$p2"; then
    pass "concurrent Postgres/MySQL/SQLite runs (wt101 & wt102) succeeded without collision"
  else
    cat "$TEST_TMP/db_wt101.log" "$TEST_TMP/db_wt102.log" >&2 || true
    fail "concurrent Postgres/MySQL/SQLite runs failed"
  fi
else
  fail "GOCAKE_TEST_POSTGRES_URL / GOCAKE_TEST_MYSQL_URL not set"
fi

echo "==> 8. Running scripts/verify.sh quick smoke check"
if ./scripts/verify.sh quick; then
  pass "scripts/verify.sh quick passed"
else
  fail "scripts/verify.sh quick failed"
fi

echo
printf 'gh_loop_test.sh summary: %d passed, %d failed\n' "$PASS_COUNT" "$FAIL_COUNT"
[ "$FAIL_COUNT" -eq 0 ]
