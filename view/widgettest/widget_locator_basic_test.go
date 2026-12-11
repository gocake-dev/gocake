package widgettest

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/view"
)

func nullCtx() view.FormContextInterface {
	return view.NewNullContext()
}

func defaultTpl() *view.StringTemplate {
	return view.NewStringTemplate(view.DefaultFormTemplates())
}

type customWidget struct {
	tag  string
	deps []view.WidgetInterface
	vw   *view.View
}

func (c *customWidget) Render(data map[string]any, _ view.FormContextInterface) string {
	return "<" + c.tag + "/>"
}
func (c *customWidget) SecureFields(map[string]any) []string { return nil }

// --- WidgetLocatorTest (11 cases) ---

// Ports: View/Widget/WidgetLocatorTest::testAdd, View/Widget/WidgetLocatorTest::testAddInConstructor, View/Widget/WidgetLocatorTest::testAddWidgetsFromConfigInConstructor, View/Widget/WidgetLocatorTest::testAddPluginWidgetsFromConfigInConstructor, View/Widget/WidgetLocatorTest::testGeneratingWidgetUsingViewInstance, View/Widget/WidgetLocatorTest::testGet
func TestWidgetLocatorAddAndGet(t *testing.T) {
	v := view.NewBuilder().Build(nil, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)))
	tpl := defaultTpl()

	// Add in constructor + plugin/config widgets + view instance widget.
	wl := view.NewWidgetLocator(tpl, v, map[string]any{
		"custom": &customWidget{tag: "c1"},
		"pluginWidget": view.WidgetConstructor(func(_ *view.StringTemplate, _ []view.WidgetInterface) view.WidgetInterface {
			return &customWidget{tag: "plug"}
		}),
		"viewAware": view.WidgetViewConstructor(func(_ *view.StringTemplate, vw *view.View, _ []view.WidgetInterface) view.WidgetInterface {
			return &customWidget{tag: "vw", vw: vw}
		}),
		"configAliased": "basic",
	})

	if w, err := wl.Get("custom"); err != nil || w.Render(nil, nullCtx()) != "<c1/>" {
		t.Fatalf("Get custom = %v, %v", w, err)
	}
	if w, err := wl.Get("pluginWidget"); err != nil || w.Render(nil, nullCtx()) != "<plug/>" {
		t.Fatalf("Get pluginWidget = %v, %v", w, err)
	}
	if w, err := wl.Get("viewAware"); err != nil || w.(*customWidget).vw != v {
		t.Fatalf("Get viewAware = %v, %v", w, err)
	}
	if w, err := wl.Get("configAliased"); err != nil {
		t.Fatalf("Get configAliased = %v", err)
	} else if _, ok := w.(*view.BasicWidget); !ok {
		t.Fatalf("configAliased type = %T", w)
	}

	// Add replaces existing.
	wl.Add("custom", &customWidget{tag: "c2"})
	if w, err := wl.Get("custom"); err != nil || w.Render(nil, nullCtx()) != "<c2/>" {
		t.Fatalf("Add replace = %v, %v", w, err)
	}
	// Built-in get.
	if w, err := wl.Get("textarea"); err != nil {
		t.Fatalf("Get textarea = %v", err)
	} else if _, ok := w.(*view.TextareaWidget); !ok {
		t.Fatalf("textarea type = %T", w)
	}
}

