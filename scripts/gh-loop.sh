#!/usr/bin/env bash
# scripts/gh-loop.sh: worktree-isolated GitHub issue implementation harness for gocake.
#
# Usage:
#   ./scripts/gh-loop.sh run <issue-number> [--dry-run] [--teardown]
#   ./scripts/gh-loop.sh auto [--parallel K] [--milestone M] [--dry-run]
#   ./scripts/gh-loop.sh audit [--dry-run]
#   ./scripts/gh-loop.sh teardown <issue-number> [--delete-branch]
#   ./scripts/gh-loop.sh --help
#
# Subcommands:
#   run <N>         Fetch issue #N (outside sandbox), create .worktrees/issue-<N>
#                   on branch issue/<N>-<slug>, write .ralph/issue.md and sandbox
#                   settings, run offline coding agent + scripts/verify.sh (up to 3
#                   cycles before labeling status:needs-human), run independent
#                   adversarial review (up to 2 fix cycles), push, and open a PR.
#   auto            Query status:ready issues, filter out open "Blocked by: #X"
#                   dependencies, lock by area:* label, enforce RALPH_MAX_COST_USD,
#                   and dispatch up to K concurrent worktrees.
#   audit           Run a read-only security + Go idiom + 3-DB portability audit on
#                   main and file High/Medium findings as type:security / bug issues.
#   teardown <N>    Remove .worktrees/issue-<N> cleanly (with --delete-branch to also
#                   remove local issue/<N>-* branches).
#
# Environment:
#   GOCAKE_AGENT_CMD        Agent runner executable (required unless --dry-run; no default).
#                           It runs in the worktree, reads the prompt on stdin, and writes
#                           its transcript to stdout. It must enforce the sandbox policy in
#                           $GOCAKE_SANDBOX_SETTINGS and may honor $GOCAKE_AGENT_MODE
#                           (code|review|audit), $GOCAKE_AGENT_MODEL, $GOCAKE_AGENT_EFFORT,
#                           $GOCAKE_AGENT_TOOLS, and $GOCAKE_AGENT_TIMEOUT (seconds).
#   RALPH_MODEL             Model override exported to the runner as GOCAKE_AGENT_MODEL
#   RALPH_EFFORT            Effort override exported to the runner as GOCAKE_AGENT_EFFORT
#   RALPH_TOOLS             Tool allowlist exported to the runner as GOCAKE_AGENT_TOOLS
#   RALPH_MAX_COST_USD      Cumulative cost budget cap in USD (exit 2 when reached)
#   RALPH_ITER_TIMEOUT      Timeout in seconds per agent run (default: 3600)
#   RALPH_MAX_RETRIES       Verification cycles before escalating to needs-human (default: 3)
#   RALPH_REVIEW_RETRIES    Adversarial review fix cycles before escalating (default: 2)
#   GOCAKE_VERIFY_MODE      Verification mode run after coding (default: full)
#   GOCAKE_WORKTREE_DIR     Directory for worktrees (default: <repo>/.worktrees)
#   GOCAKE_BASE_BRANCH      Base ref for new issue branches (default: origin/main or main)
#   GOCAKE_HARNESS_DRY_RUN  Set to 1 to enable dry-run mode globally

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
if git -C "$REPO_ROOT" rev-parse --show-toplevel > /dev/null 2>&1; then
  REPO_ROOT="$(git -C "$REPO_ROOT" rev-parse --show-toplevel)"
fi

WORKTREE_BASE="${GOCAKE_WORKTREE_DIR:-$REPO_ROOT/.worktrees}"
ROOT_STATE="$REPO_ROOT/.ralph"
AGENT_CMD="${GOCAKE_AGENT_CMD:-${RALPH_RUNNER:-}}"
MODEL="${RALPH_MODEL:-}"
EFFORT="${RALPH_EFFORT:-}"
MAX_COST_USD="${RALPH_MAX_COST_USD:-}"
ITER_TIMEOUT="${RALPH_ITER_TIMEOUT:-3600}"
MAX_VERIFY_RETRIES="${RALPH_MAX_RETRIES:-3}"
MAX_REVIEW_RETRIES="${RALPH_REVIEW_RETRIES:-2}"
VERIFY_MODE="${GOCAKE_VERIFY_MODE:-full}"
TOOLS="${RALPH_TOOLS:-}"
DRY_RUN="${GOCAKE_HARNESS_DRY_RUN:-0}"

usage() {
  sed -n '2,43p' "$SCRIPT_DIR/gh-loop.sh" | sed 's/^# \{0,1\}//'
}

die() {
  printf 'gh-loop.sh: %s\n' "$*" >&2
  exit 1
}

log() {
  printf '%s [gh-loop] %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$*" >&2
}

require_tools() {
  local tool
  for tool in "$@"; do
    command -v "$tool" > /dev/null 2>&1 || die "missing required tool: $tool"
  done
}

# require_agent_cmd fails unless a runnable agent command is configured. The
# harness ships no default runner: point GOCAKE_AGENT_CMD at an executable (or
# a wrapper script around your coding agent) that honors the contract in the
# header of this file.
require_agent_cmd() {
  [ "$DRY_RUN" != 1 ] || return 0
  [ -n "$AGENT_CMD" ] || die "GOCAKE_AGENT_CMD is not set: point it at your agent runner executable (see --help), or pass --dry-run"
  command -v "$AGENT_CMD" > /dev/null 2>&1 || die "agent runner not found or not executable: $AGENT_CMD (GOCAKE_AGENT_CMD)"
}

TIMEOUT_BIN="$(command -v timeout || command -v gtimeout || true)"
with_timeout() {
  local secs="$1"
  shift
  if [ -n "$TIMEOUT_BIN" ]; then
    "$TIMEOUT_BIN" --signal=TERM --kill-after=30 "$secs" "$@"
  else
    perl -e 'alarm shift; exec @ARGV or die "exec: $!"' "$secs" "$@"
  fi
}

