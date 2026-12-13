# AGENTS.md

Operational manual for humans and coding agents working in `github.com/gocake-dev/gocake`.

## Executable Issue Workflow (`scripts/gh-loop.sh`)

Work is driven from GitHub Issues with `status:ready` labels and executed in isolated Git worktrees:

| Command | Purpose |
|---|---|
| `./scripts/gh-loop.sh run <N>` | Run issue `#N` in `.worktrees/issue-<N>` (`issue/<N>-<slug>`), verify, adversarial-review, push, and open a PR (`Closes #N`). |
| `./scripts/gh-loop.sh auto [--parallel K] [--milestone M] [--dry-run]` | Dispatch up to `K` `status:ready` issues whose `Blocked by: #X` dependencies are closed, locking disjoint `area:*` labels and enforcing `RALPH_MAX_COST_USD`. |
| `./scripts/gh-loop.sh audit [--dry-run]` | Run a read-only security, Go idiom, and 3-DB portability audit on `main` and file High/Medium findings as `type:security` or `bug` issues. |
| `./scripts/gh-loop.sh teardown <N> [--delete-branch]` | Cleanly remove `.worktrees/issue-<N>` (and optionally delete `issue/<N>-*`). |

Security & isolation invariants:
- The outer harness (outside the OS sandbox) runs all `gh` queries/edits and `git push` / `gh pr create`, writing `.ralph/issue.md` inside the worktree.
- Inside the worktree, the coding agent runs offline inside an OS sandbox (`.ralph/settings.json`): localhost network only, writes confined to the worktree + `$TMPDIR`, and zero GitHub tokens (`GH_TOKEN`/`GITHUB_TOKEN` unset, `~/.config/gh` unreadable).
- Each worktree sets `GOCAKE_WORKTREE_ID=wt<N>`, `GOCAKE_TEST_DB_PREFIX=gocake_wt<N>_`, `GOCAKE_DEV_COOKIE_SUFFIX=_wt<N>`, `PORT=0`, and logs to `.ralph/iter-<N>.log`.
- Verification retries up to 3 cycles (`RALPH_MAX_RETRIES`); after 3 consecutive failures, the harness labels the issue `status:needs-human` and posts the failure output tail.
- Passing code goes through an independent fresh-context adversarial review (security, Go idiom, 3-DB portability, race safety) with up to 2 fix cycles (`RALPH_REVIEW_RETRIES`).

## Databases, Cache & Environment

Source `scripts/env.sh` from the repository root (`ROOT=$PWD . scripts/env.sh`) when running tools manually. It sets Go cache paths, memory/concurrency defaults, and test server URLs while preserving pre-set environment overrides.

| Service | Setup / Check | Env Vars |
|---|---|---|
| PostgreSQL (`127.0.0.1:5432`) & MySQL/MariaDB (`127.0.0.1:3306`) | `scripts/db-setup.sh` (once), `scripts/db-setup.sh check` | `GOCAKE_TEST_POSTGRES_URL`, `GOCAKE_TEST_MYSQL_URL`, `GOCAKE_DB_PASSWORD` |
| Redis (`127.0.0.1:6390`) & Memcached (`127.0.0.1:11222`) | `scripts/cache-setup.sh` | `GOCAKE_TEST_REDIS_URL`, `GOCAKE_TEST_MEMCACHED` |

- `internal/testdb` (`testdb.Run` / `testdb.New`) creates an isolated SQLite file or `gocake_<random>` database on MySQL and PostgreSQL per test and drops it in `t.Cleanup`.
- Database tests must fail cleanly rather than call `t.Skip` when `GOCAKE_TEST_POSTGRES_URL` or `GOCAKE_TEST_MYSQL_URL` are set.
- Acceptance suites (`acceptance/blog`, `acceptance/depot`) create temporary `gocake_acc_<random>` databases and start the app on a free localhost port.

## Anti-Reinvention Rules

Search existing packages and `examples/` before writing new infrastructure:

- **CRUD & REST scaffolding**: Embed `*scaffold.Scaffold[E]` (`scaffold.New` or `scaffold.NewAPI`) and customize via `ScopeQuery`, `Authorize`, `BeforeMarshal`, `AssociationOptions`, `Filters`, and `AfterSave` instead of writing bespoke CRUD handlers or templates.
- **Authentication & authorization**: Use `authentication.NewWebProvider`, `authentication.NewBearerProvider`, `authentication.NewPrefixRouterProvider`, and `authorization.DefaultUnauthorizedHandler` rather than custom session/token middleware.
- **Plugins & lifecycle**: Embed `*core.BasePlugin` (`core.NewBasePlugin`) and implement `core.Plugin` plus hook interfaces (`core.BootstrapPlugin`, `core.ServicesPlugin`, `routing.RoutesPlugin`, `cakehttp.MiddlewarePlugin`, `console.ConsolePlugin`) rather than ad-hoc global registries.
- **Background jobs**: Use the framework's `jobs` package (`github.com/gocake-dev/gocake/jobs`, queued in v0.2.0) for durable/scheduled work instead of ad-hoc untracked goroutines.
- **Email**: Use `mailer.Mailer`, `mailer.Message`, `mailer.TransportFactory`, and `testsuite.NewTestEmailTransport` instead of direct `net/smtp` clients.
- **Official Agent Skill & `llms.txt`**: See [`skills/gocake/SKILL.md`](skills/gocake/SKILL.md) for concise coding-agent workflow (`cake inspect --json`, `gocake new`, `cake dev`, `cake deploy check`), canonical GoCake primitives, and topic-sliced `llms-*.txt` feeds.
- **Documentation & samples**: Every exported framework package (outside `internal/` and `cmd/`) must appear by import path in `docs/content/`, and every `` ```go `` block in `docs/content/` must be an excerpt of compiled/tested code under `examples/` or `docs/samples/` checked by `docscheck`.

## Local Verification Commands

| Purpose | Command |
|---|---|
| Quick gate (`gofmt`, `build`, `vet`, `golangci-lint`, DB check, fast unit tests) | `scripts/verify.sh quick` |
| Full gate (adds `-race` across 3 DBs, hygiene, `acceptance`, `docscheck`, `hugo`) | `scripts/verify.sh full` |
| Linter only (whole repo or package) | `scripts/verify.sh lint` / `golangci-lint run ./<pkg>/...` |
| Race tests across SQLite, PostgreSQL, MySQL, Redis, Memcached | `go test -race -count=1 ./...` |
| Black-box acceptance suite | `scripts/verify.sh acceptance [blog\|depot [sqlite\|mysql\|postgres]]` |
| Docs gate (`docscheck` + `hugo`) | `scripts/verify.sh docs` |
| Direct `docscheck` checks | `go -C scripts/docscheck build -o ../../.cache/docscheck . && ./.cache/docscheck samples && ./.cache/docscheck packages && ./.cache/docscheck pages && hugo -s docs && ./.cache/docscheck llms docs/public --check-root && ./.cache/docscheck links docs/public` |

## Ground Rules

- Run one `go` build or test command at a time.
- Keep `gofmt` clean and all new/touched code passing `go vet ./...` and `golangci-lint run ./...` without modifying `.golangci.yml`.
- Preserve 3-DB portability (SQLite, PostgreSQL, MySQL) and `-race` safety on all database/ORM/server code.
- Never commit `.ralph/`, `.worktrees/`, secrets, or absolute home-directory paths.
