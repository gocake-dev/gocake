---
title: "Case Study: Controlled Build–Change–Maintain Token Benchmark"
group: "Architecture"
weight: 91
description: "Study 2 — controlled, matched-task coding-agent benchmark comparing Plain Go, GoCake v0.4.0, GoCake v0.5.0, and GoCake v0.5.1 across five Build, Change, and Maintain tasks."
---

This study is **Study 2 (Controlled Experiment)**, complementing [Study 1 (Historical GopherCRM v1 vs. v2 Analysis)](../case-study-gophercrm-history/). Whereas Study 1 measures codebase surface area on a real multi-resource application, Study 2 holds the task specification, acceptance test suite, coding-agent configuration, and offline execution environment constant to measure **actual coding-agent token consumption, turn count, acceptance rate, and API cost** across four arms:

1. **`plain_go`:** Standard-library Go (`net/http`, `database/sql`, `encoding/json`, SQLite) with no web framework.
2. **`gocake_v040`:** Headless GoCake `v0.4.0` JSON API (`scaffold.NewAPI`, `*orm.Table[E]`, `migrations`, `cake inspect --summary`).
3. **`gocake_v050`:** Headless GoCake `v0.5.0` JSON API with fail-closed `Writes`, `cake inspect --resource`, offline AST-verified `cake capabilities show`, and the short `v0.5.0` starter `AGENTS.md`.
4. **`gocake_v051`:** Released GoCake `v0.5.1` JSON API shipping the self-contained, 3-DB-tested API guide in `AGENTS.md` and expanded `cake capabilities` coverage.

> **Epistemic Discipline:** We publish every measured result — including where Plain Go uses fewer total tokens than GoCake. Moving from `v0.4.0` to `v0.5.0` and then to released `v0.5.1` cut GoCake's total tokens per accepted trial by **76.7%** (`1,627,811 → 1,137,732 → 378,817`), reduced mean turns from **18.3 → 15.8 → 6.9** (vs. **6.0** for Plain Go), cut newly generated **output tokens** to **0.82×** Plain Go (**18.1% fewer output tokens**), and reached **API cost parity** across all five tasks combined (**$1.32 vs. $1.33 per accepted trial**), while total tokens (including cached re-reads of the 19.7 KB `AGENTS.md` guide) averaged **1.53×** Plain Go (`0.99×–1.04×` on Build, `1.32×` on Maintain, and `1.96×–2.20×` on Change).

## 1. Frozen Experimental Protocol

All 68 valid trials across four sessions (20 baseline trials in session `b954ea3950f6804a`; 20 paired `v0.5.0` trials in session `16506f886824d6e2`; 8 pre-release guide trials on Build tasks in session `798903708e59b8ae`; and 20 paired released `v0.5.1` trials across all five tasks in session `b3dedfd8803e0511`) ran under identical deterministic rules:

- **Identical neutral prompt header:** Every arm received the exact same neutral instruction (*"Inspect the repository and its README, implement the requested task cleanly following the project's existing conventions, and run `go test ./...` before finishing"*) plus the verbatim task specification. Zero arm-specific hints were injected into prompts.
- **Identical hidden black-box HTTP acceptance tests:** After the agent exited, the harness copied the task's hidden `*_acceptance_test.go` (targeting only `NewTestHandler(t *testing.T) http.Handler` over HTTP) into the workspace and ran the full `go test -p 1 -count=1 -json ./...` suite. Both existing baseline tests and all hidden acceptance tests had to pass for a trial to be marked **accepted**.
- **Strict offline isolation:** Every trial ran in a fresh temporary copy of the frozen fixture with `GOPROXY=off`, `GOWORK=off`, a single pinned frontier coding-agent model (pinned identically across all 68 trials), 30-turn cap, 600-second timeout, and strict JSON usage validation (`0` invalid-usage trials in the recorded dataset).
- **Counterbalanced ordering & drift control:** Arm execution order alternated across both task index and repetition number (`n = 2` repetitions per task per arm). Every session ran its own paired `plain_go` arm as a same-session drift control.
- **Token accounting:** Primary metrics divide **all** tokens spent across all attempts (including failed or capped attempts) by the number of **accepted** trials (`tokens / accepted`). We report **Total Tokens** (`input + cache_creation + cache_read + output`), **Non-Cache Tokens** (`input + cache_creation + output`), **Output Tokens**, **Cache-Read Tokens**, **Mean Turns**, and **Cost / Accepted** separately.