cost_total() {
  local file="$ROOT_STATE/cost-total.txt"
  if [ -f "$file" ]; then
    awk 'NR == 1 { printf "%.4f", $1 + 0; found = 1 } END { if (!found) print "0.0000" }' "$file"
  else
    printf '0.0000'
  fi
}

add_cost() {
  local delta="${1:-0}" cur next lockdir
  [ -n "$delta" ] || delta="0"
  mkdir -p "$ROOT_STATE"
  lockdir="$ROOT_STATE/.cost.lock"
  local tries=0
  while ! mkdir "$lockdir" 2> /dev/null; do
    tries=$((tries + 1))
    [ "$tries" -lt 100 ] || break
    sleep 0.05
  done
  cur="$(cost_total)"
  next="$(awk -v a="$cur" -v b="$delta" 'BEGIN { printf "%.4f", a + b }')"
  printf '%s\n' "$next" > "$ROOT_STATE/cost-total.txt"
  rmdir "$lockdir" 2> /dev/null || true
}

check_cost_budget() {
  [ -n "$MAX_COST_USD" ] || return 0
  local cur
  cur="$(cost_total)"
  if awk -v cur="$cur" -v cap="$MAX_COST_USD" 'BEGIN { exit !(cur >= cap) }'; then
    log "Cost budget cap reached: \$$cur >= \$$MAX_COST_USD (RALPH_MAX_COST_USD)"
    return 2
  fi
  return 0
}

slugify() {
  local s
  s="$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]' | sed -E 's/[^a-z0-9]+/-/g; s/^-+//; s/-+$//' | cut -c1-40 | sed 's/-$//')"
  [ -n "$s" ] || s="issue"
  printf '%s' "$s"
}

resolve_base_ref() {
  if [ -n "${GOCAKE_BASE_BRANCH:-}" ]; then
    printf '%s' "$GOCAKE_BASE_BRANCH"
    return 0
  fi
  if git -C "$REPO_ROOT" show-ref --verify --quiet refs/remotes/origin/main; then
    printf 'origin/main'
  elif git -C "$REPO_ROOT" show-ref --verify --quiet refs/heads/main; then
    printf 'main'
  else
    git -C "$REPO_ROOT" rev-parse --abbrev-ref HEAD
  fi
}

base_branch_name() {
  local ref="$1"
  ref="${ref#origin/}"
  printf '%s' "$ref"
}

extract_blockers() {
  # Parse "Blocked by: #3, #5" lines (ignoring None / N/A) into space-separated issue numbers.
  local body="$1"
  printf '%s\n' "$body" |
    grep -iE 'blocked[[:space:]]+by[[:space:]]*:?' |
    grep -oE '#[0-9]+' |
    tr -d '#' |
    sort -u || true
}

extract_areas() {
  # Reads issue JSON on stdin; emits one area:* label per line.
  jq -r '.labels[]?.name // empty' | grep '^area:' | sort -u || true
}

