---
title: "Case Study: GopherCRM v1 vs. v2 on GoCake"
group: "Architecture"
weight: 90
description: "Study 1 — reproducible historical codebase size, maintenance anatomy, and feature-coverage analysis comparing a hand-assembled Go CRM (v1) against a GoCake v0.4.0 headless API rewrite (v2.0.0-alpha.1)."
---

This study documents **empirical, reproducible measurements** comparing two real implementations of the same product domain:

1. **GopherCRM v1** ([`florinel-chis/GopherCRM`](https://github.com/florinel-chis/GopherCRM)): a production-stable self-hosted CRM built directly on standard Go libraries and hand-wired packages (router, ORM/SQL helpers, JWT/OIDC/SCIM, background workers, webhooks, and React UI) without a full-stack convention framework.
2. **GopherCRM v2** ([`gocake-dev/gophercrm`](https://github.com/gocake-dev/gophercrm), `v2.0.0-alpha.1`): a headless JSON API + React/Vite rewrite built on **GoCake `v0.4.0`** (`scaffold.NewAPI`, `*orm.Table[E]`, `authentication.NewJWTFlow`, `authorization.RolePermissionPolicy`, `jobs.RunEmbedded`, and `client.NewSafeHTTPClient`).

> **Scope & Epistemic Discipline:** This page is **Study 1 (Historical Evidence)**. It reports exact codebase measurements and maintenance commit anatomy from frozen git commits. Because GopherCRM v1 and v2 were built at different times with different feature scopes and incomplete historical session logs, **Study 1 does not claim a causal historical token multiplier**. Controlled, matched-task token measurements are reported in [Study 2 (Controlled Build–Change–Maintain Benchmark)](../case-study-controlled-benchmark/).

## 1. Reproducible Codebase Size Across Frozen Snapshots

Every figure below is computed directly from git trees (`git ls-tree -r` + `git show`), separating handwritten production code, generated Go code (`Code generated ... DO NOT EDIT` or `/gen/`), and test/story files.

| Snapshot | Handwritten Go LOC | Generated Go LOC | Total Non-Test Go LOC | Go Test LOC | Prod TS/TSX LOC | Test/Story TS LOC |
|---|---:|---:|---:|---:|---:|---:|
| `v1.0.0` (initial v1 release) | 22,370 (98 files) | 7,096 (26 files) | 29,466 | 31,983 | 13,408 (77 files) | 11,583 |
| `v1.4.0` (mature v1 release) | 85,818 (359 files) | 7,849 (34 files) | 93,667 | 203,755 | 37,935 (210 files) | 53,264 |
| `v1 HEAD` (`33f8b385`) | 89,192 (367 files) | 7,849 (34 files) | 97,041 | 207,021 | 38,024 (210 files) | 53,698 |
| `v2` pre-hardening (`19f1913` / `2aafb73`) | 7,983 (64 files) | 0 | 7,983 | 3,617 | 4,236 (28 files) | 2,155 |
| **`v2.0.0-alpha.1`** (hardened monorepo) | **8,990 (67 files)** | **0** | **8,990** | **5,702** | **4,236 (28 files)** | **2,148** |

### Key Structural Observations
- **Surface area compression:** Even after production hardening (fail-closed secrets, atomic CLI administrator bootstrap, post-routing rate limiting, `TRUSTED_PROXIES` guard, database readiness probe, bounded pagination, verified-email portal isolation, and multi-DB portability tests across SQLite, PostgreSQL, and MariaDB), GopherCRM `v2.0.0-alpha.1` has **8,990 non-test Go LOC across 67 files** — **3.28× smaller** than `v1.0.0` (29,466 LOC) and **10.79× smaller** than `v1 HEAD` (97,041 LOC).
- **Zero code generation:** `v1` carried 7,096–7,849 lines of generated Go glue (`sqlc` / OpenAPI / scaffolding artifacts) that still had to be kept synchronized across schema changes. `v2` uses GoCake's generic `*orm.Table[E]` and `*scaffold.Scaffold[E]` directly with **0 generated Go lines**.
- **Where the lines went:** In `v2`, standard CRUD handlers, JSON negotiation, pagination, sorting, filtering, JWT/refresh token rotation, RBAC policy wiring, transactional DB job queues, and outbound SSRF egress controls are inherited from GoCake `v0.4.0` rather than re-implemented per resource.

## 2. Honest Feature-Coverage Disclosure

Direct line-count ratios must be read alongside feature scope. `v2.0.0-alpha.1` covers the core CRM workflow (Leads, Customers, Companies, Deals & Pipeline, Products & Quotes + public quote approval, Tickets & Customer Portal, Tasks & Labels, Roles & Audit Logs, API Keys, Signed Webhooks with retries, Public Forms with double opt-in, Event/Scheduled Automations, and Answer-Engine Visibility tracking), while **`v1.4.x` includes substantial additional production capabilities not yet ported to `v2`**, including:

- OpenID Connect (OIDC) SSO and SCIM 2.0 provisioning
- GDPR Article 17 personal-data erasure workflows and account lockout policies
- Import/export pipelines, extended reporting, and mature operational tooling backed by 207K lines of Go tests and 53K lines of frontend tests

See the repository README of [`gocake-dev/gophercrm`](https://github.com/gocake-dev/gophercrm) for the complete feature-by-feature parity matrix.

## 3. Maintenance Anatomy: Real Change Commit `33f8b385`

To understand why maintaining large hand-wired applications consumes high engineering effort and coding-agent context, we inspected a real maintenance commit on `v1 HEAD` (`33f8b385`):

- **Total touch surface:** 34 files changed, 1,526 insertions.
- **Line distribution:** only **7.1%** production Go logic, **81.4%** test scaffolding and fixture updates, and **11.5%** documentation/specification updates.
- **Implication for low-token maintenance:** When an application spans 367 production Go files and 628 Go test files without a single inspectable framework topology, each change requires loading large cross-cutting slices of custom plumbing and hand-rolled test harnesses before making a small business-logic edit. GoCake's `cake inspect --json` and declarative `*scaffold.Scaffold[E]` specifically target this discovery and maintenance tax.

## 4. Historical Coding-Agent Telemetry & Explicit Limitations

We also audited available historical coding-agent session logs (deduplicated by message ID to prevent streaming double-counting):

- **v1 logs (partial window only):** Recorded sessions covered a 13-day maintenance/feature window late in v1's history after 294 commits already existed — **27,798 model calls**, **22.5M output tokens** (22.8M including subagents), and **3.18B cache-read tokens**. Earlier v1 sessions (from initial bootstrap through `v1.0.0`) were not preserved.
- **v2 logs:** Selected build sessions totaled **~822K output tokens** (plus ~45K in review sessions).

**Why no historical token multiplier is claimed:**
1. The v1 log window is incomplete (missing initial build) and spans a far larger codebase and feature set than v2.
2. Coding-agent models, context sizes, and prompting workflows evolved between v1 and v2.
3. Fair token-efficiency claims require **controlled, matched-task experiments** holding the task specification, acceptance tests, model configuration, and tool permissions constant across arms — see [Study 2 (Controlled Build–Change–Maintain Benchmark)](../case-study-controlled-benchmark/).

## 5. Reproducibility

To verify the LOC table against the public repositories, run a tree-level line counter (`git ls-tree -r -z --name-only <ref>`) classifying `.go` files into `_test.go`, generated (`Code generated ... DO NOT EDIT` or `/gen/`), and handwritten production files, and `.ts`/`.tsx` files into test/story (`*.test.*`, `*.spec.*`, `*.stories.*`, `e2e/`, `__tests__/`) and production files on:

- `florinel-chis/GopherCRM` tags `v1.0.0`, `v1.4.0`, and commit `33f8b385`
- `gocake-dev/gophercrm` tag `v2.0.0-alpha.1`
