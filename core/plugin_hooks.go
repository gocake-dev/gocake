package core

import (
	"context"
	"fmt"
)

// PluginApplication is an application with plugins, CakePHP's
// PluginApplicationInterface. console.CommandRunner bootstraps its plugins
// after the application and adds their commands after the application's;
// cakehttp.Server adds their middleware after the application's. Routes
// are connected by the application, which calls routing.PluginRoutes.
type PluginApplication interface {
	Plugins() *PluginCollection
}

// BootstrapPlugin is a plugin with start-up work: CakePHP's
// PluginInterface::bootstrap. A CakePHP plugin's default bootstrap runs
// its config/bootstrap.php; Go cannot load code from a file, so the
// plugin type's Bootstrap method plays that file's part, and a plugin
// without one has nothing to do. plugins is the application's
// collection, which a plugin may add plugins to (CakePHP passes the
// application, whose addPlugin does that); plugins added that way are
// bootstrapped in the same run.
//
// The hooks that take types of other packages are interfaces of those
// packages: routing.RoutesPlugin, cakehttp.MiddlewarePlugin,
// console.ConsolePlugin, event.EventsPlugin, migrations.MigrationsPlugin,
// view.TemplatesPlugin, authorization.PermissionsPlugin, and downstream
// jobs/realtime plugin interfaces using core.HookJobs and core.HookRealtime.
type BootstrapPlugin interface {
	Plugin
	Bootstrap(ctx context.Context, plugins *PluginCollection) error
}

// ContainerApplication is an application that owns a service container,
// CakePHP's ContainerApplicationInterface.
type ContainerApplication interface {
	Container() *Container
}

// ServicesPlugin is a plugin that registers services in the application's
// container, CakePHP's PluginInterface::services.
type ServicesPlugin interface {
	Plugin
	Services(ctx context.Context, container *Container) error
}

// Services is the no-op default for BasePlugin, matching CakePHP's
// BasePlugin::services.
func (p *BasePlugin) Services(context.Context, *Container) error { return nil }

// Services runs the Services method of every plugin whose services hook is
// enabled, in order, CakePHP's BaseApplication::pluginServices.
func (c *PluginCollection) Services(ctx context.Context, container *Container) error {
	for p := range c.With(HookServices) {
		sp, ok := p.(ServicesPlugin)
		if !ok {
			continue
		}
		if err := sp.Services(ctx, container); err != nil {
			return fmt.Errorf("plugin %s: services: %w", p.Name(), err)
		}
	}
	return nil
}

// Bootstrap runs the Bootstrap method of every plugin whose bootstrap
// hook is enabled, in order, CakePHP's BaseApplication::pluginBootstrap.
// The first error ends the run; it names the plugin.
func (c *PluginCollection) Bootstrap(ctx context.Context) error {
	for p := range c.With(HookBootstrap) {
		b, ok := p.(BootstrapPlugin)
		if !ok {
			continue
		}
		if err := b.Bootstrap(ctx, c); err != nil {
			return fmt.Errorf("plugin %s: bootstrap: %w", p.Name(), err)
		}
	}
	return nil
}