ensure_worktree_excludes() {
  local wt="$1" git_dir exclude_file
  git_dir="$(git -C "$wt" rev-parse --git-dir)"
  case "$git_dir" in
    /*) ;;
    *) git_dir="$wt/$git_dir" ;;
  esac
  exclude_file="$git_dir/info/exclude"
  mkdir -p "$(dirname "$exclude_file")"
  touch "$exclude_file"
  for pattern in '/.ralph/' '/.cache/' '/tmp/'; do
    if ! grep -qxF "$pattern" "$exclude_file" 2> /dev/null; then
      printf '%s\n' "$pattern" >> "$exclude_file"
    fi
  done
}

export_worktree_env() {
  local wt="$1" issue_num="$2"
  export GOCAKE_WORKTREE_ID="wt${issue_num}"
  export GOCAKE_TEST_DB_PREFIX="gocake_wt${issue_num}_"
  export GOCAKE_DEV_COOKIE_SUFFIX="_wt${issue_num}"
  export PORT="0"
  mkdir -p "$wt/tmp" "$wt/.cache"
  export TMPDIR="$wt/tmp"
  export GOCACHE="${GOCACHE:-$wt/.cache/go-build}"
  if [ -z "${GOMODCACHE:-}" ]; then
    if [ -d "$REPO_ROOT/.cache/go-mod" ]; then
      export GOMODCACHE="$REPO_ROOT/.cache/go-mod"
    else
      export GOMODCACHE="$wt/.cache/go-mod"
    fi
  fi
  if [ -z "${GOPATH:-}" ]; then
    if [ -d "$REPO_ROOT/.cache/gopath" ]; then
      export GOPATH="$REPO_ROOT/.cache/gopath"
    else
      export GOPATH="$wt/.cache/gopath"
    fi
  fi
  export GOLANGCI_LINT_CACHE="${GOLANGCI_LINT_CACHE:-$wt/.cache/golangci-lint}"
  export HUGO_CACHEDIR="${HUGO_CACHEDIR:-$wt/.cache/hugo}"
  if [ -f "$wt/scripts/env.sh" ]; then
    # shellcheck disable=SC1091
    ROOT="$wt" . "$wt/scripts/env.sh"
  fi
}

write_sandbox_settings() {
  local wt="$1" out_file="$2" mode="${3:-code}" areas_csv="${4:-}"
  local goroot protected_paths="scripts/gh-loop.sh scripts/verify.sh scripts/env.sh scripts/db-setup.sh scripts/cache-setup.sh .github .golangci.yml"
  goroot="$(go env GOROOT)"
  # If the issue itself owns area:ci, allow edits to CI/harness files while keeping .ralph protected.
  case ",$areas_csv," in
    *,area:ci,*) protected_paths="" ;;
  esac

  if [ "$mode" = "review" ] || [ "$mode" = "audit" ]; then
    jq -n --arg root "$wt" --arg goroot "$goroot" '
      {
        autoMemoryEnabled: false,
        permissions: {
          allow: [
            "Bash",
            "Read(/" + $root + "/**)",
            "Read(/" + $goroot + "/**)",
            "Grep", "Glob"
          ],
          deny: [
            "Edit", "Write", "WebFetch", "WebSearch",
            "Bash(gh:*)", "Bash(git push:*)", "Bash(git commit:*)"
          ]
        },
        sandbox: {
          enabled: true,
          failIfUnavailable: true,
          autoAllowBashIfSandboxed: true,
          allowUnsandboxedCommands: false,
          network: { allowedDomains: [], allowLocalBinding: true },
          filesystem: {
            denyWrite: [$root],
            denyRead: ["~/.ssh", "~/.aws", "~/.gnupg", "~/.netrc", "~/.config/gh", "~/.docker", "~/.kube"]
          }
        }
      }' > "$out_file"
    return 0
  fi

  jq -n --arg root "$wt" --arg goroot "$goroot" --arg protected "$protected_paths" '
    ($protected | split(" ") | map(select(length > 0))) as $paths
    | {
        autoMemoryEnabled: false,
        permissions: {
          allow: [
            "Bash",
            "Edit(/" + $root + "/**)",
            "Read(/" + $root + "/**)",
            "Read(/" + $goroot + "/**)",
            "Grep", "Glob",
            "Agent", "Task"
          ],
          deny: (
            ["WebFetch", "WebSearch", "Bash(gh:*)", "Bash(git push:*)"]
            + ($paths | map("Edit(/" + $root + "/" + . + ")", "Edit(/" + $root + "/" + . + "/**)"))
            + ["Edit(/" + $root + "/.ralph/**)"]
          )
        },
        sandbox: {
          enabled: true,
          failIfUnavailable: true,
          autoAllowBashIfSandboxed: true,
          allowUnsandboxedCommands: false,
          network: { allowedDomains: [], allowLocalBinding: true },
          filesystem: {
            denyWrite: (($paths | map($root + "/" + .)) + [$root + "/.ralph"]),
            denyRead: ["~/.ssh", "~/.aws", "~/.gnupg", "~/.netrc", "~/.config/gh", "~/.docker", "~/.kube"]
          }
        }
      }' > "$out_file"
}

render_issue_md() {
  local wt="$1" issue_json="$2" branch="$3" base_ref="$4"
  local num title url state milestone labels body
  num="$(printf '%s' "$issue_json" | jq -r '.number')"
  title="$(printf '%s' "$issue_json" | jq -r '.title // ""')"
  url="$(printf '%s' "$issue_json" | jq -r '.url // ""')"
  state="$(printf '%s' "$issue_json" | jq -r '.state // "OPEN"')"
  milestone="$(printf '%s' "$issue_json" | jq -r '.milestone.title // "None"')"
  labels="$(printf '%s' "$issue_json" | jq -r '[.labels[]?.name] | join(", ")')"
  body="$(printf '%s' "$issue_json" | jq -r '.body // ""')"

  # shellcheck disable=SC2016
  {
    printf '# Issue #%s: %s\n\n' "$num" "$title"
    printf -- '- **State:** %s\n' "$state"
    [ -n "$url" ] && printf -- '- **URL:** %s\n' "$url"
    printf -- '- **Milestone:** %s\n' "$milestone"
    printf -- '- **Labels:** %s\n' "${labels:-none}"
    printf -- '- **Branch:** `%s` (base: `%s`)\n' "$branch" "$base_ref"
    printf -- '- **Worktree ID:** `wt%s` (`GOCAKE_TEST_DB_PREFIX=gocake_wt%s_`, `PORT=0`)\n\n' "$num" "$num"
    printf '## Issue Specification\n\n%s\n\n' "$body"
    printf '## Operational Rules\n\n'
    printf -- '- Follow `AGENTS.md` and `specs/` conventions.\n'
    printf -- '- You are running offline inside an OS sandbox with zero `gh` credentials or internet access.\n'
    printf -- '- Run `scripts/verify.sh quick` during iteration and ensure `gofmt`, `go vet`, `golangci-lint`, and tests pass across SQLite/PostgreSQL/MySQL.\n'
    printf -- '- Commit verified changes on `%s`; never run `git push` or `gh`.\n' "$branch"
  } > "$wt/.ralph/issue.md"
}

run_agent_in_sandbox() {
  local wt="$1" settings="$2" prompt_file="$3" log_file="$4" mode="${5:-code}"
  local err_file="${log_file%.log}.stderr" json_file="${log_file%.log}.jsonl"
  local rc=0 cost="0"

  if [ "$DRY_RUN" = 1 ]; then
    {
      printf '[DRY-RUN] agent (%s) cwd=%s settings=%s cmd=%s\n' "$mode" "$wt" "$settings" "${AGENT_CMD:-<unset>}"
      printf '[DRY-RUN] env: GOCAKE_WORKTREE_ID=%s GOCAKE_TEST_DB_PREFIX=%s PORT=%s TMPDIR=%s\n' \
        "${GOCAKE_WORKTREE_ID:-}" "${GOCAKE_TEST_DB_PREFIX:-}" "${PORT:-}" "${TMPDIR:-}"
    } > "$log_file"
    return 0
  fi

  check_cost_budget || return $?

  (
    cd "$wt" || exit 1
    export ROOT="$wt"
    unset GH_TOKEN GITHUB_TOKEN GH_ENTERPRISE_TOKEN GITHUB_PAT
    export GH_CONFIG_DIR="$wt/.ralph/no-gh"
    export GOCAKE_SANDBOX_SETTINGS="$settings"
    export GOCAKE_AGENT_MODE="$mode"
    export GOCAKE_AGENT_MODEL="$MODEL"
    export GOCAKE_AGENT_EFFORT="$EFFORT"
    export GOCAKE_AGENT_TOOLS="$TOOLS"
    export GOCAKE_AGENT_TIMEOUT="$ITER_TIMEOUT"

    with_timeout "$ITER_TIMEOUT" "$AGENT_CMD" < "$prompt_file" > "$json_file" 2> "$err_file"
  ) || rc=$?

  if [ -s "$json_file" ]; then
    cp "$json_file" "$log_file"
    cost="$(jq -r 'select(.type == "result") | .total_cost_usd // 0' "$json_file" 2> /dev/null | tail -n 1 || true)"
    [ -n "$cost" ] || cost="0"
    add_cost "$cost"
  elif [ -s "$err_file" ]; then
    cp "$err_file" "$log_file"
  fi

  return "$rc"
}

escalate_needs_human() {
  local issue_num="$1" reason="$2" log_file="${3:-}"
  local tail_text="" comment_body

  if [ -n "$log_file" ] && [ -f "$log_file" ]; then
    tail_text="$(tail -n 60 "$log_file" 2> /dev/null || true)"
  fi
  # shellcheck disable=SC2016
  comment_body="$(printf 'Automated harness (`scripts/gh-loop.sh`) escalated this issue to `status:needs-human`.\n\n**Reason:** %s\n' "$reason")"
  if [ -n "$tail_text" ]; then
    # shellcheck disable=SC2016
    comment_body="$(printf '%s\n<details>\n<summary>Failure output tail</summary>\n\n```text\n%s\n```\n</details>\n' "$comment_body" "$tail_text")"
  fi

  if [ "$DRY_RUN" = 1 ]; then
    log "[DRY-RUN] would escalate #$issue_num -> status:needs-human ($reason)"
    return 0
  fi

  gh issue edit "$issue_num" --remove-label "status:in-progress" --add-label "status:needs-human" > /dev/null 2>&1 ||
    gh issue edit "$issue_num" --add-label "status:needs-human" > /dev/null 2>&1 || true
  gh issue comment "$issue_num" --body "$comment_body" > /dev/null 2>&1 || true
}

build_coding_prompt() {
  local wt="$1" out_prompt="$2" attempt="$3" feedback_file="${4:-}"
  {
    printf 'Implement the GitHub issue described below cleanly and completely.\n\n'
    cat "$wt/.ralph/issue.md"
    if [ -f "$wt/AGENTS.md" ]; then
      printf '\n---\n\n# Repository Operational Manual (AGENTS.md)\n\n'
      cat "$wt/AGENTS.md"
    fi
    if [ "$attempt" -gt 1 ] && [ -n "$feedback_file" ] && [ -f "$feedback_file" ]; then
      printf '\n---\n\n# Previous Attempt Feedback (Attempt %s failed)\n\n```\n' "$((attempt - 1))"
      tail -n 120 "$feedback_file"
      printf '\n```\n\nFix every failing check above, ensure tests pass, and commit on the branch.\n'
    fi
  } > "$out_prompt"
}

build_review_prompt() {
  local wt="$1" base_ref="$2" out_prompt="$3" diff_file="$4"
  git -C "$wt" diff "${base_ref}...HEAD" > "$diff_file" 2> /dev/null || git -C "$wt" diff HEAD > "$diff_file"
  {
    printf 'You are an independent adversarial code reviewer with a fresh context.\n'
    printf 'Do NOT edit any files. Inspect the diff against the issue specification for:\n'
    printf '1. Security (hostile input, injection, auth/session flaws, credential leaks, panic/DoS)\n'
    printf '2. Go idiom (error wrapping, context.Context, API reuse, anti-reinvention)\n'
    printf '3. 3-DB portability (SQLite, PostgreSQL, MySQL dialect parity)\n'
    printf '4. Concurrency and race safety (-race, lock ordering, goroutine lifecycle)\n\n'
    # shellcheck disable=SC2016
    printf 'Output findings formatted as `[HIGH] <msg>`, `[MEDIUM] <msg>`, or `[LOW] <msg>`.\n'
    # shellcheck disable=SC2016
    printf 'End with a single line `VERDICT: PASS` (if no High/Medium findings) or `VERDICT: FAIL`.\n\n'
    cat "$wt/.ralph/issue.md"
    printf '\n---\n\n# Git Diff (%s...HEAD)\n\n```diff\n' "$base_ref"
    head -c 120000 "$diff_file"
    printf '\n```\n'
  } > "$out_prompt"
}

extract_agent_text() {
  local log_file="$1" extracted=""
  [ -f "$log_file" ] || return 0
  extracted="$(jq -rs '[.[] | select(type == "object" and .type == "result") | .result | select(type == "string" and length > 0)] | last // empty' "$log_file" 2> /dev/null || true)"
  if [ -z "$extracted" ]; then
    extracted="$(jq -rs '[.[] | select(type == "object" and .event == "result") | .result.response | select(type == "string" and length > 0)] | last // empty' "$log_file" 2> /dev/null || true)"
  fi
  if [ -n "$extracted" ]; then
    printf '%s\n' "$extracted"
  else
    cat "$log_file"
  fi
}

# review_has_findings reports whether the decoded review names a High/Medium
# finding or an explicit FAIL verdict (something a fix cycle can act on).
review_has_findings() {
  local decoded="$1"
  grep -qE '(\[(HIGH|MEDIUM)\]|^[[:space:]]*VERDICT:[[:space:]]*FAIL)' "$decoded" 2> /dev/null
}

# review_passed fails closed: the review approves only when the runner exited
# 0, the output has no High/Medium finding, and it carries exactly one verdict
# line that reads `VERDICT: PASS`. A crashed or timed-out runner, empty output,
# or a missing, repeated, or malformed verdict is not a pass.
review_passed() {
  local review_out="$1" runner_rc="$2" decoded verdicts
  decoded="${review_out%.log}.txt"
  : > "$decoded"
  if [ -f "$review_out" ]; then
    extract_agent_text "$review_out" > "$decoded"
  fi
  [ "$runner_rc" -eq 0 ] || return 1
  [ -s "$decoded" ] || return 1
  if review_has_findings "$decoded"; then
    return 1
  fi
  verdicts="$(grep -E '^[[:space:]]*VERDICT:' "$decoded" 2> /dev/null | tr -d '\r' || true)"
  [ "$(printf '%s\n' "$verdicts" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//')" = "VERDICT: PASS" ]
}

checkpoint_commit_if_dirty() {
  local wt="$1" msg="$2"
  if [ -n "$(git -C "$wt" status --porcelain)" ]; then
    git -C "$wt" add -A
    git -C "$wt" commit -q -m "$msg"
  fi
}

create_pr_for_issue() {
  local wt="$1" issue_num="$2" title="$3" branch="$4" base_branch="$5"
  local pr_body

  pr_body="$(cat << EOF
## Summary
Automated implementation of #${issue_num}: ${title}.

Closes #${issue_num}

## Verification
- [x] \`scripts/verify.sh\` passed inside worktree \`wt${issue_num}\`
- [x] Independent adversarial review passed (security, Go idiom, 3-DB portability, race safety)

## Security & Compatibility Notes
- Executed inside an offline OS sandbox with zero GitHub credentials.
EOF
)"

  if [ "$DRY_RUN" = 1 ]; then
    log "[DRY-RUN] would push $branch and open PR against $base_branch (Closes #$issue_num)"
    log "[DRY-RUN] would update labels on #$issue_num: status:in-progress -> status:in-review"
    return 0
  fi

  git -C "$wt" push -u origin "$branch"
  if gh pr view "$branch" --json number > /dev/null 2>&1; then
    log "PR already exists for branch $branch"
  else
    gh pr create --base "$base_branch" --head "$branch" --title "$title" --body "$pr_body"
  fi
  gh issue edit "$issue_num" --remove-label "status:in-progress" --add-label "status:in-review" > /dev/null 2>&1 ||
    gh issue edit "$issue_num" --add-label "status:in-review" > /dev/null 2>&1 || true
}

run_issue() {
  local issue_num="" teardown_after=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --dry-run) DRY_RUN=1 ;;
      --teardown) teardown_after=1 ;;
      --base)
        shift
        [ $# -gt 0 ] || die "--base requires an argument"
        GOCAKE_BASE_BRANCH="$1"
        ;;
      --verify-mode)
        shift
        [ $# -gt 0 ] || die "--verify-mode requires an argument"
        VERIFY_MODE="$1"
        ;;
      -*) die "unknown option for run: $1" ;;
      *)
        [ -z "$issue_num" ] || die "unexpected extra argument: $1"
        issue_num="$1"
        ;;
    esac
    shift
  done

  printf '%s' "$issue_num" | grep -qE '^[0-9]+$' || die "run requires a numeric <issue-number>"

  require_tools git jq gh go
  require_agent_cmd

  check_cost_budget || exit $?

  local issue_json open_json title state slug branch base_ref base_branch wt areas_csv blockers blocker
  issue_json="$(gh issue view "$issue_num" --json number,title,body,labels,milestone,state,url)" ||
    die "failed to fetch issue #$issue_num via gh"
  printf '%s' "$issue_json" | jq -e '.number != null' > /dev/null 2>&1 ||
    die "invalid issue JSON returned for #$issue_num"

  title="$(printf '%s' "$issue_json" | jq -r '.title')"
  state="$(printf '%s' "$issue_json" | jq -r '.state // "OPEN"')"
  [ "$state" = "OPEN" ] || log "warning: issue #$issue_num state is $state"

  open_json="$(gh issue list --state open --limit 500 --json number,title,labels 2> /dev/null || echo '[]')"
  blockers="$(extract_blockers "$(printf '%s' "$issue_json" | jq -r '.body // ""')")"
  for blocker in $blockers; do
    [ "$blocker" = "$issue_num" ] && continue
    if printf '%s' "$open_json" | jq -e --argjson b "$blocker" 'any(.[]; .number == $b)' > /dev/null 2>&1; then
      die "issue #$issue_num is blocked by open issue #$blocker"
    fi
  done

  slug="$(slugify "$title")"
  branch="issue/${issue_num}-${slug}"
  base_ref="$(resolve_base_ref)"
  base_branch="$(base_branch_name "$base_ref")"
  wt="$WORKTREE_BASE/issue-${issue_num}"

  if [ "$DRY_RUN" != 1 ] && git -C "$REPO_ROOT" remote get-url origin > /dev/null 2>&1; then
    git -C "$REPO_ROOT" fetch origin "$base_branch" > /dev/null 2>&1 || true
  fi

  mkdir -p "$WORKTREE_BASE"
  if [ -e "$wt/.git" ]; then
    log "Reusing existing worktree $wt"
  elif git -C "$REPO_ROOT" show-ref --verify --quiet "refs/heads/$branch"; then
    git -C "$REPO_ROOT" worktree add "$wt" "$branch"
  else
    git -C "$REPO_ROOT" worktree add -b "$branch" "$wt" "$base_ref"
  fi

  mkdir -p "$wt/.ralph/logs" "$wt/.ralph/verify" "$wt/.ralph/state"
  ensure_worktree_excludes "$wt"
  render_issue_md "$wt" "$issue_json" "$branch" "$base_ref"
  printf '%s\n' "$issue_json" | jq --arg branch "$branch" --arg base "$base_ref" '. + {branch: $branch, base_ref: $base}' > "$wt/.ralph/meta.json"

  areas_csv="$(printf '%s' "$issue_json" | extract_areas | paste -sd, - || true)"
  export_worktree_env "$wt" "$issue_num"
  write_sandbox_settings "$wt" "$wt/.ralph/settings.json" "code" "$areas_csv"
  write_sandbox_settings "$wt" "$wt/.ralph/review-settings.json" "review" "$areas_csv"

  if [ "$DRY_RUN" = 1 ]; then
    run_agent_in_sandbox "$wt" "$wt/.ralph/settings.json" "$wt/.ralph/issue.md" "$wt/.ralph/iter-0.log" "code"
    log "[DRY-RUN] worktree=$wt branch=$branch issue_md=$wt/.ralph/issue.md settings=$wt/.ralph/settings.json"
    create_pr_for_issue "$wt" "$issue_num" "$title" "$branch" "$base_branch"
    if [ "$teardown_after" = 1 ]; then
      teardown_issue "$issue_num" --delete-branch
    fi
    return 0
  fi

  if [ -x "$wt/scripts/db-setup.sh" ]; then
    "$wt/scripts/db-setup.sh" check > /dev/null 2>&1 ||
      die "per-worktree DB isolation check failed (PostgreSQL/MySQL unreachable; run scripts/db-setup.sh)"
  fi

  gh issue edit "$issue_num" --remove-label "status:ready" --add-label "status:in-progress" > /dev/null 2>&1 ||
    gh issue edit "$issue_num" --add-label "status:in-progress" > /dev/null 2>&1 || true

  local attempt=1 verified=0 prompt_file iter_log verify_log feedback_file=""
  while [ "$attempt" -le "$MAX_VERIFY_RETRIES" ]; do
    prompt_file="$wt/.ralph/logs/code-attempt-${attempt}.prompt.md"
    iter_log="$wt/.ralph/iter-${attempt}.log"
    verify_log="$wt/.ralph/verify/iter-${attempt}.log"

    build_coding_prompt "$wt" "$prompt_file" "$attempt" "$feedback_file"
    log "Issue #$issue_num coding cycle $attempt/$MAX_VERIFY_RETRIES (worktree: $GOCAKE_WORKTREE_ID)"
    run_agent_in_sandbox "$wt" "$wt/.ralph/settings.json" "$prompt_file" "$iter_log" "code" || true

    if (cd "$wt" && "$wt/scripts/verify.sh" "$VERIFY_MODE") > "$verify_log" 2>&1; then
      verified=1
      cp "$verify_log" "$wt/.ralph/verify/last.out"
      break
    fi

    cp "$verify_log" "$wt/.ralph/verify/last.out"
    feedback_file="$verify_log"
    log "Verification failed on cycle $attempt/$MAX_VERIFY_RETRIES for #$issue_num"
    attempt=$((attempt + 1))
  done

  if [ "$verified" != 1 ]; then
    escalate_needs_human "$issue_num" "Verification failed $MAX_VERIFY_RETRIES consecutive times" "$wt/.ralph/verify/last.out"
    exit 1
  fi

  checkpoint_commit_if_dirty "$wt" "feat: implement issue #$issue_num"

  # Independent adversarial review pass (up to MAX_REVIEW_RETRIES fix cycles).
  local cycle=0 review_ok=0 review_rc=0 review_fail_reason="" review_prompt review_diff review_out fix_prompt
  while [ "$cycle" -le "$MAX_REVIEW_RETRIES" ]; do
    review_prompt="$wt/.ralph/logs/review-${cycle}.prompt.md"
    review_diff="$wt/.ralph/logs/review-${cycle}.diff"
    review_out="$wt/.ralph/logs/review-${cycle}.log"

    build_review_prompt "$wt" "$base_ref" "$review_prompt" "$review_diff"
    log "Issue #$issue_num adversarial review pass (cycle $cycle/$MAX_REVIEW_RETRIES)"
    # A stale log from an earlier run must never stand in for this review.
    rm -f "$review_out" "${review_out%.log}.txt"
    review_rc=0
    run_agent_in_sandbox "$wt" "$wt/.ralph/review-settings.json" "$review_prompt" "$review_out" "review" || review_rc=$?

    if review_passed "$review_out" "$review_rc"; then
      review_ok=1
      break
    fi

    if review_has_findings "${review_out%.log}.txt"; then
      review_fail_reason="High/Medium adversarial review findings remained after $MAX_REVIEW_RETRIES fix cycles"
    else
      review_fail_reason="Adversarial review gave no usable verdict (runner exit $review_rc, no single \`VERDICT: PASS\` line)"
      log "Issue #$issue_num review produced no usable verdict (runner exit $review_rc); not approving"
    fi

    if [ "$cycle" -ge "$MAX_REVIEW_RETRIES" ]; then
      break
    fi

    cycle=$((cycle + 1))
    if ! review_has_findings "${review_out%.log}.txt"; then
      # Nothing for a fix cycle to act on: spend the cycle re-running the review.
      continue
    fi
    fix_prompt="$wt/.ralph/logs/review-fix-${cycle}.prompt.md"
    {
      printf 'Address every HIGH and MEDIUM finding from the adversarial review below, then re-verify.\n\n'
      cat "$wt/.ralph/issue.md"
      printf '\n---\n\n# Adversarial Review Findings\n\n'
      tail -n 120 "$review_out"
    } > "$fix_prompt"

    log "Issue #$issue_num review fix cycle $cycle/$MAX_REVIEW_RETRIES"
    run_agent_in_sandbox "$wt" "$wt/.ralph/settings.json" "$fix_prompt" "$wt/.ralph/iter-review-${cycle}.log" "code" || true
    if ! (cd "$wt" && "$wt/scripts/verify.sh" "$VERIFY_MODE") > "$wt/.ralph/verify/review-${cycle}.log" 2>&1; then
      escalate_needs_human "$issue_num" "Verification failed after review fix cycle $cycle" "$wt/.ralph/verify/review-${cycle}.log"
      exit 1
    fi
    checkpoint_commit_if_dirty "$wt" "fix: address adversarial review findings for #$issue_num"
  done

  if [ "$review_ok" != 1 ]; then
    escalate_needs_human "$issue_num" "$review_fail_reason" "$review_out"
    exit 1
  fi

  local ahead
  ahead="$(git -C "$wt" rev-list --count "${base_ref}..HEAD" 2> /dev/null || echo 0)"
  if [ "$ahead" -eq 0 ]; then
    escalate_needs_human "$issue_num" "No commits produced on branch $branch"
    exit 1
  fi

  create_pr_for_issue "$wt" "$issue_num" "$title" "$branch" "$base_branch"
}

run_auto() {
  local parallel=1 milestone=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --parallel)
        shift
        [ $# -gt 0 ] || die "--parallel requires a number"
        parallel="$1"
        ;;
      --milestone)
        shift
        [ $# -gt 0 ] || die "--milestone requires a title"
        milestone="$1"
        ;;
      --dry-run) DRY_RUN=1 ;;
      *) die "unknown option for auto: $1" ;;
    esac
    shift
  done

  printf '%s' "$parallel" | grep -qE '^[1-9][0-9]*$' || die "--parallel must be a positive integer"
  require_tools git jq gh
  check_cost_budget || exit $?

  local ready_json open_json locked_areas="" selected_nums="" selected_count=0
  ready_json="$(gh issue list --label "status:ready" --state open --limit 200 --json number,title,body,labels,milestone)"
  open_json="$(gh issue list --state open --limit 500 --json number,title,labels)"

  # Seed area locks from open status:in-progress issues and active worktrees on disk.
  local in_prog_areas="" wt_meta wt_areas=""
  in_prog_areas="$(printf '%s' "$open_json" | jq -r '.[] | select(any(.labels[]?; .name == "status:in-progress")) | .labels[]?.name // empty' | grep '^area:' || true)"
  if [ -d "$WORKTREE_BASE" ]; then
    for wt_meta in "$WORKTREE_BASE"/issue-*/.ralph/meta.json; do
      [ -f "$wt_meta" ] || continue
      wt_areas="$wt_areas"$'\n'"$(jq -r '.labels[]?.name // empty' "$wt_meta" 2> /dev/null | grep '^area:' || true)"
    done
  fi
  locked_areas="$(printf '%s\n%s\n' "$in_prog_areas" "$wt_areas" | grep -v '^$' | sort -u || true)"

  local count idx item num title ms body blockers blocker blocked_by areas area area_conflict
  count="$(printf '%s' "$ready_json" | jq 'length')"
  idx=0
  # Sort ready issues deterministically by issue number ascending.
  ready_json="$(printf '%s' "$ready_json" | jq 'sort_by(.number)')"

  while [ "$idx" -lt "$count" ]; do
    item="$(printf '%s' "$ready_json" | jq ".[$idx]")"
    idx=$((idx + 1))

    num="$(printf '%s' "$item" | jq -r '.number')"
    title="$(printf '%s' "$item" | jq -r '.title // ""')"
    ms="$(printf '%s' "$item" | jq -r '.milestone.title // ""')"
    body="$(printf '%s' "$item" | jq -r '.body // ""')"

    if [ -n "$milestone" ] && [ "$ms" != "$milestone" ]; then
      printf 'SKIP #%s reason=milestone (%s != %s)\n' "$num" "${ms:-none}" "$milestone"
      continue
    fi

    blocked_by=""
    blockers="$(extract_blockers "$body")"
    for blocker in $blockers; do
      [ "$blocker" = "$num" ] && continue
      if printf '%s' "$open_json" | jq -e --argjson b "$blocker" 'any(.[]; .number == $b)' > /dev/null 2>&1; then
        blocked_by="$blocker"
        break
      fi
    done
    if [ -n "$blocked_by" ]; then
      printf 'SKIP #%s reason=blocked-by:#%s\n' "$num" "$blocked_by"
      continue
    fi

    areas="$(printf '%s' "$item" | extract_areas)"
    area_conflict=""
    for area in $areas; do
      if printf '%s\n' "$locked_areas" | grep -qxF "$area"; then
        area_conflict="$area"
        break
      fi
    done
    if [ -n "$area_conflict" ]; then
      printf 'SKIP #%s reason=area-lock:%s\n' "$num" "$area_conflict"
      continue
    fi

    if [ "$selected_count" -ge "$parallel" ]; then
      printf 'SKIP #%s reason=parallel-limit:%s\n' "$num" "$parallel"
      continue
    fi

    selected_count=$((selected_count + 1))
    selected_nums="$selected_nums $num"
    if [ -n "$areas" ]; then
      locked_areas="$(printf '%s\n%s\n' "$locked_areas" "$areas" | grep -v '^$' | sort -u)"
    fi
    printf 'DISPATCH #%s areas=%s title=%s\n' "$num" "$(printf '%s' "$areas" | paste -sd, -)" "$title"
  done

  if [ "$selected_count" -eq 0 ]; then
    log "No dispatchable status:ready issues found."
    return 0
  fi

  if [ "$DRY_RUN" = 1 ]; then
    log "[DRY-RUN] auto selected:$selected_nums (parallel=$parallel)"
    return 0
  fi

  local pids="" pid fail=0
  for num in $selected_nums; do
    check_cost_budget || { fail=2; break; }
    "$SCRIPT_DIR/gh-loop.sh" run "$num" &
    pid=$!
    pids="$pids $pid"
  done

  for pid in $pids; do
    if ! wait "$pid"; then
      fail=1
    fi
  done
  return "$fail"
}

