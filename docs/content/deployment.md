---
title: "Deployment"
linkTitle: "Deployment"
group: "Digging Deeper"
weight: 60
description: "Production preflight validation, zero-lock-in deployment generation for Docker, Fly.io, Railway, Render, and systemd+Caddy, and hardening checklist."
---

The package `github.com/gocake-dev/gocake/deploy` and the `cake deploy` CLI
commands (`deploy check`, `deploy init`, and `deploy run`, wired automatically
by `command.AddDefaultCommands`) provide zero-lock-in, single-command
production packaging for GoCake applications.

Every generated artifact—`Dockerfile`, `.dockerignore`, `.env.example`,
`fly.toml`, `railway.json`, `render.yaml`, systemd units, and `Caddyfile`—is
plain, editable configuration with no runtime dependency on GoCake's CLI.

| Command / API | Purpose |
|---|---|
| `cake deploy check` / `deploy.Check` | Validate production invariants (`DEBUG`, `SECURITY_SALT`, `APP_FULL_BASE_URL`, DB, migrations, mailer) |
| `cake deploy init` / `deploy.Init` | Generate editable deployment files for `docker`, `fly`, `railway`, `render`, or `systemd` |
| `cake deploy run` / `deploy.Run` | Gate deployments on `deploy.Check` and run `docker`, `flyctl`, or `railway` |

## Preflight validation (`cake deploy check`)

Run `cake deploy check` before shipping a release to verify production invariants:

- `DEBUG=false` (fails if debug mode is enabled or invalid).
- `SECURITY_SALT` is set, at least 32 bytes long, and not a development placeholder.
- `APP_FULL_BASE_URL` is a valid `https://` URL with a non-empty host (and no credentials, query, or fragment).
- `DATABASE_URL` is configured (or an explicit DB ping hook/connection is provided) and the database responds to a connectivity ping.
- No pending database migrations remain unapplied (via `MigrationSource` or `PendingMigrations`, skipped if neither is configured).
- Mailer transport is not `debug`, `memory`, or unset (`warn` by default; `fail` when `--strict` is set).
- Optional `CheckOptions.CustomChecks` (`[]func(ctx context.Context) CheckItem`) run with a timeout-bounded context and append application- or plugin-specific checks to the report.

```shell
cake deploy check
cake deploy check --strict
cake deploy check --strict --json
```

From Go code, call `deploy.Check` and evaluate `CheckReport.OK(strict)`:

```go
// CheckProductionConfig runs strict production preflight checks against the
// supplied environment lookup, database probe, and pending migration probe.
func CheckProductionConfig(
	ctx context.Context,
	lookup func(string) (string, bool),
	pingDB func(context.Context) error,
	pendingMigrations func(context.Context) ([]string, error),
) (deploy.CheckReport, bool) {
	report := deploy.Check(ctx, deploy.CheckOptions{
		LookupEnv:         lookup,
		Strict:            true,
		PingDB:            pingDB,
		PendingMigrations: pendingMigrations,
	})
	return report, report.OK(true)
}
```

Register custom preflight checks (such as Redis, object storage, or external
webhook secrets) via `CheckOptions.CustomChecks`:

```go
// CheckProductionWithCustomProbes appends application-specific preflight checks
// (each executed with a timeout-bounded context) to the standard CheckReport.
func CheckProductionWithCustomProbes(
	ctx context.Context,
	opts deploy.CheckOptions,
	pingRedis func(context.Context) error,
) deploy.CheckReport {
	opts.CustomChecks = append(opts.CustomChecks, func(probeCtx context.Context) deploy.CheckItem {
		if err := pingRedis(probeCtx); err != nil {
			return deploy.CheckItem{
				Name:        "redis",
				Status:      deploy.StatusFail,
				Message:     err.Error(),
				Remediation: "Verify REDIS_URL connectivity and firewall rules.",
			}
		}
		return deploy.CheckItem{
			Name:    "redis",
			Status:  deploy.StatusPass,
			Message: "Redis connection succeeded",
		}
	})
	return deploy.Check(ctx, opts)
}
```

## Generating deployment files (`cake deploy init`)

`cake deploy init` generates clean, deterministic deployment files for your
chosen platform and refuses to overwrite existing files unless `--force` is
passed:

| Target | Generated files | Notes |
|---|---|---|
| `docker` | `Dockerfile`, `.dockerignore`, `.env.example` | Multi-stage `golang:1.27` (`CGO_ENABLED=0`) on `gcr.io/distroless/static-debian12:nonroot`, port `8080`, `nonroot` user |
| `fly` | Docker files + `fly.toml` | `[deploy] release_command = "/app/app migrations migrate"`, `/healthz` check, optional `worker` process group (`--worker`) |
| `railway` | Docker files + `railway.json` | Dockerfile builder, `ON_FAILURE` restart policy, `/healthz` healthcheck |
| `render` | Docker files + `render.yaml` | Web service with `healthCheckPath: /healthz` and optional worker service (`--worker`) |
| `systemd` | `.env.example`, `<app>.service`, `Caddyfile` | Hardened unit (`DynamicUser=yes`, `EnvironmentFile`, `Restart=on-failure`, `NoNewPrivileges=true`), optional `<app>-worker.service`, and automatic HTTPS reverse proxy |

