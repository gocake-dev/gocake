package viewtest

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/view"
)

func newReq() *cakehttp.ServerRequest {
	return cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil))
}

// Ports: View/ViewBuilderTest::testArrayProperties, View/ViewBuilderTest::testArrayPropertyMerge, View/ViewBuilderTest::testSetOptionsOne, View/ViewBuilderTest::testSetOptionsMultiple, View/ViewBuilderTest::testReadingViewOptions, View/ViewBuilderTest::testMergeFalseViewOptions
func TestViewBuilderOptionsAndMerge(t *testing.T) {
	b := view.NewBuilder()
	if len(b.Options()) != 0 {
		t.Fatalf("expected empty options, got %v", b.Options())
	}
	if b.SetOptions(map[string]any{"key": "value"}) != b {
		t.Fatal("SetOptions should chain")
	}
	if got := b.Options(); !maps.Equal(got, map[string]any{"key": "value"}) {
		t.Fatalf("Options = %v", got)
	}
	b.SetOptions(map[string]any{"merged": "Merged"}, true)
	if got := b.Options(); !maps.Equal(got, map[string]any{"key": "value", "merged": "Merged"}) {
		t.Fatalf("merged Options = %v", got)
	}
	b.SetOptions(map[string]any{"key": "oldOption"}, false)
	b.SetOptions(map[string]any{"anotherKey": "anotherOption", "key": "newOption"}, true)
	if got := b.Options(); !maps.Equal(got, map[string]any{"key": "newOption", "anotherKey": "anotherOption"}) {
		t.Fatalf("multi merge Options = %v", got)
	}
	b.SetOptions(map[string]any{"four": 4, "five": 5}, false)
	if got := b.Options(); !maps.Equal(got, map[string]any{"four": 4, "five": 5}) {
		t.Fatalf("replace Options = %v", got)
	}
}

// Ports: View/ViewBuilderTest::testUndefinedValidViewOptions, View/ViewBuilderTest::testAddHelpers, View/ViewBuilderTest::testAddHelperChained, View/ViewBuilderTest::testAddHelperOptions, View/ViewBuilderTest::testAddHelperPluginOptions
func TestViewBuilderHelpers(t *testing.T) {
	b := view.NewBuilder()
	b.SetOptions(map[string]any{}, false)
	if got := b.Options(); got == nil || len(got) != 0 {
		t.Fatalf("empty options = %v", got)
	}

	b = view.NewBuilder()
	b.AddHelper("Form").AddHelpers(map[string]any{"Form": map[string]any{"config": "value"}})
	want := map[string]map[string]any{"Form": {"config": "value"}}
	if !reflect.DeepEqual(b.Helpers(), want) {
		t.Fatalf("AddHelpers = %#v, want %#v", b.Helpers(), want)
	}

	b = view.NewBuilder()
	b.AddHelper("Form").AddHelper("Time").AddHelper("Text")
	if len(b.Helpers()) != 3 {
		t.Fatalf("chained helpers = %#v", b.Helpers())
	}

	b = view.NewBuilder()
	b.AddHelper("Form").AddHelper("Text", map[string]any{"foo": "bar"})
	if b.Helpers()["Text"]["foo"] != "bar" {
		t.Fatalf("helper options = %#v", b.Helpers())
	}

	b = view.NewBuilder()
	b.AddHelper("Form", map[string]any{"some": "config"})
	b.AddHelper("Text", map[string]any{"foo": "bar"})
	b.AddHelper("MyPlugin.Form")
	b.AddHelper("MyPlugin.Text", map[string]any{"foo": "other"})
	wantPlugin := map[string]map[string]any{
		"Form": {"className": "MyPlugin.Form"},
		"Text": {"foo": "other", "className": "MyPlugin.Text"},
	}
	if !reflect.DeepEqual(b.Helpers(), wantPlugin) {
		t.Fatalf("plugin helpers = %#v, want %#v", b.Helpers(), wantPlugin)
	}
}

