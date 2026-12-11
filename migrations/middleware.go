package migrations

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
)

// PendingMigrationsError is returned by PendingMigrationsMiddleware when
// unapplied migrations are detected in debug mode. It carries HTTP status
// 503 Service Unavailable.
type PendingMigrationsError struct {
	Message string
	Pending map[string]string
}

func (e *PendingMigrationsError) Error() string { return e.Message }

// StatusCode returns HTTP 503 Service Unavailable.
func (e *PendingMigrationsError) StatusCode() int { return http.StatusServiceUnavailable }

// PendingMigrationsConfig configures PendingMigrationsMiddleware.
type PendingMigrationsConfig struct {
	// Connection is the datasource connection name (default "default").
	Connection string
	// Source holds the application's (and optionally plugins') migrations.
	Source *Source
	// CheckApp controls whether app migrations are checked (nil defaults to true).
	CheckApp *bool
	// Plugins lists plugin names to check on Source.
	Plugins []string
	// CheckAllPlugins, when true, checks every plugin registered on Source.
	CheckAllPlugins bool
	// SkipQueryKey is the query parameter name that bypasses the check
	// (default "skip-middleware-check").
	SkipQueryKey string
}

// PendingMigrationsMiddleware blocks HTTP requests in debug mode when
// application or plugin migrations have not been applied yet. It ports
// Migrations\Middleware\PendingMigrationsMiddleware.
type PendingMigrationsMiddleware struct {
	cfg PendingMigrationsConfig
}

var _ cakehttp.Middleware = (*PendingMigrationsMiddleware)(nil)

// NewPendingMigrationsMiddleware returns a middleware checking for pending
// migrations according to cfg.
func NewPendingMigrationsMiddleware(cfg PendingMigrationsConfig) *PendingMigrationsMiddleware {
	if cfg.Connection == "" {
		cfg.Connection = "default"
	}
	if cfg.SkipQueryKey == "" {
		cfg.SkipQueryKey = "skip-middleware-check"
	}
	return &PendingMigrationsMiddleware{cfg: cfg}
}

// Process implements cakehttp.Middleware.
func (m *PendingMigrationsMiddleware) Process(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
	debug, _ := core.AppConfig().Read("debug").(bool)
	if !debug || m.isSkipped(req) {
		return next.Handle(req)
	}
	pending, err := m.pendingMigrations(req.Context())
	if err != nil {
		return nil, err
	}
	if len(pending) == 0 {
		return next.Handle(req)
	}
	var keys, cmds []string
	if cmd, ok := pending["app"]; ok {
		keys = append(keys, "app")
		cmds = append(cmds, "`"+cmd+"`")
	}
	for _, p := range m.pluginList() {
		if cmd, ok := pending[p]; ok {
			keys = append(keys, p)
			cmds = append(cmds, "`"+cmd+"`")
		}
	}
	msg := fmt.Sprintf("Pending migrations need to be run for %s:\n%s",
		strings.Join(keys, ", "),
		strings.Join(cmds, ",\n"),
	)
	return nil, &PendingMigrationsError{Message: msg, Pending: pending}
}

func (m *PendingMigrationsMiddleware) isSkipped(req *cakehttp.ServerRequest) bool {
	if req == nil {
		return false
	}
	v := req.Query().Get(m.cfg.SkipQueryKey)
	return v != "" && v != "0" && !strings.EqualFold(v, "false")
}

func (m *PendingMigrationsMiddleware) pluginList() []string {
	if m.cfg.CheckAllPlugins && m.cfg.Source != nil {
		return m.cfg.Source.Plugins()
	}
	return m.cfg.Plugins
}

func (m *PendingMigrationsMiddleware) pendingMigrations(ctx context.Context) (map[string]string, error) {
	pending := map[string]string{}
	checkApp := m.cfg.CheckApp == nil || *m.cfg.CheckApp
	if checkApp {
		ok, err := m.allApplied(ctx, "", m.cfg.Source)
		if err != nil {
			return nil, err
		}
		if !ok {
			pending["app"] = "bin/cake migrations migrate"
		}
	}
	for _, plugin := range m.pluginList() {
		if m.cfg.Source == nil {
			continue
		}
		sub, exists := m.cfg.Source.Plugin(plugin)
		if !exists {
			continue
		}
		ok, err := m.allApplied(ctx, plugin, sub)
		if err != nil {
			return nil, err
		}
		if !ok {
			pending[plugin] = "bin/cake migrations migrate -p " + plugin
		}
	}
	return pending, nil
}

func (m *PendingMigrationsMiddleware) allApplied(ctx context.Context, plugin string, src *Source) (bool, error) {
	if src == nil || len(src.Migrations()) == 0 {
		return true, nil
	}
	var out, errBuf bytes.Buffer
	io := console.NewConsoleIo(console.NewConsoleOutput(&out), console.NewConsoleOutput(&errBuf), nil)
	mgr, err := NewManagerFactory(Options{
		"connection":      m.cfg.Connection,
		"plugin":          plugin,
		"migration_table": SchemaTableNameForPlugin(plugin),
	}).CreateManager(ctx, io, src, nil)
	if err != nil {
		return false, err
	}
	for _, mig := range src.Migrations() {
		applied, err := mgr.IsMigrated(ctx, mig.base().version)
		if err != nil {
			return false, err
		}
		if !applied {
			return false, nil
		}
	}
	return true, nil
}
