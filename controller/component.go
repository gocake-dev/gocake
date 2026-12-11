package controller

import (
	"context"
	"maps"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
)

// Component is a reusable unit of controller logic managed by a
// ComponentRegistry, CakePHP's Component. Components embed BaseComponent (or
// hold one) and optionally implement ComponentInitializer and the lifecycle
// callback interfaces.
type Component interface {
	baseComponent() *BaseComponent
}

// ComponentInitializer is optionally implemented by a Component to run
// constructor hook logic when constructed, CakePHP's Component::initialize.
type ComponentInitializer interface {
	Initialize(config map[string]any) error
}

// ComponentBeforeFilterer listens to Controller.initialize (Component::beforeFilter).
type ComponentBeforeFilterer interface {
	BeforeFilter(ctx context.Context, e *event.Event) error
}

// ComponentStartupper listens to Controller.startup (Component::startup).
type ComponentStartupper interface {
	Startup(ctx context.Context, e *event.Event) error
}

// ComponentBeforeRenderer listens to Controller.beforeRender (Component::beforeRender).
type ComponentBeforeRenderer interface {
	BeforeRender(ctx context.Context, e *event.Event) error
}

// ComponentBeforeRedirecter listens to Controller.beforeRedirect (Component::beforeRedirect).
type ComponentBeforeRedirecter interface {
	BeforeRedirect(ctx context.Context, e *event.Event) error
}

// ComponentAfterFilterer listens to Controller.shutdown (Component::afterFilter).
type ComponentAfterFilterer interface {
	AfterFilter(ctx context.Context, e *event.Event) error
}

// BaseComponent is embedded by controller components, CakePHP's Component.
// It provides per-instance configuration via core.InstanceConfig, access to
// the owning ComponentRegistry and Controller, lazy loading of declared inner
// components, and automatic event subscription for lifecycle callbacks.
type BaseComponent struct {
	*core.InstanceConfig
	registry           *ComponentRegistry
	owner              Component
	components         map[string]map[string]any
	componentInstances map[string]Component
}

func (c *BaseComponent) baseComponent() *BaseComponent { return c }

// Init initializes BaseComponent with its concrete owner, registry, default
// configuration, runtime configuration, and optional declared inner
// components. If owner implements ComponentInitializer, Initialize(config) is
// called at the end, matching CakePHP's Component::__construct.
func (c *BaseComponent) Init(owner Component, registry *ComponentRegistry, defaults, config map[string]any, inner map[string]map[string]any) error {
	c.owner = owner
	c.registry = registry
	c.InstanceConfig = core.NewInstanceConfig(defaults)
	if len(config) > 0 {
		if err := c.MergeConfig(config); err != nil {
			return err
		}
	}
	if len(inner) > 0 {
		c.components = normalizeComponentMap(inner)
	}
	if init, ok := owner.(ComponentInitializer); ok {
		if err := init.Initialize(config); err != nil {
			return err
		}
	}
	return nil
}

// Registry returns the ComponentRegistry managing this component.
func (c *BaseComponent) Registry() *ComponentRegistry { return c.registry }

// Controller returns the controller this component is bound to, or nil when
// its registry has no controller.
func (c *BaseComponent) Controller() Controller {
	if c.registry == nil {
		return nil
	}
	return c.registry.Controller()
}

// Component returns a declared inner component by alias, lazy-loading it from
// the registry on first access with enabled=false by default (matching
// Component::__get). If name is not in the component's declared inner
// components, it returns (nil, nil).
func (c *BaseComponent) Component(name string) (Component, error) {
	if c.componentInstances != nil {
		if inst, ok := c.componentInstances[name]; ok {
			return inst, nil
		}
	}
	cfg, declared := c.components[name]
	if !declared {
		return nil, nil
	}
	merged := map[string]any{"enabled": false}
	maps.Copy(merged, cfg)
	inst, err := c.registry.Load(name, merged)
	if err != nil {
		return nil, err
	}
	if c.componentInstances == nil {
		c.componentInstances = map[string]Component{}
	}
	c.componentInstances[name] = inst
	return inst, nil
}

// ImplementedEvents returns the event bindings for the lifecycle callback
// interfaces implemented by the component, CakePHP's
// Component::implementedEvents.
func (c *BaseComponent) ImplementedEvents() []event.Binding {
	target := any(c.owner)
	if target == nil {
		target = c
	}
	var bindings []event.Binding
	if l, ok := target.(ComponentBeforeFilterer); ok {
		bindings = append(bindings, event.Bind("Controller.initialize", event.Func(l.BeforeFilter)))
	}
	if l, ok := target.(ComponentStartupper); ok {
		bindings = append(bindings, event.Bind("Controller.startup", event.Func(l.Startup)))
	}
	if l, ok := target.(ComponentBeforeRenderer); ok {
		bindings = append(bindings, event.Bind("Controller.beforeRender", event.Func(l.BeforeRender)))
	}
	if l, ok := target.(ComponentBeforeRedirecter); ok {
		bindings = append(bindings, event.Bind("Controller.beforeRedirect", event.Func(l.BeforeRedirect)))
	}
	if l, ok := target.(ComponentAfterFilterer); ok {
		bindings = append(bindings, event.Bind("Controller.shutdown", event.Func(l.AfterFilter)))
	}
	return bindings
}

// DebugInfo returns a summary of the component's inner components, implemented
// events, and configuration, CakePHP's Component::__debugInfo.
func (c *BaseComponent) DebugInfo() map[string]any {
	comps := make(map[string]map[string]any, len(c.components))
	for k, v := range c.components {
		cp := maps.Clone(v)
		if cp == nil {
			cp = map[string]any{}
		}
		comps[k] = cp
	}
	events := map[string]string{}
	target := any(c.owner)
	if target == nil {
		target = c
	}
	if _, ok := target.(ComponentBeforeFilterer); ok {
		events["Controller.initialize"] = "beforeFilter"
	}
	if _, ok := target.(ComponentStartupper); ok {
		events["Controller.startup"] = "startup"
	}
	if _, ok := target.(ComponentBeforeRenderer); ok {
		events["Controller.beforeRender"] = "beforeRender"
	}
	if _, ok := target.(ComponentBeforeRedirecter); ok {
		events["Controller.beforeRedirect"] = "beforeRedirect"
	}
	if _, ok := target.(ComponentAfterFilterer); ok {
		events["Controller.shutdown"] = "afterFilter"
	}
	cfg := map[string]any{}
	if c.InstanceConfig != nil {
		cfg = maps.Clone(c.Config())
	}
	return map[string]any{
		"components":        comps,
		"implementedEvents": events,
		"_config":           cfg,
	}
}
