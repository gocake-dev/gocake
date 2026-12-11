package helpertest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/view"
)

func newReq() *cakehttp.ServerRequest {
	return cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil))
}

// --- HelperTest (9 cases) ---

// Ports: View/HelperTest::testAddClassEmpty, View/HelperTest::testAddClassString, View/HelperTest::testAddClassArray, View/HelperTest::testGetView, View/HelperTest::testSettingsMerging, View/HelperTest::testDebugInfo
func TestBaseHelperCore(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	defaults := map[string]any{"key1": "val1", "nested": map[string]any{"a": 1, "b": 2}}
	userCfg := map[string]any{"key2": "val2", "nested": map[string]any{"b": 20}}
	h := view.NewBaseHelper(v, defaults, userCfg)

	if h.View() != v {
		t.Fatal("View() mismatch")
	}
	if h.GetConfig("key1") != "val1" || h.GetConfig("key2") != "val2" {
		t.Fatalf("merged config = %#v", h.Config())
	}
	nested, _ := h.GetConfig("nested").(map[string]any)
	if nested["a"] != 1 || nested["b"] != 20 {
		t.Fatalf("nested merged config = %#v", nested)
	}

	// AddClass on empty, string, slice, custom key.
	opts := h.AddClass(nil, "foo")
	if opts["class"] != "foo" {
		t.Fatalf("AddClass empty = %#v", opts)
	}
	opts = h.AddClass(map[string]any{"class": "bar"}, "foo")
	if opts["class"] != "bar foo" {
		t.Fatalf("AddClass string = %#v", opts)
	}
	opts = h.AddClass(map[string]any{"class": []string{"bar"}}, "foo")
	if !reflect.DeepEqual(opts["class"], []string{"bar", "foo"}) {
		t.Fatalf("AddClass slice = %#v", opts)
	}
	opts = h.AddClass(map[string]any{"custom": "a"}, "b", "custom")
	if opts["custom"] != "a b" {
		t.Fatalf("AddClass custom key = %#v", opts)
	}

	// DebugInfo
	di := h.DebugInfo()
	if _, ok := di["helpers"]; !ok {
		t.Fatalf("DebugInfo missing helpers: %#v", di)
	}
	if _, ok := di["_config"]; !ok {
		t.Fatalf("DebugInfo missing _config: %#v", di)
	}
}

// Ports: View/HelperTest::testLazyLoadingHelpers, View/HelperTest::testLazyLoadingUsesReferences, View/HelperTest::testThatHelperHelpersAreNotAttached
func TestBaseHelperLazyDependentHelpers(t *testing.T) {
	em := event.NewManager()
	eventFired := false
	v, err := view.NewBuilder().BuildWith(nil, newReq(), cakehttp.NewResponse(), em)
	if err != nil {
		t.Fatal(err)
	}

	view.RegisterHelperType("DepEventHelper", func(vw *view.View, cfg map[string]any) any {
		bh := view.NewBaseHelper(vw, nil, cfg)
		bh.OnEvent("View.beforeRender", event.Func(func(_ context.Context, _ *event.Event) error {
			eventFired = true
			return nil
		}))
		return bh
	})
	defer view.UnregisterHelperType("DepEventHelper")

	parent := view.NewBaseHelper(v, nil, nil)
	parent.SetDependentHelpers(map[string]map[string]any{
		"Html":           {},
		"DepEventHelper": {},
	})

	// Lazy loading creates and caches reference shared with registry.
	h1 := parent.Helper("Html")
	if h1 == nil {
		t.Fatal("expected lazy-loaded Html helper")
	}
	h2 := parent.Helper("Html")
	if h1 != h2 {
		t.Fatal("expected same helper reference on second call")
	}
	if v.Helpers().Get("Html") != h1 {
		t.Fatal("expected helper reference shared with View.Helpers()")
	}
	// Undeclared helper returns nil.
	if parent.Helper("NotDeclared") != nil {
		t.Fatal("undeclared dependent helper should return nil")
	}
	// Dependent helpers loaded via Helper() pass enabled=false so events are NOT attached.
	dep := parent.Helper("DepEventHelper")
	if dep == nil {
		t.Fatal("expected DepEventHelper")
	}
	if err := em.Dispatch(context.Background(), event.New("View.beforeRender", v, nil)); err != nil {
		t.Fatal(err)
	}
	if eventFired {
		t.Fatal("dependent helper should not attach event listeners")
	}
}

// --- HelperRegistryTest (20 cases) ---