```shell
cake deploy init --target docker
cake deploy init --target fly --app my-app --worker
cake deploy init --target railway --port 8080
cake deploy init --target render --app my-app --worker
cake deploy init --target systemd --app my-app --domain app.example.com --worker
```

Supported flags:

- `--target` (`-t`): `docker`, `fly`, `railway`, `render`, or `systemd` (default `docker`).
- `--app` (`-a`): service and unit name (defaults to the sanitized directory name).
- `--dir` (`-d`): output directory (default `.`).
- `--port` (`-p`): internal HTTP port exposed by the app (default `8080`).
- `--worker` (`-w`): include a background jobs worker process/service running `/app/app jobs work`.
- `--force` (`-f`): overwrite existing files.
- `--domain`: domain name written to `Caddyfile` for the `systemd` target.

```go
// GenerateDeploymentFiles writes editable deployment configuration files for
// target into dir.
func GenerateDeploymentFiles(dir, app string, target deploy.Target, withWorker bool) (deploy.InitResult, error) {
	return deploy.Init(deploy.InitOptions{
		Target: target,
		Dir:    dir,
		App:    app,
		Port:   8080,
		Worker: withWorker,
	})
}
```

## Preflight-gated deployments (`cake deploy run`)

`cake deploy run` runs `deploy.Check` first, aborts if preflight fails, prints
the exact CLI command (`docker build -t <image> .`, `flyctl deploy`, or
`railway up`), and executes it without shell interpolation:

```shell
cake deploy run --target docker --tag my-app:v1.0.0 --dry-run
cake deploy run --target docker --tag my-app:v1.0.0
cake deploy run --target fly --strict
cake deploy run --target railway --strict
```

Supported flags:

- `--target` (`-t`): `docker`, `fly`, or `railway` (default `docker`).
- `--tag` (`-T`) / `--image` (`-i`): Docker image name and tag.
- `--dir` (`-d`): application directory (default `.`).
- `--strict`: fail preflight on warnings (such as `debug` or unset mailer transport).
- `--dry-run`: run preflight checks and print the deployment command without executing it.

```go
// RunDeployment runs preflight checks and executes (or previews with dryRun)
// the deployment command for target.
func RunDeployment(ctx context.Context, dir string, target deploy.Target, tag string, dryRun bool, out io.Writer, opts deploy.CheckOptions) error {
	return deploy.Run(ctx, deploy.RunOptions{
		Target:       target,
		Dir:          dir,
		Tag:          tag,
		DryRun:       dryRun,
		CheckOptions: opts,
		Stdout:       out,
	})
}
```

## Production hardening checklist

Before routing public traffic to a GoCake service:

1. **Secrets & environment**: Set `DEBUG=false`, generate a unique `SECURITY_SALT` (at least 32 random bytes), set `APP_FULL_BASE_URL` to your `https://` origin, and point `DATABASE_URL` and `MAILER_URL` at production services (see [Mailer](/mailer/)).
2. **Health probes**: Mount `cakehttp.NewHealthMiddleware` for `/healthz` liveness and `/readyz` dependency checks as shown in [HTTP & Client](/http/#health-checks-healthz-and-readyz).
3. **Reverse proxy trust**: Configure `ServerConfig.TrustedProxies` (or `TRUSTED_PROXIES`) with your load balancer or reverse proxy CIDRs as described in [Trusted proxies](/http/#trusted-proxies-cidr-allowlist) so `X-Forwarded-*` headers from untrusted clients are ignored.
4. **Security headers & CSRF**: Keep `SecurityHeadersMiddleware`, `CsrfProtectionMiddleware` (`HostPrefix: true`), and `CrossOriginProtectionMiddleware` enabled in your middleware queue (see [Security](/security/)).
5. **Migrations & workers**: Run `cake migrations migrate` as a release step before rolling traffic (see [Migrations](/migrations/)) and run dedicated background workers for queued tasks (see [Background Jobs](/jobs/) and [Console](/console/)).

```go
// ProductionServerAndHealth wires TrustedProxies and HealthMiddleware (/healthz
// and /readyz) onto a cakehttp.Server for production reverse-proxy deployments.
func ProductionServerAndHealth(app cakehttp.Application, trustedCIDRs string, pingDB func(context.Context) error) (*cakehttp.Server, *cakehttp.MiddlewareQueue, error) {
	prefixes, err := cakehttp.ParseTrustedProxies(trustedCIDRs)
	if err != nil {
		return nil, nil, err
	}
	queue := cakehttp.NewMiddlewareQueue().Add(
		cakehttp.NewHealthMiddleware(cakehttp.HealthConfig{
			Timeout: 2 * time.Second,
			Checks: map[string]cakehttp.HealthCheck{
				"db": pingDB,
			},
		}),
	)
	srv := cakehttp.NewServer(app, cakehttp.ServerConfig{
		TrustProxy:     true,
		TrustedProxies: prefixes,
	}, nil)
	return srv, queue, nil
}
```