// Ports: View/Widget/WidgetLocatorTest::testGetFallback, View/Widget/WidgetLocatorTest::testGetNoFallbackError, View/Widget/WidgetLocatorTest::testGetResolveDependency, View/Widget/WidgetLocatorTest::testGetResolveDependencyMissingClass, View/Widget/WidgetLocatorTest::testGetResolveDependencyMissingDependency
func TestWidgetLocatorFallbackAndDependencies(t *testing.T) {
	tpl := defaultTpl()

	// No _default registered -> error.
	wl := view.NewWidgetLocator(tpl, nil)
	if _, err := wl.Get("unknownWidget"); !errors.Is(err, view.ErrMissingWidget) {
		t.Fatalf("no fallback err = %v", err)
	}

	// With _default fallback registered -> resolves to _default.
	wl.Add("_default", &customWidget{tag: "fallback"})
	if w, err := wl.Get("unknownWidget"); err != nil || w.Render(nil, nullCtx()) != "<fallback/>" {
		t.Fatalf("fallback = %v, %v", w, err)
	}

	// Dependency resolution succeeds.
	wl2 := view.NewWidgetLocator(tpl, nil)
	wl2.Add("depWidget", view.WidgetSpec{
		Deps: []string{"label"},
		Constructor: func(_ *view.StringTemplate, deps []view.WidgetInterface) view.WidgetInterface {
			return &customWidget{tag: "withdep", deps: deps}
		},
	})
	w, err := wl2.Get("depWidget")
	if err != nil || len(w.(*customWidget).deps) != 1 {
		t.Fatalf("depWidget = %v, %v", w, err)
	}

	// Missing class string alias -> error.
	wl2.Add("badClass", "NoSuchWidgetClass")
	if _, err := wl2.Get("badClass"); !errors.Is(err, view.ErrMissingWidget) {
		t.Fatalf("badClass err = %v", err)
	}

	// Missing dependency -> error.
	wl2.Add("badDep", view.WidgetSpec{
		Deps: []string{"missingDep"},
		Constructor: func(_ *view.StringTemplate, deps []view.WidgetInterface) view.WidgetInterface {
			return &customWidget{tag: "x", deps: deps}
		},
	})
	if _, err := wl2.Get("badDep"); !errors.Is(err, view.ErrMissingWidget) {
		t.Fatalf("badDep err = %v", err)
	}
}

// --- BasicWidgetTest (5 cases) ---

// Ports: View/Widget/BasicWidgetTest::testRenderSimple, View/Widget/BasicWidgetTest::testRenderType, View/Widget/BasicWidgetTest::testRenderWithValue, View/Widget/BasicWidgetTest::testRenderAttributes, View/Widget/BasicWidgetTest::testRenderTemplateParams
func TestBasicWidget(t *testing.T) {
	tpl := defaultTpl()
	w := view.NewBasicWidget(tpl)

	if got := w.Render(map[string]any{"name": "my_input"}, nullCtx()); got != `<input type="text" name="my_input">` {
		t.Fatalf("simple = %q", got)
	}
	if got := w.Render(map[string]any{"name": "pass", "type": "password"}, nullCtx()); got != `<input type="password" name="pass">` {
		t.Fatalf("type = %q", got)
	}
	if got := w.Render(map[string]any{"name": "q", "val": "hello"}, nullCtx()); got != `<input type="text" name="q" value="hello">` {
		t.Fatalf("value = %q", got)
	}
	if got := w.Render(map[string]any{"name": "q", "class": "big", "required": true}, nullCtx()); !strings.Contains(got, `class="big"`) || !strings.Contains(got, `required="required"`) {
		t.Fatalf("attrs = %q", got)
	}
	tpl.Add(map[string]string{"input": `<input type="{{type}}" name="{{name}}" data-custom="{{custom}}"{{attrs}}>`})
	if got := w.Render(map[string]any{"name": "q", "templateVars": map[string]any{"custom": "ok"}}, nullCtx()); !strings.Contains(got, `data-custom="ok"`) {
		t.Fatalf("templateVars = %q", got)
	}
}

// --- ButtonWidgetTest (5 cases) ---