// Ports: View/HelperRegistryTest::testLoad, View/HelperRegistryTest::testLoadMissingHelper, View/HelperRegistryTest::testLoadPluginHelper, View/HelperRegistryTest::testLoadPluginHelperDottedAlias, View/HelperRegistryTest::testLoadWithAlias, View/HelperRegistryTest::testLoadWithAliasAndPlugin
func TestHelperRegistryLoadVariants(t *testing.T) {
	view.RegisterHelperType("TestPlugin.OtherHtml", func(v *view.View, cfg map[string]any) any {
		return view.NewHtmlHelper(v, cfg)
	})
	view.RegisterHelperType("TestPlugin.Plugged", func(v *view.View, cfg map[string]any) any {
		return view.NewBaseHelper(v, map[string]any{"from": "plugin"}, cfg)
	})
	defer func() {
		view.UnregisterHelperType("TestPlugin.OtherHtml")
		view.UnregisterHelperType("TestPlugin.Plugged")
	}()

	v := view.NewBuilder().Build(nil, newReq())
	reg := v.Helpers()

	// Standard load.
	h, err := reg.Load("Html")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := h.(*view.HtmlHelper); !ok {
		t.Fatalf("Html type = %T", h)
	}
	// Missing helper.
	if _, err := reg.Load("DoesNotExist"); !errors.Is(err, view.ErrMissingHelper) {
		t.Fatalf("missing helper err = %v", err)
	}
	// Plugin helper.
	ph, err := reg.Load("TestPlugin.Plugged")
	if err != nil {
		t.Fatal(err)
	}
	if !reg.Has("Plugged") || reg.Get("Plugged") != ph {
		t.Fatal("plugin helper should register under short alias Plugged")
	}
	// Dotted alias with className.
	reg.Reset()
	dh, err := reg.Load("MyAlias.Sub", map[string]any{"className": "TestPlugin.Plugged"})
	if err != nil {
		t.Fatal(err)
	}
	if !reg.Has("Sub") || reg.Get("Sub") != dh {
		t.Fatal("dotted alias failed")
	}
	// Alias with built-in className.
	reg.Reset()
	ah, err := reg.Load("MyHtml", map[string]any{"className": "Html"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ah.(*view.HtmlHelper); !ok || !reg.Has("MyHtml") {
		t.Fatalf("aliased helper = %T", ah)
	}
	// Alias with plugin className.
	reg.Reset()
	pah, err := reg.Load("AliasedHtml", map[string]any{"className": "TestPlugin.OtherHtml"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pah.(*view.HtmlHelper); !ok || !reg.Has("AliasedHtml") {
		t.Fatalf("plugin aliased helper = %T", pah)
	}
}

// Ports: View/HelperRegistryTest::testLoadMultipleTimesNoConfig, View/HelperRegistryTest::testLoadMultipleTimesAlreadyConfigured, View/HelperRegistryTest::testLoadMultipleTimesDefaultConfigValuesWorks, View/HelperRegistryTest::testLoadMultipleTimesDifferentConfigValues, View/HelperRegistryTest::testLoadMultipleTimesDifferentConfigured
func TestHelperRegistryLoadDuplicates(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	reg := v.Helpers()

	// Multiple times no config -> same instance.
	h1, err := reg.Load("Html")
	if err != nil {
		t.Fatal(err)
	}
	h2, err := reg.Load("Html")
	if err != nil || h1 != h2 {
		t.Fatalf("duplicate no config = %v, %v", h2, err)
	}

	// Multiple times with identical config -> same instance.
	reg.Reset()
	h1, err = reg.Load("Html", map[string]any{"defaultCssBlock": "css"})
	if err != nil {
		t.Fatal(err)
	}
	h2, err = reg.Load("Html", map[string]any{"defaultCssBlock": "css"})
	if err != nil || h1 != h2 {
		t.Fatalf("duplicate same config = %v, %v", h2, err)
	}

	// Different config values -> error.
	if _, err := reg.Load("Html", map[string]any{"defaultCssBlock": "other"}); err == nil {
		t.Fatal("expected error for different config values")
	}

	// Different configured (first with config, second without config -> error).
	if _, err := reg.Load("Html"); err == nil {
		t.Fatal("expected error loading configured helper without config")
	}

	// Default config values matching loaded config.
	reg.Reset()
	_, err = reg.Load("Time", map[string]any{"outputTimezone": nil})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Load("Time", map[string]any{"outputTimezone": nil}); err != nil {
		t.Fatalf("same default config should succeed: %v", err)
	}
}

// Ports: View/HelperRegistryTest::testLoadSubscribeEvents, View/HelperRegistryTest::testLoadWithEnabledFalse, View/HelperRegistryTest::testLazyLoad, View/HelperRegistryTest::testLazyLoadException, View/HelperRegistryTest::testReset
func TestHelperRegistryEventsLazyAndReset(t *testing.T) {
	em := event.NewManager()
	v, _ := view.NewBuilder().BuildWith(nil, newReq(), cakehttp.NewResponse(), em)
	reg := v.Helpers()

	called := 0
	reg.Register("ListenerHelper", func(vw *view.View, cfg map[string]any) any {
		bh := view.NewBaseHelper(vw, nil, cfg)
		bh.OnEvent("View.beforeRender", event.Func(func(_ context.Context, _ *event.Event) error {
			called++
			return nil
		}))
		return bh
	})

	// Subscribe events when enabled (default true).
	if _, err := reg.Load("ListenerHelper"); err != nil {
		t.Fatal(err)
	}
	_ = em.Dispatch(context.Background(), event.New("View.beforeRender", v, nil))
	if called != 1 {
		t.Fatalf("event called = %d, want 1", called)
	}

	// Reset unloads and unsubscribes.
	reg.Reset()
	if len(reg.Loaded()) != 0 {
		t.Fatalf("after Reset Loaded = %v", reg.Loaded())
	}
	_ = em.Dispatch(context.Background(), event.New("View.beforeRender", v, nil))
	if called != 1 {
		t.Fatalf("after Reset event should not fire, called = %d", called)
	}

	// Load with enabled=false does not attach events.
	if _, err := reg.Load("ListenerHelper", map[string]any{"enabled": false}); err != nil {
		t.Fatal(err)
	}
	_ = em.Dispatch(context.Background(), event.New("View.beforeRender", v, nil))
	if called != 1 {
		t.Fatalf("enabled=false should not fire events, called = %d", called)
	}

	// LazyLoad succeeds for built-in and fails for unknown.
	if h, err := reg.LazyGet("Text"); err != nil || h == nil {
		t.Fatalf("LazyGet Text = %v, %v", h, err)
	}
	if _, err := reg.LazyGet("NonExistentHelper"); !errors.Is(err, view.ErrMissingHelper) {
		t.Fatalf("LazyGet missing err = %v", err)
	}
}

// Ports: View/HelperRegistryTest::testUnload, View/HelperRegistryTest::testUnloadUnknown, View/HelperRegistryTest::testArrayIsNormalized, View/HelperRegistryTest::testArrayIsNormalizedAfterMultipleCalls
func TestHelperRegistryUnloadAndNormalize(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	reg := v.Helpers()
	_, _ = reg.Load("Html")
	if !reg.Has("Html") {
		t.Fatal("expected Html loaded")
	}
	reg.Unload("Html")
	if reg.Has("Html") {
		t.Fatal("Html should be unloaded")
	}
	// UnloadUnknown is a no-op (does not panic).
	reg.Unload("UnknownHelper")

	// NormalizeHelperSlice / NormalizeHelperMap idempotence.
	n1 := view.NormalizeHelperSlice("Html", "MyPlugin.Form", map[string]any{"TestPlugin.Time": map[string]any{"outputTimezone": "UTC"}})
	want := map[string]map[string]any{
		"Html": {},
		"Form": {"className": "MyPlugin.Form"},
		"Time": {"className": "TestPlugin.Time", "outputTimezone": "UTC"},
	}
	if !reflect.DeepEqual(n1, want) {
		t.Fatalf("NormalizeHelperSlice = %#v\nwant %#v", n1, want)
	}
	n2 := view.NormalizeHelperMap(n1)
	if !reflect.DeepEqual(n2, want) {
		t.Fatalf("second normalize = %#v", n2)
	}
}

// --- FlashHelperTest (3 remaining cases) ---

// Ports: View/Helper/FlashHelperTest::testFlashWithPluginElement, View/Helper/FlashHelperTest::testFlashWithTheme, View/Helper/FlashHelperTest::testFlashWithPrefix
func TestFlashHelperPluginThemePrefix(t *testing.T) {
	appFS := fstest.MapFS{
		"element/flash/default.html":       {Data: []byte(`app default: {{.message}}`)},
		"Admin/element/flash/default.html": {Data: []byte(`flash element from Admin prefix folder: {{.message}}`)},
	}
	pluginFS := fstest.MapFS{
		"element/flash/plugin_element.html": {Data: []byte(`this is the plugin element`)},
	}
	themeFS := fstest.MapFS{
		"element/flash/default.html": {Data: []byte(`flash element from TestTheme: {{.message}}`)},
	}
	tpls := view.NewTemplates(appFS, false).
		AddPluginTemplates("TestPlugin", pluginFS).
		AddPluginTemplates("TestTheme", themeFS)

	// Plugin element.
	req1 := newReq()
	req1.Flash().Set("hello")
	v1 := view.NewBuilder().Build(tpls, req1)
	out, err := v1.Flash().Render("flash", "element", "TestPlugin.flash/plugin_element")
	if err != nil || string(out) != "this is the plugin element" {
		t.Fatalf("plugin flash = %q, %v", out, err)
	}

	// Theme element.
	req2 := newReq()
	req2.Flash().Set("themed msg")
	v2 := view.NewBuilder().SetTheme("TestTheme").Build(tpls, req2)
	out, err = v2.Flash().Render("flash")
	if err != nil || !strings.Contains(string(out), "flash element from TestTheme") {
		t.Fatalf("theme flash = %q, %v", out, err)
	}

	// Prefix element.
	req3 := newReq().WithAttribute("params", map[string]any{"prefix": "Admin"})
	req3.Flash().Set("admin msg")
	v3 := view.NewBuilder().Build(tpls, req3)
	out, err = v3.Flash().Render("flash")
	if err != nil || !strings.Contains(string(out), "flash element from Admin prefix folder") {
		t.Fatalf("prefix flash = %q, %v", out, err)
	}
}
