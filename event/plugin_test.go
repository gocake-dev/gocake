package event_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
)

type eventsHookPlugin struct {
	*core.BasePlugin
	eventName string
	called    bool
}

func (p *eventsHookPlugin) Events(em *event.Manager) *event.Manager {
	em.On(p.eventName, event.Func(func(_ context.Context, e *event.Event) error {
		p.called = true
		e.SetResult(true)
		return nil
	}))
	return em
}

type customSubscriber struct{}

func (c *customSubscriber) ImplementedEvents() []event.Binding {
	return []event.Binding{
		event.Bind("fake.event", event.Func(func(context.Context, *event.Event) error { return nil })),
		event.Bind("another.event", event.Func(func(context.Context, *event.Event) error { return nil })),
	}
}

type greeterService struct{}

func (g *greeterService) Greet(name string) string { return "Hello, " + name }

type diSubscriber struct {
	greeter      *greeterService
	lastGreeting string
}

func (d *diSubscriber) ImplementedEvents() []event.Binding {
	return []event.Binding{
		event.Bind("Greeting.before", event.Func(func(_ context.Context, e *event.Event) error {
			if name, ok := e.Data("name").(string); ok {
				d.lastGreeting = d.greeter.Greet(name)
			}
			return nil
		})),
	}
}

type listenerListPlugin struct {
	*core.BasePlugin
	ids      []string
	register func(ctx context.Context, c *core.Container) error
}

func (p *listenerListPlugin) EventListeners() []string { return p.ids }

func (p *listenerListPlugin) Services(ctx context.Context, c *core.Container) error {
	if p.register != nil {
		return p.register(ctx, c)
	}
	return nil
}

// Ports: Core/BasePluginTest::testEventsAreRegistered
//
// Plugins implementing EventsPlugin register their listeners on the
// application's event manager when the events hook is enabled.
func TestPluginEventsAreRegistered(t *testing.T) {
	plugins := core.NewPluginCollection(core.NewConfigure())
	on := &eventsHookPlugin{BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "On"}), eventName: "testTrue"}
	off := &eventsHookPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "Off", Hooks: map[core.Hook]bool{core.HookEvents: false}}),
		eventName:  "testOff",
	}
	for _, p := range []core.Plugin{on, off} {
		if err := plugins.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	em := event.NewManager()
	event.PluginEvents(plugins, em)
	if len(em.Listeners("testTrue")) == 0 {
		t.Fatal("expected listener on testTrue")
	}
	if len(em.Listeners("testOff")) != 0 {
		t.Fatal("disabled events hook attached listener")
	}
	ev := event.New("testTrue", nil, nil)
	if err := em.Dispatch(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if !on.called || ev.Result() != true {
		t.Errorf("called=%v result=%v", on.called, ev.Result())
	}
}

// Ports: Core/BasePluginTest::testEventListenersAreRegistered, Core/BasePluginTest::testEventListenersResolvedThroughContainer
//
// Plugin EventListeners are resolved through the application's shared
// container and subscribed on the application's event manager.
func TestPluginEventListenersResolvedThroughContainer(t *testing.T) {
	ctx := context.Background()
	const listenerID = "CustomTestEventListener"
	plugin := &listenerListPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "ListenerPlug"}),
		ids:        []string{listenerID},
		register: func(_ context.Context, c *core.Container) error {
			c.AddShared(listenerID, func(context.Context, *core.Container) (any, error) {
				return &customSubscriber{}, nil
			})
			return nil
		},
	}
	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := plugins.Add(plugin); err != nil {
		t.Fatal(err)
	}
	container := core.NewContainer(nil)
	if err := plugins.Services(ctx, container); err != nil {
		t.Fatal(err)
	}
	em := event.NewManager()
	if err := event.RegisterPluginEventListeners(ctx, plugins, em, container); err != nil {
		t.Fatal(err)
	}
	if len(em.Listeners("fake.event")) == 0 {
		t.Error("expected fake.event listener")
	}
	if len(em.Listeners("another.event")) == 0 {
		t.Error("expected another.event listener")
	}
	got, err := container.Get(ctx, listenerID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.(*customSubscriber); !ok {
		t.Errorf("resolved %T, want *customSubscriber", got)
	}
}

// Ports: Core/BasePluginTest::testEventListenersResolvedThroughContainerWithDependencyInjection
//
// A plugin event listener resolved through the container receives
// dependencies registered by the plugin's Services hook.
func TestPluginEventListenersWithDI(t *testing.T) {
	ctx := context.Background()
	const greeterID = "GreeterService"
	const listenerID = "DependencyInjectedEventListener"
	plugin := &listenerListPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "DIPlug"}),
		ids:        []string{listenerID},
		register: func(_ context.Context, c *core.Container) error {
			c.AddShared(greeterID, func(context.Context, *core.Container) (any, error) {
				return &greeterService{}, nil
			})
			c.AddShared(listenerID, func(ctx context.Context, c *core.Container) (any, error) {
				v, err := c.Get(ctx, greeterID)
				if err != nil {
					return nil, err
				}
				return &diSubscriber{greeter: v.(*greeterService)}, nil
			})
			return nil
		},
	}
	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := plugins.Add(plugin); err != nil {
		t.Fatal(err)
	}
	container := core.NewContainer(nil)
	if err := plugins.Services(ctx, container); err != nil {
		t.Fatal(err)
	}
	em := event.NewManager()
	if err := event.RegisterPluginEventListeners(ctx, plugins, em, container); err != nil {
		t.Fatal(err)
	}
	if err := em.Dispatch(ctx, event.New("Greeting.before", nil, map[string]any{"name": "Jane"})); err != nil {
		t.Fatal(err)
	}
	raw, err := container.Get(ctx, listenerID)
	if err != nil {
		t.Fatal(err)
	}
	sub := raw.(*diSubscriber)
	if sub.lastGreeting != "Hello, Jane" {
		t.Errorf("lastGreeting = %q, want Hello, Jane", sub.lastGreeting)
	}
}

// Ports: Core/BasePluginTest::testEventListenersInvalidClassThrows
//
// Registering a service that does not implement event.Subscriber fails
// with a clear error naming the service and event.Subscriber.
func TestPluginEventListenersInvalidTypeErrors(t *testing.T) {
	ctx := context.Background()
	type notAListener struct{}
	plugin := &listenerListPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "BadPlug"}),
		ids:        []string{"stdClass"},
		register: func(_ context.Context, c *core.Container) error {
			c.AddShared("stdClass", &notAListener{})
			return nil
		},
	}
	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := plugins.Add(plugin); err != nil {
		t.Fatal(err)
	}
	container := core.NewContainer(nil)
	if err := plugins.Services(ctx, container); err != nil {
		t.Fatal(err)
	}
	err := event.RegisterPluginEventListeners(ctx, plugins, event.NewManager(), container)
	if !errors.Is(err, event.ErrInvalidEventListener) {
		t.Fatalf("err = %v, want ErrInvalidEventListener", err)
	}
	if !strings.Contains(err.Error(), "stdClass") || !strings.Contains(err.Error(), "event.Subscriber") {
		t.Errorf("error message %q should name stdClass and event.Subscriber", err.Error())
	}
}
