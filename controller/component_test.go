package controller_test

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/event"
)

type bananaComponent struct {
	controller.BaseComponent
	testField string
}

func newBananaComponent(reg *controller.ComponentRegistry, cfg map[string]any) (controller.Component, error) {
	c := &bananaComponent{testField: "BananaField"}
	if err := c.Init(c, reg, nil, cfg, nil); err != nil {
		return nil, err
	}
	return c, nil
}

type orangeComponent struct {
	controller.BaseComponent
}

func newOrangeComponent(reg *controller.ComponentRegistry, cfg map[string]any) (controller.Component, error) {
	c := &orangeComponent{}
	if err := c.Init(c, reg, nil, cfg, map[string]map[string]any{"Banana": nil}); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *orangeComponent) Startup(_ context.Context, _ *event.Event) error { return nil }

type appleComponent struct {
	controller.BaseComponent
}

func newAppleComponent(reg *controller.ComponentRegistry, cfg map[string]any) (controller.Component, error) {
	c := &appleComponent{}
	if err := c.Init(c, reg, nil, cfg, map[string]map[string]any{"Orange": nil}); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *appleComponent) Startup(_ context.Context, _ *event.Event) error { return nil }

type configuredComponent struct {
	controller.BaseComponent
	configCopy map[string]any
}

func newConfiguredComponentWithInner(reg *controller.ComponentRegistry, cfg map[string]any, inner map[string]map[string]any) (*configuredComponent, error) {
	c := &configuredComponent{}
	if err := c.Init(c, reg, nil, cfg, inner); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *configuredComponent) Initialize(cfg map[string]any) error {
	c.configCopy = maps.Clone(cfg)
	return nil
}

type somethingWithFlashComponent struct {
	controller.BaseComponent
}

func newSomethingWithFlashComponent(reg *controller.ComponentRegistry, cfg map[string]any) (controller.Component, error) {
	c := &somethingWithFlashComponent{}
	if err := c.Init(c, reg, nil, cfg, map[string]map[string]any{"Flash": nil}); err != nil {
		return nil, err
	}
	return c, nil
}

func newFruitRegistry(t *testing.T) (*PostsController, *controller.ComponentRegistry) {
	t.Helper()
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil))
	c := &PostsController{}
	if err := controller.InitController(c, req, "Posts"); err != nil {
		t.Fatal(err)
	}
	reg := c.Components()
	reg.Register("Apple", newAppleComponent)
	reg.Register("Orange", newOrangeComponent)
	reg.Register("Banana", newBananaComponent)
	reg.Register("Configured", func(r *controller.ComponentRegistry, cfg map[string]any) (controller.Component, error) {
		return newConfiguredComponentWithInner(r, cfg, nil)
	})
	reg.Register("SomethingWithFlash", newSomethingWithFlashComponent)
	return c, reg
}

// Ports: Controller/ComponentTest::testInnerComponentConstruction, Controller/ComponentTest::testNestedComponentLoading, Controller/ComponentTest::testMagicReturnsNull
// Components lazily construct declared inner components (including multi-level nesting) and return nil for undeclared component names.
func TestComponentInnerConstructionAndNesting(t *testing.T) {
	_, reg := newFruitRegistry(t)
	apple, err := newAppleComponent(reg, nil)
	if err != nil {
		t.Fatal(err)
	}
	ac := apple.(*appleComponent)

	orangeComp, err := ac.Component("Orange")
	if err != nil {
		t.Fatal(err)
	}
	orange, ok := orangeComp.(*orangeComponent)
	if !ok {
		t.Fatalf("Orange = %T, want *orangeComponent", orangeComp)
	}

	bananaComp, err := orange.Component("Banana")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := bananaComp.(*bananaComponent); !ok {
		t.Fatalf("Banana = %T, want *bananaComponent", bananaComp)
	}

	if got, err := ac.Component("Session"); err != nil || got != nil {
		t.Errorf("undeclared Session on Apple = %v, %v", got, err)
	}
	if got, err := orange.Component("Session"); err != nil || got != nil {
		t.Errorf("undeclared Session on Orange = %v, %v", got, err)
	}
	if got, err := ac.Component("ShouldBeNull"); err != nil || got != nil {
		t.Errorf("undeclared ShouldBeNull = %v, %v", got, err)
	}
}