### Five Benchmark Tasks (`Build → Change → Maintain`)

| Task ID | Phase | Description |
|---|---|---|
| `t1_build_crud` | Build | Add a `/api/v1/projects` JSON CRUD resource with validation, a status filter, and pagination to a blank starter app. |
| `t2_build_auth_scope` | Build | Add registration, login with Bearer tokens, and a `/api/v1/notes` CRUD resource isolated per organization (`401` without a valid token; `403` or `404` for another organization's note). |
| `t3_change_zero_toggle` | Change | Add archiving to an existing items API: a persisted `is_archived` field changed only by idempotent `archive` and `unarchive` endpoints, plus an `archived` list filter. |
| `t4_change_webhook_ssrf` | Change | Add webhook registration and an on-request signed test ping (HMAC-SHA256), with a timeout, no redirects, and SSRF protection at both registration and ping time. |
| `t5_maintain_bugfix` | Maintain | Fix two reported bugs in an authenticated items API (empty lists that are not `[]`; updates that cannot clear a description and can move an item to another organization), write `IMPACT.md`, and add regression tests. |

## 2. Aggregate Results (60 Full-Suite Trials Across 3 Paired Sessions)

| Experiment / Arm | Accepted | Total Tok / Accepted | Non-Cache Tok / Accepted | Output Tok / Accepted | Cache-Read Tok / Accepted | Mean Turns | Cost / Accepted |
|---|---:|---:|---:|---:|---:|---:|---:|
| Session 1 — `plain_go` (`b954ea3950f6804a`) | 10 / 10 (100%) | 273,412 | 56,640 | 13,932 | 216,772 | 7.1 | $1.36 |
| Session 1 — `gocake_v040` (`b954ea3950f6804a`) | 9 / 10 (90%) | 1,627,811 | 127,398 | 21,828 | 1,500,413 | 18.3 | $2.86 |
| Session 2 — `plain_go` drift control (`16506f886824d6e2`) | 10 / 10 (100%) | 241,107 | 54,760 | 13,557 | 186,348 | 5.8 | $1.24 |
| Session 2 — `gocake_v050` (`16506f886824d6e2`) | 10 / 10 (100%) | 1,137,732 | 100,286 | 17,997 | 1,037,447 | 15.8 | $2.24 |
| Session 4 — `plain_go` drift control (`b3dedfd8803e0511`) | 10 / 10 (100%) | 246,891 | 54,544 | 13,234 | 192,347 | 6.0 | $1.33 |
| **Session 4 — `gocake_v051` (`b3dedfd8803e0511`)** | **10 / 10 (100%)** | **378,817** | **61,676** | **10,836** | **317,141** | **6.9** | **$1.32** |

*(Session 3, `798903708e59b8ae`, was an 8-trial pre-release pilot of the API guide on `t1` and `t2` only — `290,425` and `341,134` total tokens/accepted vs. `197,002` and `269,129` for `plain_go`, all 8/8 accepted — which motivated shipping and measuring the full released `v0.5.1` suite in Session 4 above.)*

### Head-to-Head Progression

- **GoCake `v0.4.0` → `v0.5.0` → `v0.5.1`:**
  - Acceptance rate: **90% → 100% → 100%**.
  - Total tokens / accepted: **1,627,811 → 1,137,732 (-30.1%) → 378,817 (-66.7% vs. `v0.5.0`, -76.7% vs. `v0.4.0`)**.
  - Non-cache tokens / accepted: **127,398 → 100,286 (-21.3%) → 61,676 (-38.5% vs. `v0.5.0`, -51.6% vs. `v0.4.0`)**.
  - Output tokens / accepted: **21,828 → 17,997 (-17.6%) → 10,836 (-39.8% vs. `v0.5.0`, -50.4% vs. `v0.4.0`)**.
  - Mean turns: **18.3 → 15.8 → 6.9**.
  - Cost / accepted: **$2.86 → $2.24 (-21.6%) → $1.32 (-41.2% vs. `v0.5.0`, -53.9% vs. `v0.4.0`)**.
  - Same-session `plain_go` drift control remained stable across all sessions (`273,412` in S1 → `241,107` in S2 → `246,891` in S4; non-cache tokens `56,640 → 54,760 → 54,544`), confirming that the `v0.5.0` and `v0.5.1` gains reflect real discovery reductions rather than session noise.
- **Released GoCake `v0.5.1` vs. same-session `plain_go` (Session 4):**
  - Total tokens / accepted: **1.53×** (`378,817` vs. `246,891`).
  - Non-cache tokens / accepted: **1.13×** (`61,676` vs. `54,544`).
  - Output tokens / accepted: **0.82×** (`10,836` vs. `13,234` — **18.1% fewer generated tokens** than Plain Go).
  - Cost / accepted: **0.99×** (`$1.32` vs. `$1.33`; total session spend `$13.18` vs. `$13.27`).

## 3. Per-Task Breakdown

### Total Tokens / Accepted (and Acceptance Rate)

| Task | `gocake_v040` (S1) | `gocake_v050` (S2) | `gocake_v051` (S4) | `plain_go` (S4) | `v0.5.1` vs. `v0.5.0` | `v0.5.1` / `plain_go` (S4) |
|---|---:|---:|---:|---:|---:|---:|
| `t1_build_crud` | 1,805,024 (2/2) | 1,009,576 (2/2) | **205,415 (2/2)** | 197,002 (2/2) | **-79.7%** | **1.04×** |
| `t2_build_auth_scope` | 6,453,887 (1/2) | 2,527,102 (2/2) | **274,880 (2/2)** | 278,432 (2/2) | **-89.1%** | **0.99×** |
| `t3_change_zero_toggle` | 792,377 (2/2) | 738,673 (2/2) | **423,094 (2/2)** | 216,130 (2/2) | **-42.7%** | 1.96× |
| `t4_change_webhook_ssrf` | 1,113,767 (2/2) | 1,024,572 (2/2) | **685,823 (2/2)** | 311,808 (2/2) | **-33.1%** | 2.20× |
| `t5_maintain_bugfix` | 387,038 (2/2) | 388,738 (2/2) | **304,874 (2/2)** | 231,081 (2/2) | **-21.6%** | **1.32×** |

### Output Tokens, Turns, and Cost / Accepted (Session 4 Paired Comparison)

| Task | `plain_go` Out Tok | `gocake_v051` Out Tok | `plain_go` Turns | `gocake_v051` Turns | `plain_go` Cost | `gocake_v051` Cost |
|---|---:|---:|---:|---:|---:|---:|
| `t1_build_crud` | 13,903 | **7,996 (0.58×)** | 5, 5 | 6, 4 | $1.19 | **$0.92 (-22.6%)** |
| `t2_build_auth_scope` | 20,359 | **13,266 (0.65×)** | 6, 6 | 5, 5 | $1.69 | **$1.33 (-21.5%)** |
| `t3_change_zero_toggle` | 7,340 | **6,514 (0.89×)** | 4, 6 | 6, 9 | $0.91 | $1.15 (+25.5%) |
| `t4_change_webhook_ssrf` | 17,284 | 19,886 (1.15×) | 5, 6 | 10, 9 | $1.87 | $2.12 (+13.6%) |
| `t5_maintain_bugfix` | 7,282 | **6,518 (0.90×)** | 8, 9 | 7, 8 | $0.97 | $1.07 (+10.6%) |

## 4. Engineering Interpretation: Why the Numbers Look This Way

1. **Eliminating lookup turns collapsed the prompt-cache multiplier.** In `v0.5.0`, newly generated output tokens were already close to Plain Go (`1.33×`), yet total tokens were `4.72×` because agents spent ~10 extra tool turns discovering framework signatures (`15.8` turns vs. `5.8`), re-reading the growing conversation prefix on every call (**91.2%** prompt-cache reads). Putting a complete, tested ≤20 KB API guide directly in `AGENTS.md` in `v0.5.1` reduced mean turns to **6.9** (vs. **6.0** for Plain Go).
2. **Framework primitives reduced generated code (`0.82×` output tokens) and beat Plain Go on Build cost.** Once API lookup turns disappeared, GoCake's generic `*scaffold.Scaffold[E]`, `*orm.Table[E]`, and `authentication.NewJWTFlow` let the agent write **42.5% fewer output tokens** on `t1_build_crud` and **34.8% fewer output tokens** on `t2_build_auth_scope`, finishing **21.5%–22.6% cheaper** than Plain Go on both Build tasks and using fewer total tokens (`274,880` vs. `278,432`) on `t2_build_auth_scope`.
3. **Change and Maintain tasks also improved substantially (`-21.6%` to `-42.7%` vs. `v0.5.0`).** Even though the `AGENTS.md` guide uses unrelated example resources, its rules for partial updates, `orm.WriteZero`, custom actions (`LoadAuthorized`, `ScopedFind`), and error envelopes cut `t3_change_zero_toggle` tokens by **42.7%**, `t4_change_webhook_ssrf` tokens by **33.1%** (where agents still run one `cake capabilities show client` lookup for `client.NewSafeHTTPClient`), and `t5_maintain_bugfix` tokens by **21.6%** (`1.32×` Plain Go, `0.90×` output tokens).
4. **Why Change/Maintain total tokens remain `1.32×–2.20×` Plain Go on single-resource tasks:** Carrying the ~19.7 KB `AGENTS.md` guide in starting context adds ~5K cached input tokens per turn. On a tiny 1-resource fixture (`items_controller.go`), 1–3 extra turns (`7–10` vs. `5–6`) re-read that cached prefix; because prompt-cache reads are billed at a fraction of output tokens, the cost delta on `t3`–`t5` is only **$0.10–$0.25 per task**, offset by the **$0.27–$0.36 savings** on `t1`–`t2`.
5. **What these small tasks still do not price in:** The `plain_go` solutions pass the SQLite acceptance suite without building 3-DB portability (SQLite + PostgreSQL + MariaDB), fail-closed scaffold write policies, deterministic OpenAPI 3.1 / TypeScript contract exports, or uniform multi-resource conventions across dozens of tables (see [Study 1](../case-study-gophercrm-history/)).

## 5. Threats to Validity & Scope

- **Small per-task sample size (`n = 2` per task per arm per session; 68 trials total):** Sufficient to measure large structural improvements (`v0.4.0` → `v0.5.0` → `v0.5.1`), but too small for narrow confidence intervals on single-digit percentage differences such as the `$1.32` vs. `$1.33` aggregate cost parity.
- **Host-load timeout re-run disclosure:** During Session 4 (`b3dedfd8803e0511`), one initial `gocake_v051` `t4_change_webhook_ssrf` trial ran concurrently with heavy local container builds and hit the 600-second wall-clock timeout at `602.3s` before flushing its CLI usage footer (its session transcript recorded `708,135` total tokens across 10 model calls, and its workspace passed all 7 hidden acceptance tests). Per the protocol's zero-invalid-usage rule, that single invalid-usage row was re-run on an unloaded host under the identical 600-second / 30-turn cap, finishing in `278.0s` (`710,051` total tokens, 10 turns, 7/7 acceptance tests — within `0.3%` of the timed-out run's token count).
- **Guide proximity on Build tasks:** Although `AGENTS.md` uses different domain entities (`Rooms` and `Tools`), its worked examples cover CRUD scaffolding and JWT + tenant-scoped resources — the same architectural patterns exercised by `t1` and `t2`. `t3`, `t4`, and `t5` test adaptation to existing codebases and outbound SSRF webhooks not shown as full examples in the guide.
- **Agent CLI patch versions & single pinned model:** Each session ran on the current CLI patch release (`2.1.358` in Session 4) with its own paired `plain_go` control arm under a single pinned frontier coding model.