// Ports: View/ViewBuilderTest::testBuildComplete, View/ViewBuilderTest::testBuildAppViewMissing, View/ViewBuilderTest::testBuildAppViewPresent, View/ViewBuilderTest::testBuildMissingViewClass
func TestViewBuilderBuildAndClasses(t *testing.T) {
	req := newReq()
	resp := cakehttp.NewResponse()
	ev := event.NewManager()

	b := view.NewBuilder().
		SetName("Articles").
		SetClassName("Ajax").
		SetTemplate("edit").
		SetLayout("default").
		SetTemplatePath("Articles/").
		SetHelpers("Form", "Html").
		SetLayoutPath("Admin/").
		SetTheme("TestTheme").
		SetPlugin("TestPlugin").
		SetVars(map[string]any{"foo": "bar", "x": "old"}, true)

	v, err := b.BuildWith(view.NewTemplates(fstest.MapFS{}, false), req, resp, ev)
	if err != nil {
		t.Fatal(err)
	}
	if v.Class() != view.AjaxView {
		t.Fatalf("class = %v, want AjaxView", v.Class())
	}
	if v.Template() != "edit" || v.Layout() != "default" || v.TemplatePath() != "Articles/" ||
		v.LayoutPath() != "Admin/" || v.Plugin() != "TestPlugin" || v.Theme() != "TestTheme" {
		t.Fatalf("unexpected view props")
	}
	if v.Request() != req || v.Response() != resp || v.EventManager() != ev {
		t.Fatal("request/response/events not preserved")
	}
	if v.Get("foo") != "bar" {
		t.Fatalf("Get(foo) = %v", v.Get("foo"))
	}
	if _, ok := v.Helpers().Get("Html").(*view.HtmlHelper); !ok {
		t.Fatalf("expected HtmlHelper loaded, got %T", v.Helpers().Get("Html"))
	}

	// Missing App view falls back to HTMLView.
	v2, err := view.NewBuilder().BuildWith(nil, nil, nil, nil)
	if err != nil || v2.Class() != view.HTMLView {
		t.Fatalf("default class = %v, err = %v", v2.Class(), err)
	}

	// Registered App view is used when no className is set.
	view.RegisterViewClass("App", view.AjaxView)
	defer view.UnregisterViewClass("App")
	v3, err := view.NewBuilder().BuildWith(nil, nil, nil, nil)
	if err != nil || v3.Class() != view.AjaxView {
		t.Fatalf("AppView class = %v, err = %v", v3.Class(), err)
	}

	// Missing explicit className returns MissingViewError.
	_, err = view.NewBuilder().SetClassName("Foo").BuildWith(nil, nil, nil, nil)
	var mv *view.MissingViewError
	if !errors.As(err, &mv) || mv.Error() != "View class `Foo` is missing." {
		t.Fatalf("missing view err = %v", err)
	}
}

type testDefaultConfigView struct {
	view.Class
}

func (testDefaultConfigView) DefaultConfig() map[string]any {
	return map[string]any{
		"myOption": map[string]any{
			"value":     map[string]any{"sub": "val"},
			"non-assoc": []any{"x", "y"},
		},
	}
}

