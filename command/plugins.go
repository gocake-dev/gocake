package command

import (
	"context"

	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/realtime"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

// PluginTargets holds the optional application subsystems into which
// WirePlugins fans out registered plugins. Any nil field is skipped.
type PluginTargets struct {
	Container   *core.Container
	Events      *event.Manager
	Routes      *routing.RouteCollection
	Templates   *view.Templates
	Migrations  *migrations.Source
	Permissions *authorization.PermissionRegistry
	Jobs        *jobs.Registry
	Realtime    *realtime.Hub
	Middleware  *cakehttp.MiddlewareQueue
	Commands    *console.CommandCollection
}

// WirePlugins runs all enabled plugin hooks on plugins against every non-nil
// target in targets in a single startup call:
//
//  1. plugins.Bootstrap(ctx)
//  2. plugins.Services(ctx, targets.Container)
//  3. event.PluginEvents(plugins, targets.Events)
//  4. routing.PluginRoutes(plugins, targets.Routes)
//  5. view.PluginTemplates(plugins, targets.Templates) (templates, cells, and slots)
//  6. migrations.PluginMigrations(plugins, targets.Migrations)
//  7. authorization.PluginPermissions(plugins, targets.Permissions)
//  8. jobs.PluginJobs(plugins, targets.Jobs)
//  9. realtime.PluginRealtime(plugins, targets.Realtime)
//  10. cakehttp.PluginMiddleware(plugins, targets.Middleware)
//  11. console.PluginConsole(plugins, targets.Commands)
//
// Pass app.Plugins() (from *cakehttp.BaseApplication) so installing a plugin
// only requires app.AddPlugin(...) without manually maintaining separate
// fan-out calls per subsystem.
func WirePlugins(ctx context.Context, plugins *core.PluginCollection, targets PluginTargets) error {
	if plugins == nil {
		return nil
	}
	if err := plugins.Bootstrap(ctx); err != nil {
		return err
	}
	if targets.Container != nil {
		if err := plugins.Services(ctx, targets.Container); err != nil {
			return err
		}
	}
	if targets.Events != nil {
		event.PluginEvents(plugins, targets.Events)
		if targets.Container != nil {
			if err := event.RegisterPluginEventListeners(ctx, plugins, targets.Events, targets.Container); err != nil {
				return err
			}
		}
	}
	if targets.Routes != nil {
		routing.PluginRoutes(plugins, routing.NewRouteBuilder(targets.Routes, "/", nil))
	}
	if targets.Templates != nil {
		view.PluginTemplates(plugins, targets.Templates)
	}
	if targets.Migrations != nil {
		migrations.PluginMigrations(plugins, targets.Migrations)
	}
	if targets.Permissions != nil {
		authorization.PluginPermissions(plugins, targets.Permissions)
	}
	if targets.Jobs != nil {
		jobs.PluginJobs(plugins, targets.Jobs)
	}
	if targets.Realtime != nil {
		realtime.PluginRealtime(plugins, targets.Realtime)
	}
	if targets.Middleware != nil {
		cakehttp.PluginMiddleware(plugins, targets.Middleware)
	}
	if targets.Commands != nil {
		console.PluginConsole(plugins, targets.Commands)
	}
	return nil
}
