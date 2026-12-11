package cakehttp

import "github.com/gocake-dev/gocake/core"

// MiddlewarePlugin is a plugin that adds middleware to the application's
// queue, CakePHP's PluginInterface::middleware. A plugin without the
// method leaves the queue as it is, as BasePlugin's default does.
type MiddlewarePlugin interface {
	core.Plugin
	Middleware(queue *MiddlewareQueue) *MiddlewareQueue
}

// PluginMiddleware passes queue through the Middleware method of every
// plugin of plugins whose middleware hook is enabled, in order, and
// returns the queue the last one returned: CakePHP's
// BaseApplication::pluginMiddleware. An application calls it from its own
// Middleware method, where the plugins' middleware should go.
func PluginMiddleware(plugins *core.PluginCollection, queue *MiddlewareQueue) *MiddlewareQueue {
	for p := range plugins.With(core.HookMiddleware) {
		if m, ok := p.(MiddlewarePlugin); ok {
			queue = m.Middleware(queue)
		}
	}
	return queue
}
