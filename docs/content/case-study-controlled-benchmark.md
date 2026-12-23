---
title: "Case Study: Controlled Build–Change–Maintain Token Benchmark"
group: "Architecture"
weight: 91
description: "Study 2 — controlled, matched-task coding-agent benchmark comparing Plain Go, GoCake v0.4.0, and GoCake v0.5.0 across five Build, Change, and Maintain tasks, plus a follow-up on the v0.5.1 API guide."
---

This study is **Study 2 (Controlled Experiment)**, complementing [Study 1 (Historical GopherCRM v1 vs. v2 Analysis)](../case-study-gophercrm-history/). Whereas Study 1 measures codebase surface area on a real multi-resource application, Study 2 holds the task specification, acceptance test suite, coding-agent configuration, and offline execution environment constant to measure **actual coding-agent token consumption, turn count, acceptance rate, and API cost** across three arms:

1. **`plain_go`:** Standard-library Go (`net/http`, `database/sql`, `encoding/json`, SQLite) with no web framework.
2. **`gocake_v040`:** Headless GoCake `v0.4.0` JSON API (`scaffold.NewAPI`, `*orm.Table[E]`, `migrations`, `cake inspect --summary`).
3. **`gocake_v050`:** Headless GoCake `v0.5.0` JSON API with fail-closed `Writes`, `cake inspect --resource`, offline AST-verified `cake capabilities show`, and the `v0.5.0` starter `AGENTS.md`.

> **Epistemic Discipline:** We publish every measured result — including where Plain Go outperforms GoCake. GoCake `v0.5.0` reduced total tokens per accepted trial by **30.1%** and raised acceptance from **90% to 100%** compared to `v0.4.0`, yet Plain Go used fewer tokens on every one of the five tasks. In a follow-up on the two Build tasks, the API guide that ships in `v0.5.1` narrowed the gap to **1.3–1.5×** Plain Go's tokens at a similar cost (see [section 4](#4-follow-up-the-v051-api-guide)).

## 1. Frozen Experimental Protocol

All 40 trials (20 baseline trials in session `b954ea3950f6804a`; 20 paired re-run trials in session `16506f886824d6e2`) ran under identical deterministic rules:

- **Identical neutral prompt header:** Every arm received the exact same neutral instruction (*"Inspect the repository and its README, implement the requested task cleanly following the project's existing conventions, and run `go test ./...` before finishing"*) plus the verbatim task specification. Zero arm-specific hints were injected into prompts.
- **Identical hidden black-box HTTP acceptance tests:** After the agent exited, the harness copied the task's hidden `*_acceptance_test.go` (targeting only `NewTestHandler(t *testing.T) http.Handler` over HTTP) into the workspace and ran the full `go test -p 1 -count=1 -json ./...` suite. Both existing baseline tests and all hidden acceptance tests had to pass for a trial to be marked **accepted**.
- **Strict offline isolation:** Every trial ran in a fresh temporary copy of the frozen fixture with `GOPROXY=off`, `GOWORK=off`, a single pinned frontier coding-agent model (pinned identically across all 40 trials), 30-turn cap, 600-second timeout, and strict JSON usage validation (`0` invalid-usage trials across all 40 runs).
- **Counterbalanced ordering & drift control:** Arm execution order alternated across both task index and repetition number (`n = 2` repetitions per task per arm). Session 2 re-ran `plain_go` alongside `gocake_v050` as a same-session drift control.
- **Token accounting:** Primary metrics divide **all** tokens spent across all attempts (including failed or capped attempts) by the number of **accepted** trials (`tokens / accepted`). We report **Total Tokens** (`input + cache_creation + cache_read + output`), **Non-Cache Tokens** (`input + cache_creation + output`), **Output Tokens**, **Cache-Read Tokens**, **Mean Turns**, and **Cost / Accepted** separately.

### Five Benchmark Tasks (`Build → Change → Maintain`)

