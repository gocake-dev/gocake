package controller_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/event"
)

type flashAliasComponent struct {
	controller.BaseComponent
}

func newFlashAliasComponent(reg *controller.ComponentRegistry, cfg map[string]any) (controller.Component, error) {
	c := &flashAliasComponent{}
	if err := c.Init(c, reg, nil, cfg, nil); err != nil {
		return nil, err
	}
	return c, nil
}

type otherPluginComponent struct {
	controller.BaseComponent
}

func newOtherPluginComponent(reg *controller.ComponentRegistry, cfg map[string]any) (controller.Component, error) {
	c := &otherPluginComponent{}
	if err := c.Init(c, reg, nil, cfg, nil); err != nil {
		return nil, err
	}
	return c, nil
}

func newTestRegistry(t *testing.T) (*PostsController, *controller.ComponentRegistry) {
	t.Helper()
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil))
	c := &PostsController{}
	if err := controller.InitController(c, req, "Posts"); err != nil {
		t.Fatal(err)
	}
	reg := controller.NewComponentRegistry(c)
	reg.Register("FlashAlias", newFlashAliasComponent)
	reg.Register("TestPlugin.Other", newOtherPluginComponent)
	return c, reg
}

// Ports: Controller/ComponentRegistryTest::testLoad, Controller/ComponentRegistryTest::testLoadMissingComponent, Controller/ComponentRegistryTest::testLoadPluginComponent, Controller/ComponentRegistryTest::testLoadWithAlias, Controller/ComponentRegistryTest::testLoadWithAliasAndPlugin
// ComponentRegistry loads built-in, aliased, and plugin components by name, returns cached instances on repeat loads, and reports MissingComponentError for unknown names.
func TestComponentRegistryLoad(t *testing.T) {
	_, reg := newTestRegistry(t)

	// Built-in Flash
	res, err := reg.Load("Flash", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.(*controller.FlashComponent); !ok {
		t.Fatalf("got %T, want *FlashComponent", res)
	}
	got, err := reg.Get("Flash")
	if err != nil || got != res {
		t.Fatalf("Get(Flash) = %v, %v", got, err)
	}
	if loaded := reg.Loaded(); !slices.Equal(loaded, []string{"Flash"}) {
		t.Errorf("Loaded() = %v, want [Flash]", loaded)
	}
	again, err := reg.Load("Flash", nil)
	if err != nil || again != res {
		t.Errorf("repeat Load(Flash) returned different instance or err: %v", err)
	}

	// Missing component
	_, err = reg.Load("ThisComponentShouldAlwaysBeMissing", nil)
	var missing *controller.MissingComponentError
	if !errors.As(err, &missing) || err.Error() != "Component class `ThisComponentShouldAlwaysBeMissingComponent` could not be found." {
		t.Errorf("missing component err = %v", err)
	}

	// Alias via className
	_, reg2 := newTestRegistry(t)
	aliased, err := reg2.Load("Flash", map[string]any{"className": "FlashAlias", "somesetting": true})
	if err != nil {
		t.Fatal(err)
	}
	fa, ok := aliased.(*flashAliasComponent)
	if !ok || fa.GetConfig("somesetting") != true {
		t.Fatalf("aliased = %#v", aliased)
	}
	if loaded := reg2.Loaded(); !slices.Equal(loaded, []string{"Flash"}) {
		t.Errorf("Loaded() = %v, want [Flash]", loaded)
	}
	if again, err := reg2.Load("Flash", nil); err != nil || again != aliased {
		t.Errorf("repeat aliased load = %v, %v", again, err)
	}
	someOther, err := reg2.Load("SomeOther", map[string]any{"className": "TestPlugin.Other"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := someOther.(*otherPluginComponent); !ok {
		t.Fatalf("SomeOther = %T, want *otherPluginComponent", someOther)
	}
	if loaded := reg2.Loaded(); !slices.Equal(loaded, []string{"Flash", "SomeOther"}) {
		t.Errorf("Loaded() = %v, want [Flash SomeOther]", loaded)
	}

	// Plugin component directly
	_, reg3 := newTestRegistry(t)
	pluginComp, err := reg3.Load("TestPlugin.Other", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pluginComp.(*otherPluginComponent); !ok {
		t.Fatalf("pluginComp = %T, want *otherPluginComponent", pluginComp)
	}
	if got, err := reg3.Get("Other"); err != nil || got != pluginComp {
		t.Errorf("Get(Other) = %v, %v", got, err)
	}

	// Alias + plugin
	_, reg4 := newTestRegistry(t)
	aliasPlug, err := reg4.Load("AliasedOther", map[string]any{"className": "TestPlugin.Other"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := aliasPlug.(*otherPluginComponent); !ok {
		t.Fatalf("aliasPlug = %T", aliasPlug)
	}
	if loaded := reg4.Loaded(); !slices.Equal(loaded, []string{"AliasedOther"}) {
		t.Errorf("Loaded() = %v, want [AliasedOther]", loaded)
	}
}

// Ports: Controller/ComponentRegistryTest::testLoadWithEnableFalse
// Loading a component with enabled=false stores it in the registry without subscribing its event listeners.
func TestComponentRegistryLoadDisabled(t *testing.T) {
	c, reg := newTestRegistry(t)
	em := event.NewManager()
	c.SetEventManager(em)
	reg.SetEventManager(em)

	res, err := reg.Load("FormProtection", map[string]any{"enabled": false})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.(*controller.FormProtectionComponent); !ok {
		t.Fatalf("got %T, want *FormProtectionComponent", res)
	}
	if listeners := em.Listeners("Controller.startup"); len(listeners) != 0 {
		t.Errorf("disabled component subscribed %d listeners, want 0", len(listeners))
	}
}

// Ports: Controller/ComponentRegistryTest::testGetController
// ComponentRegistry.Controller returns the bound controller instance.
func TestComponentRegistryController(t *testing.T) {
	c, reg := newTestRegistry(t)
	if reg.Controller() != c {
		t.Errorf("Controller() = %v, want %v", reg.Controller(), c)
	}
}

// Ports: Controller/ComponentRegistryTest::testSet, Controller/ComponentRegistryTest::testUnload, Controller/ComponentRegistryTest::testUnloadUnknown, Controller/ComponentRegistryTest::testReset
// Set subscribes a component to events, Unload and Reset detach listeners and clear entries, and Unload fails on unknown aliases.
func TestComponentRegistrySetUnloadReset(t *testing.T) {
	c, reg := newTestRegistry(t)
	em := c.EventManager()

	// Set attaches events
	if got := len(em.Listeners("Controller.startup")); got != 0 {
		t.Fatalf("initial startup listeners = %d", got)
	}
	fp, err := controller.NewFormProtectionComponent(reg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ret := reg.Set("FormProtection", fp); ret != reg {
		t.Error("Set should return registry")
	}
	if !reg.Has("FormProtection") || len(em.Listeners("Controller.startup")) != 1 {
		t.Fatalf("after Set: has=%v, listeners=%d", reg.Has("FormProtection"), len(em.Listeners("Controller.startup")))
	}

	// Unload removes and detaches events
	if err := reg.Unload("FormProtection"); err != nil {
		t.Fatal(err)
	}
	if reg.Has("FormProtection") || len(em.Listeners("Controller.startup")) != 0 {
		t.Fatalf("after Unload: has=%v, listeners=%d", reg.Has("FormProtection"), len(em.Listeners("Controller.startup")))
	}

	// Unload unknown errors
	if err := reg.Unload("Foo"); err == nil || err.Error() != "Object named `Foo` is not loaded." {
		t.Errorf("Unload(Foo) err = %v", err)
	}

	// Reset unloads all and allows fresh re-instantiation
	inst, err := reg.Load("FormProtection", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(em.Listeners("Controller.startup")) != 1 {
		t.Fatalf("listeners before reset = %d", len(em.Listeners("Controller.startup")))
	}
	if ret := reg.Reset(); ret != reg {
		t.Error("Reset should return registry")
	}
	if len(em.Listeners("Controller.startup")) != 0 {
		t.Fatalf("listeners after reset = %d", len(em.Listeners("Controller.startup")))
	}
	reloaded, err := reg.Load("FormProtection", nil)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded == inst {
		t.Error("expected fresh component instance after Reset")
	}
}

// Ports: Controller/ComponentRegistryTest::testCountable, Controller/ComponentRegistryTest::testTraversable
// ComponentRegistry reports the number of loaded components and yields them in load order via All.
func TestComponentRegistryCountAndIterate(t *testing.T) {
	_, reg := newTestRegistry(t)
	if _, err := reg.Load("FormProtection", nil); err != nil {
		t.Fatal(err)
	}
	if got := reg.Count(); got != 1 {
		t.Errorf("Count() = %d, want 1", got)
	}
	var seen []string
	for name, comp := range reg.All() {
		if comp == nil {
			t.Errorf("nil component for %q", name)
		}
		seen = append(seen, name)
	}
	if !slices.Equal(seen, []string{"FormProtection"}) {
		t.Errorf("iterated %v, want [FormProtection]", seen)
	}
}