// Ports: View/ViewBuilderTest::testJsonSerialize, View/ViewBuilderTest::testCreateFromArray, View/ViewBuilderTest::testBuildMergeOptionsDefault, View/ViewBuilderTest::testBuildWithDeepMergeOptions, View/ViewBuilderTest::testBuildWithShallowMergeOptions
func TestViewBuilderSerializeAndMergeStrategy(t *testing.T) {
	b := view.NewBuilder().
		SetTemplate("default").
		SetLayout("test").
		SetHelpers("Html").
		SetClassName("JsonView")
	if b.ConfigMergeStrategy() != view.MergeDeep {
		t.Fatalf("default merge strategy = %q", b.ConfigMergeStrategy())
	}

	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["_template"] != "default" || decoded["_layout"] != "test" || decoded["_className"] != "JsonView" {
		t.Fatalf("serialized = %v", decoded)
	}

	b2 := view.NewBuilder().CreateFromArray(decoded)
	if b2.Template() != "default" || b2.Layout() != "test" || b2.ClassName() != "JsonView" {
		t.Fatalf("CreateFromArray = %+v", b2)
	}
	if _, ok := b2.Helpers()["Html"]; !ok {
		t.Fatalf("helpers after CreateFromArray = %#v", b2.Helpers())
	}

	// Deep vs shallow merge strategies.
	dc := testDefaultConfigView{Class: view.HTMLView}
	vDeep, err := view.NewBuilder().
		SetClass(dc).
		SetOption("myOption", map[string]any{"new": "value", "non-assoc": []any{"z"}}).
		BuildWith(nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	optDeep := vDeep.GetConfig("myOption").(map[string]any)
	if optDeep["new"] != "value" || optDeep["value"] == nil {
		t.Fatalf("deep merge lost default key: %#v", optDeep)
	}

	vShallow, err := view.NewBuilder().
		SetClass(dc).
		SetOption("myOption", map[string]any{"new": "value", "list": []any{"a", "b"}}).
		SetConfigMergeStrategy(view.MergeShallow).
		BuildWith(nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	optShallow := vShallow.GetConfig("myOption").(map[string]any)
	if _, hasOld := optShallow["value"]; hasOld || optShallow["new"] != "value" {
		t.Fatalf("shallow merge should replace entire map: %#v", optShallow)
	}
}

// Ports: View/ViewVarsTraitTest::testSetOneParam, View/ViewVarsTraitTest::testSetTwoParam, View/ViewVarsTraitTest::testSetChained, View/ViewVarsTraitTest::testSetTwoParamCombined, View/ViewVarsTraitTest::testUptoDateViewVars, View/ViewVarsTraitTest::testCreateViewParameter
func TestViewVarsTrait(t *testing.T) {
	vv := &view.ViewVars{}
	vv.SetMap(map[string]any{"test": "val", "foo": "bar"})
	if got := vv.ViewBuilder().Vars(); !maps.Equal(got, map[string]any{"test": "val", "foo": "bar"}) {
		t.Fatalf("SetMap = %v", got)
	}
	vv.SetMap(map[string]any{"test": "updated"})
	if vv.ViewBuilder().Var("test") != "updated" {
		t.Fatal("SetMap should update existing key")
	}

	vv = &view.ViewVars{}
	if vv.Set("testing", "value").Set("foo", "bar") != vv {
		t.Fatal("Set should chain")
	}
	if vv.ViewBuilder().Var("testing") != "value" || vv.ViewBuilder().Var("foo") != "bar" {
		t.Fatalf("chained Set = %v", vv.ViewBuilder().Vars())
	}

	vv = &view.ViewVars{}
	if _, err := vv.SetCombined([]string{"one", "key"}, []any{"two", "val"}); err != nil {
		t.Fatal(err)
	}
	if got := vv.ViewBuilder().Vars(); !maps.Equal(got, map[string]any{"one": "two", "key": "val"}) {
		t.Fatalf("SetCombined = %v", got)
	}

	vv = &view.ViewVars{}
	vv.SetMap(map[string]any{"one": "one"})
	v1, err := vv.CreateView()
	if err != nil || v1.Get("one") != "one" {
		t.Fatalf("v1 = %v, %v", v1, err)
	}
	vv.SetMap(map[string]any{"one": "one", "two": "two"})
	v2, err := vv.CreateView()
	if err != nil || v2.Get("two") != "two" {
		t.Fatalf("v2 = %v, %v", v2, err)
	}

	vv.ViewBuilder().SetClassName("View")
	vXml, err := vv.CreateView("Xml")
	if err != nil || vXml.Class() != view.XMLView {
		t.Fatalf("CreateView(Xml) = %v, %v", vXml, err)
	}
}

// Ports: View/ViewVarsTraitTest::testCreateViewException
func TestViewVarsCreateViewException(t *testing.T) {
	vv := &view.ViewVars{}
	_, err := vv.CreateView("Foo")
	var mv *view.MissingViewError
	if !errors.As(err, &mv) || mv.Error() != "View class `Foo` is missing." {
		t.Fatalf("err = %v", err)
	}
}