format_audit_issue_body() {
  local severity="$1" kind="$2" pkg="$3" detail="$4" remediation="$5"
  if [ "$kind" = "security" ]; then
    cat << EOF
### Severity
${severity}

### Threat / Attack Vector
Affected package/file: \`${pkg}\`

${detail}

### Expected Remediation & Regression Test
${remediation}
- [ ] Hostile-input regression test passes under \`go test -race ./...\`
- [ ] \`golangci-lint run ./...\` passes
EOF
  else
    cat << EOF
### Summary
Affected package/file: \`${pkg}\` (Severity: ${severity})

${detail}

### Database Dialect (if applicable)
All (SQLite, PostgreSQL, MySQL)

### Minimal Reproduction
See audit finding in \`${pkg}\`.

### Verification Criteria
${remediation}
- [ ] Regression test reproducing the issue passes under \`go test -race ./...\`
EOF
  fi
}

run_audit() {
  while [ $# -gt 0 ]; do
    case "$1" in
      --dry-run) DRY_RUN=1 ;;
      *) die "unknown option for audit: $1" ;;
    esac
    shift
  done

  require_tools git jq gh go
  require_agent_cmd

  local base_ref audit_wt open_titles findings_json=""
  base_ref="$(resolve_base_ref)"
  audit_wt="$WORKTREE_BASE/audit-$$"
  mkdir -p "$WORKTREE_BASE"
  git -C "$REPO_ROOT" worktree add --detach "$audit_wt" "$base_ref" > /dev/null
  # Clean up temporary detached audit worktree on exit.
  trap 'git -C "'"$REPO_ROOT"'" worktree remove --force "'"$audit_wt"'" > /dev/null 2>&1 || rm -rf "'"$audit_wt"'"' EXIT

  mkdir -p "$audit_wt/.ralph/logs"
  write_sandbox_settings "$audit_wt" "$audit_wt/.ralph/audit-settings.json" "audit"

  open_titles="$(gh issue list --state open --limit 300 --json title | jq -r '.[].title' || true)"

  if [ "$DRY_RUN" = 1 ] && [ -z "${GOCAKE_AUDIT_FIXTURE:-}" ]; then
    log "[DRY-RUN] read-only audit worktree=$audit_wt base=$base_ref settings=$audit_wt/.ralph/audit-settings.json"
    printf 'DRY-RUN audit ready (labels: type:security,status:triage,review:human | bug,status:triage)\n'
    git -C "$REPO_ROOT" worktree remove --force "$audit_wt" > /dev/null 2>&1 || rm -rf "$audit_wt"
    trap - EXIT
    return 0
  fi

  if [ -n "${GOCAKE_AUDIT_FIXTURE:-}" ] && [ -f "$GOCAKE_AUDIT_FIXTURE" ]; then
    findings_json="$(cat "$GOCAKE_AUDIT_FIXTURE")"
  else
    local audit_prompt="$audit_wt/.ralph/logs/audit.prompt.md" audit_log="$audit_wt/.ralph/logs/audit.log" raw_text
    cat > "$audit_prompt" << 'EOF'
Perform a read-only security, Go idiom, 3-DB portability, and concurrency audit of this GoCake checkout.
Do NOT modify any files.
Output a JSON array (and nothing else, or inside ```json fences) of findings:
[
  {
    "severity": "High|Medium|Low",
    "kind": "security|bug",
    "title": "short descriptive title",
    "package": "affected package or file path",
    "detail": "concrete threat vector or bug description",
    "remediation": "concrete fix and regression test"
  }
]
EOF
    run_agent_in_sandbox "$audit_wt" "$audit_wt/.ralph/audit-settings.json" "$audit_prompt" "$audit_log" "audit" || true
    raw_text="$(extract_agent_text "$audit_log")"
    # shellcheck disable=SC2016
    findings_json="$(printf '%s\n' "$raw_text" | sed -n '/^```/,/^```/{/^```/d; p;}')"
    [ -n "$findings_json" ] || findings_json="$raw_text"
  fi

  local count idx item sev kind title pkg detail rem labels body
  count="$(printf '%s' "$findings_json" | jq 'length' 2> /dev/null || echo 0)"
  idx=0
  while [ "$idx" -lt "$count" ]; do
    item="$(printf '%s' "$findings_json" | jq ".[$idx]")"
    idx=$((idx + 1))

    sev="$(printf '%s' "$item" | jq -r '.severity // "Low"')"
    case "$sev" in
      High | high | HIGH) sev="High" ;;
      Medium | medium | MEDIUM) sev="Medium" ;;
      *) continue ;;
    esac
    kind="$(printf '%s' "$item" | jq -r '.kind // "bug"')"
    title="$(printf '%s' "$item" | jq -r '.title // "Audit finding"')"
    pkg="$(printf '%s' "$item" | jq -r '.package // "unknown"')"
    detail="$(printf '%s' "$item" | jq -r '.detail // ""')"
    rem="$(printf '%s' "$item" | jq -r '.remediation // ""')"

    if printf '%s\n' "$open_titles" | grep -qxF "$title"; then
      log "Skipping duplicate audit issue: $title"
      continue
    fi

    if [ "$kind" = "security" ]; then
      labels="type:security,status:triage,review:human"
    else
      labels="bug,status:triage"
    fi
    body="$(format_audit_issue_body "$sev" "$kind" "$pkg" "$detail" "$rem")"

    if [ "$DRY_RUN" = 1 ]; then
      printf 'AUDIT_ISSUE [%s] labels=%s title=%s\n' "$sev" "$labels" "$title"
    else
      gh issue create --title "$title" --body "$body" --label "$labels"
    fi
  done
  git -C "$REPO_ROOT" worktree remove --force "$audit_wt" > /dev/null 2>&1 || rm -rf "$audit_wt"
  trap - EXIT
}