// Ports: Controller/ComponentTest::testInnerComponentsAreNotEnabled, Controller/ComponentTest::testEventsInnerComponent, Controller/ComponentTest::testNoEventsInnerComponent
// Inner components do not attach event listeners by default (enabled=false) unless explicitly configured with enabled=true.
func TestComponentInnerEvents(t *testing.T) {
	// Default inner component is not enabled
	c, reg := newFruitRegistry(t)
	em := c.EventManager()
	appleComp, err := reg.Load("Apple", nil)
	if err != nil {
		t.Fatal(err)
	}
	ac := appleComp.(*appleComponent)
	if len(em.Listeners("Controller.startup")) != 1 {
		t.Fatalf("startup listeners after loading Apple = %d, want 1", len(em.Listeners("Controller.startup")))
	}
	orangeComp, err := ac.Component("Orange")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := orangeComp.(*orangeComponent); !ok {
		t.Fatalf("Orange = %T", orangeComp)
	}
	if len(em.Listeners("Controller.startup")) != 1 {
		t.Errorf("inner Orange should not register startup listener; got %d", len(em.Listeners("Controller.startup")))
	}

	// Explicit enabled=true on inner component registers events
	c2, reg2 := newFruitRegistry(t)
	compEnabled, err := newConfiguredComponentWithInner(reg2, nil, map[string]map[string]any{
		"Apple": {"enabled": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := compEnabled.Component("Apple"); err != nil {
		t.Fatal(err)
	}
	if got := len(c2.EventManager().Listeners("Controller.startup")); got != 1 {
		t.Errorf("inner Apple with enabled=true listeners = %d, want 1", got)
	}

	// Explicit enabled=false does not register events
	c3, reg3 := newFruitRegistry(t)
	compDisabled, err := newConfiguredComponentWithInner(reg3, nil, map[string]map[string]any{
		"Apple": {"enabled": false},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := compDisabled.Component("Apple"); err != nil {
		t.Fatal(err)
	}
	if got := len(c3.EventManager().Listeners("Controller.startup")); got != 0 {
		t.Errorf("inner Apple with enabled=false listeners = %d, want 0", got)
	}
}

// Ports: Controller/ComponentTest::testMultipleComponentInitialize, Controller/ComponentTest::testDuplicateComponentInitialize
// Components loaded through the same registry share a single instance, while reloading an alias with differing configuration fails.
func TestComponentSharedAndDuplicateLoad(t *testing.T) {
	_, reg := newFruitRegistry(t)
	bananaComp, err := reg.Load("Banana", nil)
	if err != nil {
		t.Fatal(err)
	}
	orangeComp, err := reg.Load("Orange", nil)
	if err != nil {
		t.Fatal(err)
	}
	banana := bananaComp.(*bananaComponent)
	orange := orangeComp.(*orangeComponent)
	innerBananaComp, err := orange.Component("Banana")
	if err != nil {
		t.Fatal(err)
	}
	innerBanana := innerBananaComp.(*bananaComponent)
	if banana != innerBanana {
		t.Fatal("expected Orange's Banana to be the same instance as registry's Banana")
	}
	banana.testField = "OrangeField"
	if innerBanana.testField != "OrangeField" {
		t.Errorf("shared state broken: got %q", innerBanana.testField)
	}

	// Duplicate load with matching vs differing config
	_, reg2 := newFruitRegistry(t)
	fn := func() {}
	if _, err := reg2.Load("Banana", map[string]any{"property": map[string]any{"closure": fn}}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg2.Load("Banana", map[string]any{"property": map[string]any{"closure": func() {}}}); err == nil || !strings.Contains(err.Error(), "The `Banana` alias has already been loaded. The `property` key") {
		t.Errorf("duplicate differing closure err = %v", err)
	}
	if _, err := reg2.Load("Banana", map[string]any{"property": []string{"differs"}}); err == nil || !strings.Contains(err.Error(), "The `Banana` alias has already been loaded. The `property` key") {
		t.Errorf("duplicate differing slice err = %v", err)
	}
}

// Ports: Controller/ComponentTest::testSomethingReferencingFlashComponent
// A custom component declaring Flash as an inner component resolves the controller's FlashComponent cleanly.
func TestComponentReferencingFlash(t *testing.T) {
	c, _ := newFruitRegistry(t)
	comp, err := c.LoadComponent("SomethingWithFlash", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.StartupProcess(context.Background()); err != nil {
		t.Fatal(err)
	}
	swf, ok := comp.(*somethingWithFlashComponent)
	if !ok {
		t.Fatalf("got %T, want *somethingWithFlashComponent", comp)
	}
	flashComp, err := swf.Component("Flash")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := flashComp.(*controller.FlashComponent); !ok {
		t.Fatalf("Flash inner component = %T, want *FlashComponent", flashComp)
	}
}

// Ports: Controller/ComponentTest::testConfigViaConstructor, Controller/ComponentTest::testDebugInfo
// Component initialization forwards constructor config to Initialize and DebugInfo reports inner components, events, and config.
func TestComponentConfigAndDebugInfo(t *testing.T) {
	_, reg := newFruitRegistry(t)
	cc, err := newConfiguredComponentWithInner(reg, map[string]any{"chicken": "soup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantCfg := map[string]any{"chicken": "soup"}
	if !reflect.DeepEqual(cc.configCopy, wantCfg) || !reflect.DeepEqual(cc.Config(), wantCfg) {
		t.Errorf("configCopy=%v, Config=%v, want %v", cc.configCopy, cc.Config(), wantCfg)
	}

	apple, err := newAppleComponent(reg, nil)
	if err != nil {
		t.Fatal(err)
	}
	info := apple.(*appleComponent).DebugInfo()
	wantInfo := map[string]any{
		"components":        map[string]map[string]any{"Orange": {}},
		"implementedEvents": map[string]string{"Controller.startup": "startup"},
		"_config":           map[string]any{},
	}
	if !reflect.DeepEqual(info, wantInfo) {
		t.Errorf("DebugInfo() = %#v\nwant %#v", info, wantInfo)
	}
}

// Ports: Controller/ComponentTest::testLazyLoading, Controller/ComponentTest::testLazyLoadingDoesNotExists, Controller/ComponentTest::testConfiguringInnerComponent
// Inner components load lazily on access, pass through their declared configuration with enabled=false, and report MissingComponentError when unregistered.
func TestComponentLazyLoading(t *testing.T) {
	_, reg := newFruitRegistry(t)
	cc, err := newConfiguredComponentWithInner(reg, nil, map[string]map[string]any{
		"Apple":  nil,
		"Banana": nil,
		"Orange": nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	if a, err := cc.Component("Apple"); err != nil || a == nil {
		t.Errorf("Apple = %v, %v", a, err)
	}
	if o, err := cc.Component("Orange"); err != nil || o == nil {
		t.Errorf("Orange = %v, %v", o, err)
	}
	if b, err := cc.Component("Banana"); err != nil || b == nil {
		t.Errorf("Banana = %v, %v", b, err)
	}

	// Missing inner component
	_, reg2 := newFruitRegistry(t)
	ccMissing, err := newConfiguredComponentWithInner(reg2, nil, map[string]map[string]any{
		"YouHaveNoBananas": nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ccMissing.Component("YouHaveNoBananas")
	var missing *controller.MissingComponentError
	if !errors.As(err, &missing) || err.Error() != "Component class `YouHaveNoBananasComponent` could not be found." {
		t.Errorf("missing inner err = %v", err)
	}

	// Configuring inner component
	_, reg3 := newFruitRegistry(t)
	outer, err := newConfiguredComponentWithInner(reg3, nil, map[string]map[string]any{
		"Configured": {"foo": "bar"},
	})
	if err != nil {
		t.Fatal(err)
	}
	innerComp, err := outer.Component("Configured")
	if err != nil {
		t.Fatal(err)
	}
	inner, ok := innerComp.(*configuredComponent)
	if !ok {
		t.Fatalf("inner = %T, want *configuredComponent", innerComp)
	}
	if inner == outer {
		t.Error("inner component reused outer instance")
	}
	wantInnerCfg := map[string]any{"foo": "bar", "enabled": false}
	if !reflect.DeepEqual(inner.Config(), wantInnerCfg) {
		t.Errorf("inner config = %#v, want %#v", inner.Config(), wantInnerCfg)
	}
}
