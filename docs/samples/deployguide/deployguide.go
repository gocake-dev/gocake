// Package deployguide holds tested samples for github.com/gocake-dev/gocake/deploy.
package deployguide

import (
	"context"
	"io"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/deploy"
)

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
