package event

import (
	"context"
	"errors"
	"fmt"

	"github.com/gocake-dev/gocake/core"
)

// ErrInvalidEventListener is returned when a plugin's EventListeners hook
// names a service that does not implement Subscriber.
var ErrInvalidEventListener = errors.New("event: listener does not implement event.Subscriber")

// DispatcherApplication is an application with an event manager, CakePHP's
// EventDispatcherInterface on an application.
type DispatcherApplication interface {
	EventManager() *Manager
}

// EventsPlugin is a plugin that attaches listeners to the application's
// event manager, CakePHP's PluginInterface::events.
type EventsPlugin interface {
	core.Plugin
	Events(em *Manager) *Manager
}

// EventListenersPlugin is a plugin that lists service IDs to resolve and
// subscribe as event listeners during startup, CakePHP's
// PluginInterface::eventListeners.
type EventListenersPlugin interface {
	core.Plugin
	EventListeners() []string
}

// ServiceResolver resolves a service by ID; *core.Container implements it.
type ServiceResolver interface {
	Get(ctx context.Context, id string) (any, error)
}

// PluginEvents passes em through the Events method of every plugin in
// plugins whose events hook is enabled, in order (CakePHP's
// BaseApplication::pluginEvents).
func PluginEvents(plugins *core.PluginCollection, em *Manager) *Manager {
	if plugins == nil || em == nil {
		return em
	}
	for p := range plugins.With(core.HookEvents) {
		if ep, ok := p.(EventsPlugin); ok {
			if next := ep.Events(em); next != nil {
				em = next
			}
		}
	}
	return em
}

// RegisterPluginEventListeners resolves every service ID named by plugins
// implementing EventListenersPlugin (whose events hook is enabled) through
// resolver and subscribes it on em. Any resolved value that does not
// implement Subscriber returns an error wrapping ErrInvalidEventListener.
func RegisterPluginEventListeners(ctx context.Context, plugins *core.PluginCollection, em *Manager, resolver ServiceResolver) error {
	if plugins == nil || em == nil {
		return nil
	}
	for p := range plugins.With(core.HookEvents) {
		lp, ok := p.(EventListenersPlugin)
		if !ok {
			continue
		}
		for _, id := range lp.EventListeners() {
			if resolver == nil {
				return fmt.Errorf("plugin %s: %s: %w (no service container)", p.Name(), id, ErrInvalidEventListener)
			}
			val, err := resolver.Get(ctx, id)
			if err != nil {
				return fmt.Errorf("plugin %s: resolve event listener %s: %w", p.Name(), id, err)
			}
			sub, ok := val.(Subscriber)
			if !ok {
				return fmt.Errorf("plugin %s: %s (%T): %w", p.Name(), id, val, ErrInvalidEventListener)
			}
			em.Subscribe(sub)
		}
	}
	return nil
}
