package settings

import (
	"context"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

// AuditPlugin is a plugin with a type of its own. Registering it makes it
// what a plugin collection creates for the name "Audit".
type AuditPlugin struct {
	*core.BasePlugin
}

func init() {
	core.RegisterPlugin("Audit", func(opts core.PluginOptions) core.Plugin {
		return &AuditPlugin{BasePlugin: core.NewBasePlugin(opts)}
	})
}

// Plugins are the application's plugins, in the order their hooks run:
// Audit without its routes, and DebugKit, a directory of templates and
// settings under App.paths.plugins, only in debug mode and only when it
// is installed.
var Plugins = []core.PluginLoad{
	{Name: "Audit", Options: core.PluginOptions{Hooks: map[core.Hook]bool{core.HookRoutes: false}}},
	{Name: "DebugKit", OnlyDebug: true, Optional: true},
}

// LoadPlugins adds Plugins to the collection of a web server.
func LoadPlugins(plugins *core.PluginCollection) error {
	return plugins.AddFromConfig(Plugins, false)
}

// Bootstrap gives the plugin's setting its default, unless the
// application set it already.
func (p *AuditPlugin) Bootstrap(_ context.Context, _ *core.PluginCollection) error {
	if core.AppConfig().Check("Audit.header") {
		return nil
	}
	return core.AppConfig().Write("Audit.header", "X-Audited")
}

// Middleware adds a middleware that marks every response with the
// header the setting Audit.header names.
func (p *AuditPlugin) Middleware(queue *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return queue.Add(cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		resp, err := next.Handle(req)
		if err != nil {
			return nil, err
		}
		if name, ok := core.AppConfig().Read("Audit.header").(string); ok {
			resp.Header().Set(name, "yes")
		}
		return resp, nil
	}))
}

// PluginReport describes each plugin in a line: whether the application
// loads it, and whether the installer's list has it.
func PluginReport(config *core.Configure, installerFile string) ([]string, error) {
	installed, err := core.PluginConfig{Config: config, InstallerFile: installerFile, Load: Plugins}.InstalledPlugins()
	if err != nil {
		return nil, err
	}
	lines := make([]string, 0, len(installed))
	for _, p := range installed {
		switch {
		case p.IsUnknown:
			lines = append(lines, p.Name+": loaded, not installed")
		case p.IsLoaded:
			lines = append(lines, p.Name+": loaded from "+p.Path)
		default:
			lines = append(lines, p.Name+": installed, not loaded")
		}
	}
	return lines, nil
}