// Ports: View/Widget/ButtonWidgetTest::testRenderSimple, View/Widget/ButtonWidgetTest::testRenderType, View/Widget/ButtonWidgetTest::testRenderWithText, View/Widget/ButtonWidgetTest::testRenderAttributes, View/Widget/ButtonWidgetTest::testRenderTemplateVars
func TestButtonWidget(t *testing.T) {
	tpl := defaultTpl()
	w := view.NewButtonWidget(tpl)

	if got := w.Render(map[string]any{}, nullCtx()); got != `<button type="submit"></button>` {
		t.Fatalf("simple = %q", got)
	}
	if got := w.Render(map[string]any{"type": "button"}, nullCtx()); got != `<button type="button"></button>` {
		t.Fatalf("type = %q", got)
	}
	if got := w.Render(map[string]any{"text": "<b>Go</b>"}, nullCtx()); got != `<button type="submit">&lt;b&gt;Go&lt;/b&gt;</button>` {
		t.Fatalf("text escaped = %q", got)
	}
	if got := w.Render(map[string]any{"text": "<b>Go</b>", "escapeTitle": false, "class": "btn"}, nullCtx()); !strings.Contains(got, `class="btn"`) || !strings.Contains(got, "><b>Go</b></button>") {
		t.Fatalf("attrs + unescaped = %q", got)
	}
	tpl.Add(map[string]string{"button": `<button{{attrs}} data-c="{{c}}">{{text}}</button>`})
	if got := w.Render(map[string]any{"text": "Save", "templateVars": map[string]any{"c": "v"}}, nullCtx()); !strings.Contains(got, `data-c="v"`) {
		t.Fatalf("templateVars = %q", got)
	}
}

// --- CheckboxWidgetTest (7 cases) ---

// Ports: View/Widget/CheckboxWidgetTest::testRenderSimple, View/Widget/CheckboxWidgetTest::testRenderChecked, View/Widget/CheckboxWidgetTest::testRenderCheckedValue, View/Widget/CheckboxWidgetTest::testRenderUnCheckedValue, View/Widget/CheckboxWidgetTest::testRenderDisabled, View/Widget/CheckboxWidgetTest::testRenderCustomAttributes
func TestCheckboxWidgetCore(t *testing.T) {
	w := view.NewCheckboxWidget(defaultTpl())

	if got := w.Render(map[string]any{"name": "agree"}, nullCtx()); got != `<input type="checkbox" name="agree" value="1">` {
		t.Fatalf("simple = %q", got)
	}
	if got := w.Render(map[string]any{"name": "agree", "checked": true}, nullCtx()); !strings.Contains(got, `checked="checked"`) {
		t.Fatalf("checked = %q", got)
	}
	if got := w.Render(map[string]any{"name": "agree", "value": "yes", "val": "yes"}, nullCtx()); !strings.Contains(got, `value="yes"`) || !strings.Contains(got, `checked="checked"`) {
		t.Fatalf("checkedValue = %q", got)
	}
	if got := w.Render(map[string]any{"name": "agree", "value": "yes", "val": "no"}, nullCtx()); strings.Contains(got, "checked") {
		t.Fatalf("uncheckedValue = %q", got)
	}
	if got := w.Render(map[string]any{"name": "agree", "disabled": true}, nullCtx()); !strings.Contains(got, `disabled="disabled"`) {
		t.Fatalf("disabled = %q", got)
	}
	if got := w.Render(map[string]any{"name": "agree", "class": "chk", "data-x": "1"}, nullCtx()); !strings.Contains(got, `class="chk"`) || !strings.Contains(got, `data-x="1"`) {
		t.Fatalf("custom attrs = %q", got)
	}
}

// Ports: View/Widget/CheckboxWidgetTest::testRenderTemplateVars
func TestCheckboxWidgetTemplateVars(t *testing.T) {
	tpl := defaultTpl()
	tpl.Add(map[string]string{"checkbox": `<input type="checkbox" name="{{name}}" value="{{value}}" data-v="{{v}}"{{attrs}}>`})
	w := view.NewCheckboxWidget(tpl)
	if got := w.Render(map[string]any{"name": "c", "templateVars": map[string]any{"v": "42"}}, nullCtx()); !strings.Contains(got, `data-v="42"`) {
		t.Fatalf("templateVars = %q", got)
	}
}

// --- DateTimeWidgetTest (7 cases) ---