teardown_issue() {
  local issue_num="" delete_branch=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --delete-branch) delete_branch=1 ;;
      -*) die "unknown option for teardown: $1" ;;
      *)
        [ -z "$issue_num" ] || die "unexpected extra argument: $1"
        issue_num="$1"
        ;;
    esac
    shift
  done
  printf '%s' "$issue_num" | grep -qE '^[0-9]+$' || die "teardown requires a numeric <issue-number>"

  local wt="$WORKTREE_BASE/issue-${issue_num}" branch_name=""
  if [ -e "$wt/.git" ]; then
    branch_name="$(git -C "$wt" rev-parse --abbrev-ref HEAD 2> /dev/null || true)"
    git -C "$REPO_ROOT" worktree remove --force "$wt"
  elif [ -d "$wt" ]; then
    rm -rf "$wt"
  fi
  git -C "$REPO_ROOT" worktree prune
  if [ "$delete_branch" = 1 ]; then
    if [ -n "$branch_name" ] && [ "$branch_name" != "HEAD" ]; then
      git -C "$REPO_ROOT" branch -D "$branch_name" > /dev/null 2>&1 || true
    fi
    local b
    for b in $(git -C "$REPO_ROOT" for-each-ref --format='%(refname:short)' "refs/heads/issue/${issue_num}-*" 2> /dev/null || true); do
      git -C "$REPO_ROOT" branch -D "$b" > /dev/null 2>&1 || true
    done
  fi
  log "Tore down worktree for issue #$issue_num ($wt)"
}

main() {
  local cmd="${1:-}"
  [ -n "$cmd" ] || {
    usage >&2
    exit 2
  }
  shift || true

  case "$cmd" in
    run) run_issue "$@" ;;
    auto) run_auto "$@" ;;
    audit) run_audit "$@" ;;
    teardown | clean) teardown_issue "$@" ;;
    -h | --help | help) usage ;;
    *)
      usage >&2
      exit 2
      ;;
  esac
}

main "$@"