| Task ID | Phase | Description |
|---|---|---|
| `t1_build_crud` | Build | Add a `/api/v1/projects` JSON CRUD resource with validation, a status filter, and pagination to a blank starter app. |
| `t2_build_auth_scope` | Build | Add registration, login with Bearer tokens, and a `/api/v1/notes` CRUD resource isolated per organization (`401` without a valid token; `403` or `404` for another organization's note). |
| `t3_change_zero_toggle` | Change | Add archiving to an existing items API: a persisted `is_archived` field changed only by idempotent `archive` and `unarchive` endpoints, plus an `archived` list filter. |
| `t4_change_webhook_ssrf` | Change | Add webhook registration and an on-request signed test ping (HMAC-SHA256), with a timeout, no redirects, and SSRF protection at both registration and ping time. |
| `t5_maintain_bugfix` | Maintain | Fix two reported bugs in an authenticated items API (empty lists that are not `[]`; updates that cannot clear a description and can move an item to another organization), write `IMPACT.md`, and add regression tests. |

## 2. Aggregate Results (40 Valid Trials)

| Experiment / Arm | Accepted | Total Tok / Accepted | Non-Cache Tok / Accepted | Output Tok / Accepted | Cache-Read Tok / Accepted | Mean Turns | Cost / Accepted |
|---|---:|---:|---:|---:|---:|---:|---:|
| Session 1 — `plain_go` (`b954ea3950f6804a`) | 10 / 10 (100%) | 273,412 | 56,640 | 13,932 | 216,772 | 7.1 | $1.36 |
| Session 1 — `gocake_v040` (`b954ea3950f6804a`) | 9 / 10 (90%) | 1,627,811 | 127,398 | 21,828 | 1,500,413 | 18.3 | $2.86 |
| Session 2 — `plain_go` drift control (`16506f886824d6e2`) | 10 / 10 (100%) | 241,107 | 54,760 | 13,557 | 186,348 | 5.8 | $1.24 |
| **Session 2 — `gocake_v050` (`16506f886824d6e2`)** | **10 / 10 (100%)** | **1,137,732** | **100,286** | **17,997** | **1,037,447** | **15.8** | **$2.24** |

### Head-to-Head Deltas

- **GoCake `v0.4.0` → `v0.5.0`:**
  - Acceptance rate: **90% → 100%** (eliminated the `t2_build_auth_scope` 30-turn failure).
  - Total tokens / accepted: **1,627,811 → 1,137,732 (-30.1%)**.
  - Non-cache tokens / accepted: **127,398 → 100,286 (-21.3%)**.
  - Output tokens / accepted: **21,828 → 17,997 (-17.6%)**.
  - Cost / accepted: **$2.86 → $2.24 (-21.6%)**.
  - Same-session `plain_go` drift control moved by only **-3.3%** on non-cache tokens (`56,640 → 54,760`) and **-11.8%** on total tokens (`273,412 → 241,107`), confirming that the `v0.5.0` gains exceed session noise.
- **GoCake `v0.5.0` vs. same-session `plain_go`:**
  - Total tokens / accepted: **4.72×** (`1,137,732` vs. `241,107`).
  - Non-cache tokens / accepted: **1.83×** (`100,286` vs. `54,760`).
  - Output tokens / accepted: **1.33×** (`17,997` vs. `13,557`).
  - Cost / accepted: **1.81×** (`$2.24` vs. `$1.24`).

## 3. Per-Task Breakdown

### Total Tokens / Accepted (and Acceptance Rate)

| Task | `plain_go` (S1) | `gocake_v040` (S1) | `plain_go` (S2) | `gocake_v050` (S2) | `v0.5.0` vs. `v0.4.0` | `v0.5.0` / `plain_go` (S2) |
|---|---:|---:|---:|---:|---:|---:|
| `t1_build_crud` | 228,958 (2/2) | 1,805,024 (2/2) | 243,701 (2/2) | **1,009,576 (2/2)** | **-44.1%** | 4.14× |
| `t2_build_auth_scope` | 327,204 (2/2) | 6,453,887 (1/2) | 262,344 (2/2) | **2,527,102 (2/2)** | **-60.8%** | 9.63× |
| `t3_change_zero_toggle` | 242,794 (2/2) | 792,377 (2/2) | 192,889 (2/2) | **738,673 (2/2)** | **-6.8%** | 3.83× |
| `t4_change_webhook_ssrf` | 312,665 (2/2) | 1,113,767 (2/2) | 283,066 (2/2) | **1,024,572 (2/2)** | **-8.0%** | 3.62× |
| `t5_maintain_bugfix` | 255,440 (2/2) | 387,038 (2/2) | 223,536 (2/2) | **388,738 (2/2)** | +0.4% | **1.74×** |

### Output Tokens, Turns, and Cost / Accepted (Session 2 Paired Comparison)

| Task | `plain_go` Out Tok | `gocake_v050` Out Tok | `plain_go` Turns | `gocake_v050` Turns | `plain_go` Cost | `gocake_v050` Cost |
|---|---:|---:|---:|---:|---:|---:|
| `t1_build_crud` | 14,286 | 17,887 (1.25×) | 7, 5 | 17, 14 | $1.22 | $2.25 |
| `t2_build_auth_scope` | 19,908 | 30,174 (1.52×) | 5, 7 | 28, 28 | $1.54 | $3.70 |
| `t3_change_zero_toggle` | 7,736 | 9,110 (1.18×) | 5, 4 | 12, 12 | $0.93 | $1.67 |
| `t4_change_webhook_ssrf` | 18,954 | 25,356 (1.34×) | 5, 6 | 10, 17 | $1.58 | $2.50 |
| `t5_maintain_bugfix` | 6,898 | 7,455 (**1.08×**) | 8, 6 | 9, 11 | $0.92 | **$1.09** |

## 4. Follow-Up: The `v0.5.1` API Guide

GoCake `v0.5.0` agents spent most of their tokens looking up framework APIs. `v0.5.1` puts a complete, tested API guide in the `AGENTS.md` that `gocake new --api` generates. A third session (`798903708e59b8ae`, 8 trials) ran a pre-release build of that guide against Plain Go on the **two Build tasks only**, with the same model, prompt, limits, and acceptance tests. All 8 trials were accepted.

| Task | `gocake_v050` (S2) | With the guide (S3) | `plain_go` (S3) | Guide / `plain_go` (S3) | Cost: guide vs. `plain_go` (S3) |
|---|---:|---:|---:|---:|---:|
| `t1_build_crud` | 1,009,576 | **290,425** | 197,002 | 1.47× | $1.09 vs. $1.18 |
| `t2_build_auth_scope` | 2,527,102 | **341,134** | 269,129 | 1.27× | $1.43 vs. $1.67 |

- Total tokens fell by **71.2%** on `t1` and **86.5%** on `t2` compared with `v0.5.0`. The `v0.5.0` trials come from the earlier session.
- The guide was measured **before its final review fixes**, which changed parts of its examples and wording. The released text has not been re-measured.
- The Change and Maintain tasks have **not** been run with the guide, so this says nothing about them.
- The guide's examples use different resources, but they cover the same kinds of work as these two tasks.

## 5. Engineering Interpretation: Why the Numbers Look This Way

1. **Pretraining familiarity likely dominates small tasks.** Coding models appear to have Go's standard library (`net/http`, `database/sql`, `encoding/json`) deeply memorized: the Plain Go arm finished in **4–8 turns** in session 2 with little API discovery. Any framework outside the standard library requires extra tool turns to inspect signatures and conventions; because every turn re-reads the growing conversation prefix, **91.2%** of GoCake `v0.5.0`'s total token count (`1,037,447 / 1,137,732`) is **prompt cache reads**, while newly generated **output tokens** are only **1.33×** Plain Go.
2. **Tokens fell between `v0.4.0` and `v0.5.0`.** `v0.5.0` added `cake capabilities show [topic]`, `cake inspect --resource`, and a task-indexed `AGENTS.md`, alongside other API changes; the study does not separate their effects. It cut `t1_build_crud` tokens by **44.1%** and `t2_build_auth_scope` tokens/accepted by **60.8%** (raising `t2` acceptance from 50% to 100%).
3. **The gap was smallest on the Maintain task.** On `t5_maintain_bugfix` (diagnosing and fixing two real regressions in an existing authenticated app), `gocake_v050` reached **1.74× total tokens**, **1.17× non-cache tokens**, **1.08× output tokens**, and **$1.09 vs. $0.92 cost** compared to `plain_go`.
4. **What these small tasks do not price in:** The `plain_go` solutions pass the SQLite acceptance suite without building 3-DB portability (SQLite + PostgreSQL + MariaDB), fail-closed scaffold write policies, deterministic OpenAPI 3.1 / TypeScript contract exports, or uniform multi-resource conventions. Whether those features save tokens on larger applications was not measured here; [Study 1](../case-study-gophercrm-history/) describes a larger codebase but makes no token claim.
5. **Lookups were the main target.** `t2_build_auth_scope` took **28 turns** on `gocake_v050` because JWT login and tenant-scoped scaffolds span several framework packages. The `v0.5.1` guide addresses this with one worked example, and `t2` took **6 turns** with it.

## 6. Threats to Validity & Scope

- **Small per-task sample size (`n = 2` per task per arm; 40 trials in the main study, 8 in the follow-up):** Sufficient to detect large structural gaps (such as `v0.4.0` vs. `plain_go` and `v0.5.0`'s `t1`/`t2` improvements), but insufficient for tight confidence intervals on small single-digit deltas (`t3`, `t4`, `t5`).
- **Small-application scope:** Each task adds or changes one small feature (`projects`, `notes`, or `items` and its webhooks). They mostly measure framework discovery cost, not maintenance across many resources.
- **Agent CLI version:** The coding-agent CLI had a different patch version in each of the three sessions. Each session includes its own `plain_go` arm as a control.
- **Single pinned coding model:** Relative multipliers will change as models gain familiarity with GoCake or alter tool-calling behavior.