// Ports: View/Widget/DateTimeWidgetTest::testRenderValid, View/Widget/DateTimeWidgetTest::testDatetimeFormat, View/Widget/DateTimeWidgetTest::testTimezoneOption, View/Widget/DateTimeWidgetTest::testUnsettingStep, View/Widget/DateTimeWidgetTest::testRenderInvalidTypeException, View/Widget/DateTimeWidgetTest::testSecureFields
func TestDateTimeWidgetCore(t *testing.T) {
	w := view.NewDateTimeWidget(defaultTpl())
	utc := time.Date(2024, 3, 15, 14, 30, 45, 0, time.UTC)

	// Valid datetime-local with default step="1".
	if got := w.Render(map[string]any{"name": "created", "val": utc}, nullCtx()); !strings.Contains(got, `type="datetime-local"`) || !strings.Contains(got, `step="1"`) || !strings.Contains(got, `value="2024-03-15T14:30:45"`) {
		t.Fatalf("datetime-local = %q", got)
	}
	// Date, time, month, week.
	if got := w.Render(map[string]any{"name": "d", "type": "date", "val": utc}, nullCtx()); !strings.Contains(got, `value="2024-03-15"`) {
		t.Fatalf("date = %q", got)
	}
	if got := w.Render(map[string]any{"name": "m", "type": "month", "val": utc}, nullCtx()); !strings.Contains(got, `value="2024-03"`) {
		t.Fatalf("month = %q", got)
	}
	if got := w.Render(map[string]any{"name": "wk", "type": "week", "val": utc}, nullCtx()); !strings.Contains(got, `value="2024-W11"`) {
		t.Fatalf("week = %q", got)
	}

	// Custom format omits default step.
	if got := w.Render(map[string]any{"name": "c", "val": utc, "format": "Y-m-d H:i"}, nullCtx()); strings.Contains(got, "step=") || !strings.Contains(got, `value="2024-03-15 14:30"`) {
		t.Fatalf("format = %q", got)
	}

	// Timezone conversion.
	if got := w.Render(map[string]any{"name": "c", "val": utc, "timezone": "America/New_York"}, nullCtx()); !strings.Contains(got, `value="2024-03-15T10:30:45"`) || strings.Contains(got, "timezone=") {
		t.Fatalf("timezone = %q", got)
	}

	// Unsetting step via nil / false.
	if got := w.Render(map[string]any{"name": "c", "val": utc, "step": false}, nullCtx()); strings.Contains(got, "step=") {
		t.Fatalf("unset step false = %q", got)
	}
	if got := w.Render(map[string]any{"name": "c", "val": utc, "step": nil}, nullCtx()); strings.Contains(got, "step=") {
		t.Fatalf("unset step nil = %q", got)
	}

	// Invalid type returns error via RenderE / ValidateType.
	if _, err := w.RenderE(map[string]any{"name": "c", "type": "bogus"}, nullCtx()); err == nil {
		t.Fatal("expected error for invalid DateTimeWidget type")
	}

	// SecureFields.
	if sf := w.SecureFields(map[string]any{"name": "created"}); !slices.Equal(sf, []string{"created"}) {
		t.Fatalf("SecureFields = %v", sf)
	}
	if sf := w.SecureFields(map[string]any{"name": "created", "disabled": true}); len(sf) != 0 {
		t.Fatalf("SecureFields disabled = %v", sf)
	}
}

// Ports: View/Widget/DateTimeWidgetTest::testRenderTemplateVars
func TestDateTimeWidgetTemplateVars(t *testing.T) {
	tpl := defaultTpl()
	tpl.Add(map[string]string{"input": `<input type="{{type}}" name="{{name}}" data-tv="{{tv}}"{{attrs}}>`})
	w := view.NewDateTimeWidget(tpl)
	if got := w.Render(map[string]any{"name": "dt", "templateVars": map[string]any{"tv": "yes"}}, nullCtx()); !strings.Contains(got, `data-tv="yes"`) {
		t.Fatalf("templateVars = %q", got)
	}
}

// --- FileWidgetTest (4 cases) ---

