package routing

import (
	"testing"

	"github.com/gocake-dev/gocake/core"
)

// blogPlugin connects one route, as a plugin's config/routes.php would.
type blogPlugin struct{ *core.BasePlugin }

func (p blogPlugin) Routes(routes *RouteBuilder) {
	routes.Connect("/blog", map[string]string{"plugin": "Blog", "controller": "Posts", "action": "index"}, RouteOptions{})
}

// Ports: Core/BasePluginTest::testRoutesSkipMissingFile
//
// A plugin without routes must not break the application's routing, and
// a plugin's routes join the application's unless its routes hook is off.
func TestPluginRoutes(t *testing.T) {
	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := plugins.Add(core.NewBasePlugin(core.PluginOptions{Name: "Bare"})); err != nil {
		t.Fatal(err)
	}
	blog := blogPlugin{core.NewBasePlugin(core.PluginOptions{Name: "Blog"})}
	if err := plugins.Add(blog); err != nil {
		t.Fatal(err)
	}
	routes := NewRouteCollection()
	builder := NewRouteBuilder(routes, "/", nil)
	if got := PluginRoutes(plugins, builder); got != builder {
		t.Error("PluginRoutes returned another builder")
	}
	if n := len(routes.Routes()); n != 1 {
		t.Fatalf("%d routes connected, want the plugin's one", n)
	}

	blog.Disable(core.HookRoutes)
	routes = NewRouteCollection()
	PluginRoutes(plugins, NewRouteBuilder(routes, "/", nil))
	if n := len(routes.Routes()); n != 0 {
		t.Errorf("%d routes connected with the routes hook off, want 0", n)
	}
}