// Ports: View/Widget/FileWidgetTest::testRenderSimple, View/Widget/FileWidgetTest::testRenderAttributes, View/Widget/FileWidgetTest::testRenderTemplateVars, View/Widget/FileWidgetTest::testSecureFields
func TestFileWidget(t *testing.T) {
	tpl := defaultTpl()
	w := view.NewFileWidget(tpl)

	if got := w.Render(map[string]any{"name": "avatar", "val": "ignored.png"}, nullCtx()); got != `<input type="file" name="avatar">` {
		t.Fatalf("simple = %q", got)
	}
	if got := w.Render(map[string]any{"name": "docs", "multiple": true, "accept": ".pdf"}, nullCtx()); !strings.Contains(got, `name="docs[]"`) || !strings.Contains(got, `accept=".pdf"`) {
		t.Fatalf("attrs = %q", got)
	}
	if sf := w.SecureFields(map[string]any{"name": "avatar"}); !slices.Equal(sf, []string{"avatar"}) {
		t.Fatalf("SecureFields = %v", sf)
	}
	tpl.Add(map[string]string{"file": `<input type="file" name="{{name}}" data-f="{{f}}"{{attrs}}>`})
	if got := w.Render(map[string]any{"name": "a", "templateVars": map[string]any{"f": "1"}}, nullCtx()); !strings.Contains(got, `data-f="1"`) {
		t.Fatalf("templateVars = %q", got)
	}
}

// --- LabelWidgetTest (4 cases) ---

// Ports: View/Widget/LabelWidgetTest::testRender, View/Widget/LabelWidgetTest::testRenderAttributes, View/Widget/LabelWidgetTest::testRenderEscape, View/Widget/LabelWidgetTest::testRenderTemplateVars
func TestLabelWidget(t *testing.T) {
	tpl := defaultTpl()
	w := view.NewLabelWidget(tpl)

	if got := w.Render(map[string]any{"text": "Title"}, nullCtx()); got != `<label>Title</label>` {
		t.Fatalf("simple = %q", got)
	}
	if got := w.Render(map[string]any{"text": "Title", "for": "title", "class": "req"}, nullCtx()); !strings.Contains(got, `for="title"`) || !strings.Contains(got, `class="req"`) {
		t.Fatalf("attrs = %q", got)
	}
	if got := w.Render(map[string]any{"text": "<b>Hi</b>", "escape": true}, nullCtx()); got != `<label>&lt;b&gt;Hi&lt;/b&gt;</label>` {
		t.Fatalf("escaped = %q", got)
	}
	if got := w.Render(map[string]any{"text": "<b>Hi</b>", "escape": false}, nullCtx()); got != `<label><b>Hi</b></label>` {
		t.Fatalf("unescaped = %q", got)
	}
	tpl.Add(map[string]string{"label": `<label data-l="{{l}}"{{attrs}}>{{text}}</label>`})
	if got := w.Render(map[string]any{"text": "X", "templateVars": map[string]any{"l": "ok"}}, nullCtx()); !strings.Contains(got, `data-l="ok"`) {
		t.Fatalf("templateVars = %q", got)
	}
}

// --- TextareaWidgetTest (3 cases) ---

// Ports: View/Widget/TextareaWidgetTest::testRenderSimple, View/Widget/TextareaWidgetTest::testRenderWithValue, View/Widget/TextareaWidgetTest::testRenderTemplateVars
func TestTextareaWidget(t *testing.T) {
	tpl := defaultTpl()
	w := view.NewTextareaWidget(tpl)

	if got := w.Render(map[string]any{"name": "body"}, nullCtx()); got != `<textarea name="body"></textarea>` {
		t.Fatalf("simple = %q", got)
	}
	if got := w.Render(map[string]any{"name": "body", "val": "<b>hi</b>", "rows": 5}, nullCtx()); got != `<textarea name="body" rows="5">&lt;b&gt;hi&lt;/b&gt;</textarea>` {
		t.Fatalf("with value = %q", got)
	}
	tpl.Add(map[string]string{"textarea": `<textarea name="{{name}}" data-t="{{t}}"{{attrs}}>{{value}}</textarea>`})
	if got := w.Render(map[string]any{"name": "body", "templateVars": map[string]any{"t": "v"}}, nullCtx()); !strings.Contains(got, `data-t="v"`) {
		t.Fatalf("templateVars = %q", got)
	}
}
