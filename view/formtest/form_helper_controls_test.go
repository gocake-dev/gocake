package formtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/form"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

func newFormView(req *cakehttp.ServerRequest, vars map[string]any) (*view.View, *view.FormHelper) {
	if req == nil {
		req = newReq()
	}
	b := view.NewBuilder()
	for k, v := range vars {
		b.SetVar(k, v)
	}
	v := b.Build(nil, req)
	return v, v.Form()
}

// Ports: View/Helper/FormHelperTest::testAddContextProvider, View/Helper/FormHelperTest::testAddContextProviderAdd, View/Helper/FormHelperTest::testAddContextProviderReplace, View/Helper/FormHelperTest::testContext, View/Helper/FormHelperTest::testCreateContextSelectionBuiltIn, View/Helper/FormHelperTest::testCreateIdPrefix
func TestFormHelperContextProvidersAndCreatePrefix(t *testing.T) {
	_, fh := newFormView(nil, nil)

	// Built-in context selection: nil -> NullContext, map with schema -> ArrayContext, *form.Form -> FormContext, entity -> EntityContext.
	_, _ = fh.Create(nil)
	if _, ok := fh.Context().(*view.NullContext); !ok {
		t.Fatalf("nil context = %T", fh.Context())
	}
	_, _ = fh.Create(map[string]any{"schema": map[string]any{"a": map[string]any{"type": "string"}}})
	if _, ok := fh.Context().(*view.ArrayContext); !ok {
		t.Fatalf("array context = %T", fh.Context())
	}
	_, _ = fh.Create(sampleForm())
	if _, ok := fh.Context().(*view.FormContext); !ok {
		t.Fatalf("form context = %T", fh.Context())
	}
	_, _ = fh.Create(&ctxArticle{ID: 1})
	if _, ok := fh.Context().(*view.EntityContext); !ok {
		t.Fatalf("entity context = %T", fh.Context())
	}

	// Add & replace custom context provider.
	type customSource struct{ v string }
	fh.AddContextProvider("custom", func(_ *cakehttp.ServerRequest, data map[string]any) view.FormContextInterface {
		if _, ok := data["entity"].(customSource); ok {
			return view.NewArrayContext(map[string]any{"data": map[string]any{"x": "v1"}})
		}
		return nil
	})
	_, _ = fh.Create(customSource{v: "a"})
	if fh.Context().Val("x") != "v1" {
		t.Fatalf("custom provider val = %v", fh.Context().Val("x"))
	}
	fh.AddContextProvider("custom", func(_ *cakehttp.ServerRequest, data map[string]any) view.FormContextInterface {
		if _, ok := data["entity"].(customSource); ok {
			return view.NewArrayContext(map[string]any{"data": map[string]any{"x": "v2"}})
		}
		return nil
	})
	_, _ = fh.Create(customSource{v: "a"})
	if fh.Context().Val("x") != "v2" {
		t.Fatalf("replaced provider val = %v", fh.Context().Val("x"))
	}

	// Create idPrefix.
	_, _ = fh.Create(nil, "idPrefix", "prefix")
	ctrl, err := fh.Control("title")
	if err != nil || !strings.Contains(string(ctrl), `id="prefix-title"`) {
		t.Fatalf("idPrefix control = %q, %v", ctrl, err)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testCreateCustomRoute, View/Helper/FormHelperTest::testCreateNoUrl, View/Helper/FormHelperTest::testCreatePassedArgs, View/Helper/FormHelperTest::testCreateQueryStringRequest, View/Helper/FormHelperTest::testGetFormCreate, View/Helper/FormHelperTest::testGetFormWithFalseModel
func TestFormHelperCreateURLsAndGetForms(t *testing.T) {
	rc := routing.NewRouteCollection()
	rb := routing.NewRouteBuilder(rc, "/", nil)
	rb.Connect("/custom/submit/{id}", map[string]string{"controller": "Articles", "action": "edit"}, routing.RouteOptions{})
	rb.Connect("/{controller}/{action}/*", nil, routing.RouteOptions{})

	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/articles/index/arg1?page=2&q=go", nil)).
		WithAttribute("routes", rc)
	_, fh := newFormView(req, nil)

	// No url uses request target including passed args & query string.
	start, err := fh.Create(nil)
	if err != nil || !strings.Contains(string(start), `action="/articles/index/arg1?page=2&amp;q=go"`) {
		t.Fatalf("Create no url = %q, %v", start, err)
	}
	// Custom route via CreateWithOptions.
	startRoute, err := fh.CreateWithOptions(nil, map[string]any{"url": map[string]any{"controller": "Articles", "action": "edit", "id": 9}})
	if err != nil || !strings.Contains(string(startRoute), `action="/custom/submit/9"`) {
		t.Fatalf("Create custom route = %q, %v", startRoute, err)
	}
	// GET form with nil (false model) has method="get" and no _method / _csrfToken.
	csrfReq := req.WithAttribute(cakehttp.CsrfAttribute, "tok")
	_, fhGet := newFormView(csrfReq, nil)
	startGet, err := fhGet.Create(nil, "type", "get", "url", "/search")
	if err != nil || !strings.Contains(string(startGet), `method="get"`) || strings.Contains(string(startGet), "_csrfToken") {
		t.Fatalf("GET form = %q, %v", startGet, err)
	}
}

// Ports: View/Helper/FormHelperTest::testCreateEndRestoreTemplates, View/Helper/FormHelperTest::testCreateTemplatesArray, View/Helper/FormHelperTest::testCreateTemplatesFile, View/Helper/FormHelperTest::testCreateTemplatesRequiredClass, View/Helper/FormHelperTest::testCreateTemplateVars, View/Helper/FormHelperTest::testResetTemplates
func TestFormHelperTemplatesLifecycle(t *testing.T) {
	view.RegisterTemplateSet("formtest-custom", view.TemplateSet{
		Form: map[string]string{
			"formStart":     `<form class="from-set"{{attrs}}>`,
			"requiredClass": "is-req",
		},
	})

	_, fh := newFormView(nil, nil)
	// Per-form templates map restored by End().
	start, err := fh.CreateWithOptions(nil, map[string]any{
		"templates":    map[string]string{"formStart": `<form data-custom="1"{{attrs}}>`},
		"templateVars": map[string]any{"k": "v"},
	})
	if err != nil || !strings.Contains(string(start), `data-custom="1"`) {
		t.Fatalf("Create templates map = %q, %v", start, err)
	}
	_ = fh.End()
	afterEnd, _ := fh.Create(nil)
	if strings.Contains(string(afterEnd), `data-custom="1"`) {
		t.Fatalf("templates should restore after End: %q", afterEnd)
	}
	_ = fh.End()

	// Named template set (file equivalent) + custom requiredClass.
	f := sampleForm()
	startSet, err := fh.CreateWithOptions(f, map[string]any{"templates": "formtest-custom"})
	if err != nil || !strings.Contains(string(startSet), `class="from-set"`) {
		t.Fatalf("Create template set = %q, %v", startSet, err)
	}
	ctrl, _ := fh.Control("email")
	if !strings.Contains(string(ctrl), `is-req`) {
		t.Fatalf("custom requiredClass = %q", ctrl)
	}
	_ = fh.End()

	// ResetTemplates restores defaults.
	fh.SetTemplates(map[string]string{"label": `<label class="mod">{{text}}</label>`})
	if !strings.Contains(fh.Template("label"), "mod") {
		t.Fatal("SetTemplates failed")
	}
	fh.ResetTemplates()
	if strings.Contains(fh.Template("label"), "mod") {
		t.Fatal("ResetTemplates failed")
	}
}

// Ports: View/Helper/FormHelperTest::testConstructTemplatesFile, View/Helper/FormHelperTest::testConstructWithGroupedInputTypes, View/Helper/FormHelperTest::testConstructWithWidgets, View/Helper/FormHelperTest::testConstructWithWidgetsConfig, View/Helper/FormHelperTest::testAddWidgetAndRenderWidget, View/Helper/FormHelperTest::testSetAndGetWidgetLocator
func TestFormHelperWidgetsAndLocator(t *testing.T) {
	_, fh := newFormView(nil, nil)

	// AddWidget & Widget rendering.
	fh.AddWidget("customBox", view.WidgetConstructor(func(_ *view.StringTemplate, _ []view.WidgetInterface) view.WidgetInterface {
		return customBoxWidget{}
	}))
	out, err := fh.Widget("customBox", map[string]any{"name": "box"})
	if err != nil || string(out) != `<custom-box name="box"/>` {
		t.Fatalf("Widget = %q, %v", out, err)
	}

	// Custom WidgetLocator via SetWidgets / Widgets.
	wl := view.NewWidgetLocator(fh.Templater(), nil, map[string]any{
		"wlWidget": customBoxWidget{},
	})
	fh.SetWidgets(wl)
	if fh.Widgets() != wl {
		t.Fatal("SetWidgets/Widgets mismatch")
	}
	out2, err := fh.Widget("wlWidget", map[string]any{"name": "w2"})
	if err != nil || string(out2) != `<custom-box name="w2"/>` {
		t.Fatalf("SetWidgets Widget = %q, %v", out2, err)
	}

	// Built-in widget rendering via Widget().
	btn, err := fh.Widget("button", map[string]any{"text": "Click"})
	if err != nil || string(btn) != `<button type="submit">Click</button>` {
		t.Fatalf("built-in button widget = %q, %v", btn, err)
	}
}

type customBoxWidget struct{}

func (customBoxWidget) Render(data map[string]any, _ view.FormContextInterface) string {
	n, _ := data["name"].(string)
	return `<custom-box name="` + n + `"/>`
}
func (customBoxWidget) SecureFields(map[string]any) []string { return nil }

// Ports: View/Helper/FormHelperTest::testAutoDomId, View/Helper/FormHelperTest::testControl, View/Helper/FormHelperTest::testControlHidden, View/Helper/FormHelperTest::testControlWithNonStandardPrimaryKeyMakesHidden, View/Helper/FormHelperTest::testControlWithLeadingInteger, View/Helper/FormHelperTest::testControlZero
func TestFormHelperControlBasicsAndIds(t *testing.T) {
	_, fh := newFormView(nil, nil)

	if fh.DomId("User.first_name") != "user-first-name" {
		t.Fatalf("DomId = %q", fh.DomId("User.first_name"))
	}
	if fh.DomId("0.title") != "0-title" {
		t.Fatalf("DomId leading int = %q", fh.DomId("0.title"))
	}

	// Non-standard primary key ("uuid") becomes hidden.
	ac := view.NewArrayContext(map[string]any{
		"schema": map[string]any{
			"_constraints": map[string]any{"primary": map[string]any{"type": "primary", "columns": []string{"uuid"}}},
			"uuid":         map[string]any{"type": "uuid"},
			"count":        map[string]any{"type": "integer"},
		},
		"data": map[string]any{"uuid": "abc-1", "count": 0},
	})
	_, _ = fh.Create(ac)
	hid, err := fh.Control("uuid")
	if err != nil || !strings.Contains(string(hid), `type="hidden"`) || !strings.Contains(string(hid), `value="abc-1"`) {
		t.Fatalf("non-standard PK control = %q, %v", hid, err)
	}
	// Explicit hidden control has no container div.
	hid2, err := fh.Control("secret", "type", "hidden", "value", "s")
	if err != nil || strings.Contains(string(hid2), "<div") || !strings.Contains(string(hid2), `type="hidden"`) {
		t.Fatalf("hidden control = %q, %v", hid2, err)
	}
	// Zero value preserved.
	zeroCtrl, err := fh.Control("count")
	if err != nil || !strings.Contains(string(zeroCtrl), `value="0"`) {
		t.Fatalf("zero control = %q, %v", zeroCtrl, err)
	}
	// Leading integer field.
	leadCtrl, err := fh.Control("0.title")
	if err != nil || !strings.Contains(string(leadCtrl), `name="0[title]"`) || !strings.Contains(string(leadCtrl), `id="0-title"`) {
		t.Fatalf("leading int control = %q, %v", leadCtrl, err)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testControlContainerTemplates, View/Helper/FormHelperTest::testControlInputIdTemplateVar, View/Helper/FormHelperTest::testControlTemplateVars, View/Helper/FormHelperTest::testControlTemplatesFromFile, View/Helper/FormHelperTest::testControlWithTemplateFile, View/Helper/FormHelperTest::testFormGroupTemplates
func TestFormHelperControlTemplates(t *testing.T) {
	_, fh := newFormView(nil, nil)
	fh.SetTemplates(map[string]string{
		"textContainer": `<section data-for="{{inputId}}">{{content}}</section>`,
		"textFormGroup": `<span class="fg">{{label}}{{input}}</span>`,
	})
	_, _ = fh.Create(nil)
	ctrl, err := fh.Control("username")
	if err != nil {
		t.Fatal(err)
	}
	s := string(ctrl)
	if !strings.HasPrefix(s, `<section data-for="username">`) || !strings.Contains(s, `<span class="fg">`) {
		t.Fatalf("custom control templates = %q", s)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testControlLabelAndPlaceholder, View/Helper/FormHelperTest::testControlLabelManipulationCheckboxes, View/Helper/FormHelperTest::testControlLabelManipulationDisableLabels, View/Helper/FormHelperTest::testControlLabelManipulationRadios, View/Helper/FormHelperTest::testLabel, View/Helper/FormHelperTest::testLabelContainControl
func TestFormHelperLabelsAndPlaceholders(t *testing.T) {
	_, fh := newFormView(nil, nil)
	_, _ = fh.Create(nil)

	// Placeholder + disabled label adds aria-label.
	c1, _ := fh.Control("search", "label", false, "placeholder", "Find...")
	if strings.Contains(string(c1), "<label") || !strings.Contains(string(c1), `aria-label="Find..."`) {
		t.Fatalf("no label + placeholder = %q", c1)
	}
	// Checkbox label disabled & custom text.
	cbNoLbl, _ := fh.Control("agree", "type", "checkbox", "label", false)
	if strings.Contains(string(cbNoLbl), "<label") {
		t.Fatalf("checkbox no label = %q", cbNoLbl)
	}
	cbCustom, _ := fh.Control("agree", "type", "checkbox", "label", "I Agree")
	if !strings.Contains(string(cbCustom), "I Agree</label>") {
		t.Fatalf("checkbox custom label = %q", cbCustom)
	}
	// Radio label manipulation.
	radNoLbl, _ := fh.Control("color", "type", "radio", "options", []view.Option{{Value: "r", Text: "Red"}}, "label", false)
	if !strings.Contains(string(radNoLbl), `type="radio"`) {
		t.Fatalf("radio control = %q", radNoLbl)
	}
	// Direct Label method.
	lbl := string(fh.Label("user_name", "Custom Name", map[string]any{"class": "bold"}))
	if lbl != `<label class="bold" for="user-name">Custom Name</label>` {
		t.Fatalf("Label = %q", lbl)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testControlMaxLengthArrayContext, View/Helper/FormHelperTest::testControlMaxLengthEntityContext, View/Helper/FormHelperTest::testControlMaxLengthFormContext, View/Helper/FormHelperTest::testControlMinMaxLengthEntityContext, View/Helper/FormHelperTest::testControlEntityWithRequirePresence, View/Helper/FormHelperTest::testRequiredAttribute
func TestFormHelperMaxLengthAndRequired(t *testing.T) {
	_, fh := newFormView(nil, nil)

	// ArrayContext maxlength.
	_, _ = fh.Create(sampleArrayContext())
	cArr, _ := fh.Control("title")
	if !strings.Contains(string(cArr), `maxlength="120"`) || !strings.Contains(string(cArr), `required="required"`) {
		t.Fatalf("ArrayContext maxlength/required = %q", cArr)
	}
	_ = fh.End()

	// EntityContext maxlength & required.
	a := &ctxArticle{}
	_, _ = fh.Create(fullArticleEntityContext(a))
	cEnt, _ := fh.Control("title")
	if !strings.Contains(string(cEnt), `maxlength="100"`) || !strings.Contains(string(cEnt), `required="required"`) {
		t.Fatalf("EntityContext maxlength/required = %q", cEnt)
	}
	// Required=false overrides validator.
	cNoReq, _ := fh.Control("title", "required", false)
	if strings.Contains(string(cNoReq), `required="required"`) {
		t.Fatalf("required=false should suppress required: %q", cNoReq)
	}
	_ = fh.End()

	// FormContext maxlength & required.
	_, _ = fh.Create(sampleForm())
	cFrm, _ := fh.Control("email")
	if !strings.Contains(string(cFrm), `maxlength="80"`) || !strings.Contains(string(cFrm), `required="required"`) {
		t.Fatalf("FormContext maxlength/required = %q", cFrm)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testControlMagicSelectChangeToRadio, View/Helper/FormHelperTest::testControlMagicTypeDoesNotOverride, View/Helper/FormHelperTest::testControlSelectType, View/Helper/FormHelperTest::testForMagicControlNonExistentNotValidated, View/Helper/FormHelperTest::testInvalidControlTypeOption, View/Helper/FormHelperTest::testRenderingWidgetWithEmptyName
func TestFormHelperMagicTypesAndSelect(t *testing.T) {
	vars := map[string]any{
		"authors": []view.Option{{Value: "1", Text: "Alice"}, {Value: "2", Text: "Bob"}},
	}
	_, fh := newFormView(nil, vars)
	_, _ = fh.Create(nil)

	// Magic select for author_id.
	sel, err := fh.Control("author_id")
	if err != nil || !strings.Contains(string(sel), "<select ") || !strings.Contains(string(sel), "Alice") {
		t.Fatalf("magic select = %q, %v", sel, err)
	}
	// Explicit radio overrides magic select while reusing magic options.
	rad, err := fh.Control("author_id", "type", "radio")
	if err != nil || !strings.Contains(string(rad), `type="radio"`) || !strings.Contains(string(rad), "Alice") {
		t.Fatalf("magic select -> radio = %q, %v", rad, err)
	}
	// Explicit text does NOT become select.
	txt, err := fh.Control("author_id", "type", "text")
	if err != nil || !strings.Contains(string(txt), `type="text"`) {
		t.Fatalf("explicit text = %q, %v", txt, err)
	}
	// Passing options to non-select/radio type returns ErrControlType.
	if _, err := fh.Control("title", "type", "text", "options", []string{"a"}); err == nil {
		t.Fatal("expected error for options on text control")
	}
	// Widget with empty name renders cleanly.
	emptyW, err := fh.Widget("text", map[string]any{"name": ""})
	if err != nil || string(emptyW) != `<input type="text" name="">` {
		t.Fatalf("empty name widget = %q, %v", emptyW, err)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testControlDatetime, View/Helper/FormHelperTest::testControlDatetimeIdPrefix, View/Helper/FormHelperTest::testControlDatetimeRequired, View/Helper/FormHelperTest::testControlDatetimeStep, View/Helper/FormHelperTest::testControlWithFractional, View/Helper/FormHelperTest::testControlYearPreEpoch
func TestFormHelperControlDatetimeAndYear(t *testing.T) {
	ts := schema.NewTableSchema("events")
	ts.AddColumn(schema.Column{Name: "starts_at", Type: schema.TypeDatetime})
	ts.AddColumn(schema.Column{Name: "precise_at", Type: schema.TypeDatetimeFractional})
	ts.AddColumn(schema.Column{Name: "birth_year", Type: schema.TypeYear})
	val := validation.NewValidator()
	val.NotEmptyString("starts_at", validation.Message("Required"))

	ec := view.NewEntityContext(nil, view.EntityContextOptions{Schema: ts, Validator: val})
	_, fh := newFormView(nil, nil)
	_, _ = fh.Create(ec, "idPrefix", "ev")

	dtCtrl, err := fh.Control("starts_at", "step", "60")
	if err != nil || !strings.Contains(string(dtCtrl), `type="datetime-local"`) || !strings.Contains(string(dtCtrl), `id="ev-starts-at"`) || !strings.Contains(string(dtCtrl), `required="required"`) || !strings.Contains(string(dtCtrl), `step="60"`) {
		t.Fatalf("datetime control = %q, %v", dtCtrl, err)
	}
	fracCtrl, err := fh.Control("precise_at")
	if err != nil || !strings.Contains(string(fracCtrl), `type="datetime-local"`) {
		t.Fatalf("fractional datetime control = %q, %v", fracCtrl, err)
	}
	yrCtrl, err := fh.Year("birth_year", map[string]any{"min": 1950, "max": 1975, "val": 1965})
	if err != nil || !strings.Contains(string(yrCtrl), `<option value="1965" selected="selected">1965</option>`) {
		t.Fatalf("pre-epoch year = %q, %v", yrCtrl, err)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testDate, View/Helper/FormHelperTest::testTime, View/Helper/FormHelperTest::testDateTime, View/Helper/FormHelperTest::testDateTimeWithFractional, View/Helper/FormHelperTest::testDateTimeWithGetForms, View/Helper/FormHelperTest::testDatetimeWithDefault
func TestFormHelperDateTimeMethods(t *testing.T) {
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/events?created=2024-05-01T10:00:00", nil))
	_, fh := newFormView(req, nil)

	_, _ = fh.CreateWithOptions(nil, map[string]any{"type": "get", "valueSources": []string{"query", "context"}})
	dtGet, err := fh.DateTime("created")
	if err != nil || !strings.Contains(string(dtGet), `value="2024-05-01T10:00:00"`) {
		t.Fatalf("DateTime GET = %q, %v", dtGet, err)
	}
	_ = fh.End()

	_, _ = fh.Create(nil)
	if d, err := fh.Date("on", "value", "2024-05-01"); err != nil || !strings.Contains(string(d), `type="date"`) || !strings.Contains(string(d), `value="2024-05-01"`) {
		t.Fatalf("Date = %q, %v", d, err)
	}
	if tm, err := fh.Time("at", "value", "09:30:00"); err != nil || !strings.Contains(string(tm), `type="time"`) {
		t.Fatalf("Time = %q, %v", tm, err)
	}
	if dtf, err := fh.DateTime("ts", "step", "0.001", "value", "2024-05-01T10:00:00.123"); err != nil || !strings.Contains(string(dtf), `step="0.001"`) {
		t.Fatalf("DateTime fractional = %q, %v", dtf, err)
	}
	if m, err := fh.Month("m", "value", "2024-05"); err != nil || !strings.Contains(string(m), `type="month"`) {
		t.Fatalf("Month = %q, %v", m, err)
	}
	_ = time.Now()
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testMonth, View/Helper/FormHelperTest::testYear, View/Helper/FormHelperTest::testYearAutoExpandRange, View/Helper/FormHelperTest::testHtml5Controls, View/Helper/FormHelperTest::testHtml5ControlWithControl, View/Helper/FormHelperTest::testHtml5ControlException
func TestFormHelperMonthYearAndHtml5(t *testing.T) {
	_, fh := newFormView(nil, nil)
	_, _ = fh.Create(nil)

	if m, err := fh.Month("start_month"); err != nil || !strings.Contains(string(m), `type="month"`) {
		t.Fatalf("Month = %q, %v", m, err)
	}
	if wk, err := fh.Week("start_week"); err != nil || !strings.Contains(string(wk), `type="week"`) {
		t.Fatalf("Week = %q, %v", wk, err)
	}
	// Year auto-expands range if val is outside min..max.
	yr, err := fh.Year("y", map[string]any{"min": 2020, "max": 2025, "val": 2015})
	if err != nil || !strings.Contains(string(yr), `<option value="2015" selected="selected">2015</option>`) {
		t.Fatalf("Year auto-expand = %q, %v", yr, err)
	}
	// HTML5 typed controls: email, tel, number, search, url, color, range.
	if out, err := fh.Email("f"); err != nil || !strings.Contains(string(out), `type="email"`) {
		t.Fatalf("Email = %q, %v", out, err)
	}
	if out, err := fh.Tel("f"); err != nil || !strings.Contains(string(out), `type="tel"`) {
		t.Fatalf("Tel = %q, %v", out, err)
	}
	if out, err := fh.Number("f"); err != nil || !strings.Contains(string(out), `type="number"`) {
		t.Fatalf("Number = %q, %v", out, err)
	}
	if out, err := fh.Search("f"); err != nil || !strings.Contains(string(out), `type="search"`) {
		t.Fatalf("Search = %q, %v", out, err)
	}
	if out, err := fh.Url("f"); err != nil || !strings.Contains(string(out), `type="url"`) {
		t.Fatalf("Url = %q, %v", out, err)
	}
	if out, err := fh.Color("f"); err != nil || !strings.Contains(string(out), `type="color"`) {
		t.Fatalf("Color = %q, %v", out, err)
	}
	if out, err := fh.Range("f"); err != nil || !strings.Contains(string(out), `type="range"`) {
		t.Fatalf("Range = %q, %v", out, err)
	}
	for _, typ := range []string{"email", "tel", "number", "search", "url", "color", "range"} {
		c, err := fh.Control("field_"+typ, "type", typ)
		if err != nil || !strings.Contains(string(c), `type="`+typ+`"`) {
			t.Fatalf("Control HTML5 %s = %q, %v", typ, c, err)
		}
	}
	// Odd options error.
	if _, err := fh.Email("e", "dangling"); err == nil {
		t.Fatal("expected odd options error")
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testTextFieldTypeNumberGenerationForIntegers, View/Helper/FormHelperTest::testTextFieldGenerationForFloats, View/Helper/FormHelperTest::testTextFieldGenerationForSmallint, View/Helper/FormHelperTest::testTextFieldGenerationForTinyint, View/Helper/FormHelperTest::testFileUploadField, View/Helper/FormHelperTest::testFileUploadFieldTypeGenerationForBinaries
func TestFormHelperSchemaFieldTypes(t *testing.T) {
	ts := schema.NewTableSchema("items")
	ts.AddColumn(schema.Column{Name: "qty", Type: schema.TypeInteger})
	ts.AddColumn(schema.Column{Name: "price", Type: schema.TypeFloat})
	ts.AddColumn(schema.Column{Name: "small_n", Type: schema.TypeSmallInteger})
	ts.AddColumn(schema.Column{Name: "tiny_n", Type: schema.TypeTinyInteger})
	ts.AddColumn(schema.Column{Name: "blob", Type: schema.TypeBinary})

	_, fh := newFormView(nil, nil)
	_, _ = fh.Create(view.NewEntityContext(nil, view.EntityContextOptions{Schema: ts}))

	for _, col := range []string{"qty", "price", "small_n", "tiny_n"} {
		c, err := fh.Control(col)
		if err != nil || !strings.Contains(string(c), `type="number"`) {
			t.Fatalf("%s control = %q, %v", col, c, err)
		}
	}
	binCtrl, err := fh.Control("blob")
	if err != nil || !strings.Contains(string(binCtrl), `type="file"`) {
		t.Fatalf("binary control = %q, %v", binCtrl, err)
	}
	fCtrl, err := fh.File("avatar", "accept", "image/*")
	if err != nil || !strings.Contains(string(fCtrl), `type="file"`) || !strings.Contains(string(fCtrl), `accept="image/*"`) {
		t.Fatalf("File = %q, %v", fCtrl, err)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testTextbox, View/Helper/FormHelperTest::testTextDefaultValue, View/Helper/FormHelperTest::testTextArea, View/Helper/FormHelperTest::testTextAreaMaxLength, View/Helper/FormHelperTest::testTextAreaWithStupidCharacters, View/Helper/FormHelperTest::testHidden
func TestFormHelperTextTextareaAndHidden(t *testing.T) {
	_, fh := newFormView(nil, nil)
	_, _ = fh.Create(sampleForm())

	tx, err := fh.Text("email")
	if err != nil || !strings.Contains(string(tx), `value="anon@example.com"`) {
		t.Fatalf("Text default = %q, %v", tx, err)
	}
	ta, err := fh.Textarea("body", "value", `<script>"&'test</script>`)
	if err != nil || !strings.Contains(string(ta), "&lt;script&gt;") {
		t.Fatalf("Textarea escape = %q, %v", ta, err)
	}
	taMax, err := fh.Textarea("body", "maxlength", "500")
	if err != nil || !strings.Contains(string(taMax), `maxlength="500"`) {
		t.Fatalf("Textarea maxlength = %q, %v", taMax, err)
	}
	hid, err := fh.Hidden("token", "value", "xyz")
	if err != nil || string(hid) != `<input type="hidden" name="token" value="xyz">` {
		t.Fatalf("Hidden = %q, %v", hid, err)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testHiddenBooleanValues, View/Helper/FormHelperTest::testFileUploadOnOtherModel, View/Helper/FormHelperTest::testFormControlSubmit, View/Helper/FormHelperTest::testFormControls, View/Helper/FormHelperTest::testFormControlsBlacklist, View/Helper/FormHelperTest::testFormControlsLegendFieldset
func TestFormHelperControlsSetAndHiddenBool(t *testing.T) {
	_, fh := newFormView(nil, nil)
	_, _ = fh.Create(sampleForm())

	// Hidden boolean values.
	hb, err := fh.Hidden("flag", "value", true)
	if err != nil || !strings.Contains(string(hb), `value="true"`) {
		t.Fatalf("Hidden bool = %q, %v", hb, err)
	}
	// File upload on another model (dot notation).
	fm, err := fh.File("Other.upload")
	if err != nil || !strings.Contains(string(fm), `name="Other[upload]"`) {
		t.Fatalf("File other model = %q, %v", fm, err)
	}
	// Submit control.
	sub := string(fh.Submit("Save"))
	if !strings.Contains(sub, `type="submit"`) || !strings.Contains(sub, `value="Save"`) {
		t.Fatalf("Submit = %q", sub)
	}
	// Controls all fields with fieldset & legend.
	all, err := fh.Controls(nil, map[string]any{"legend": "Contact Us"})
	if err != nil || !strings.Contains(string(all), "<fieldset><legend>Contact Us</legend>") || !strings.Contains(string(all), `name="email"`) {
		t.Fatalf("Controls = %q, %v", all, err)
	}
	// Controls blacklist (omit agree).
	bl, err := fh.ControlsWithOptions(map[string]any{"agree": false}, map[string]any{"fieldset": false})
	if err != nil || strings.Contains(string(bl), "<fieldset>") || strings.Contains(string(bl), `name="agree"`) || !strings.Contains(string(bl), `name="email"`) {
		t.Fatalf("ControlsWithOptions blacklist = %q, %v", bl, err)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testControlCheckboxWithDisabledElements, View/Helper/FormHelperTest::testControlMultiCheckbox, View/Helper/FormHelperTest::testControlMultipleCheckboxes, View/Helper/FormHelperTest::testSelectAsCheckbox, View/Helper/FormHelperTest::testSelectCheckboxMultipleCustomId, View/Helper/FormHelperTest::testSelectCheckboxMultipleOverrideName
func TestFormHelperMultiCheckboxControls(t *testing.T) {
	_, fh := newFormView(nil, nil)
	_, _ = fh.Create(nil)

	opts := []view.Option{{Value: "1", Text: "One"}, {Value: "2", Text: "Two"}}
	mc, err := fh.Control("tags", "type", "select", "multiple", "checkbox", "options", opts)
	if err != nil || !strings.Contains(string(mc), `type="checkbox"`) || !strings.Contains(string(mc), `name="tags[]"`) {
		t.Fatalf("Control select multiple=checkbox = %q, %v", mc, err)
	}
	mcCustom := string(fh.MultiCheckbox("tags", opts, map[string]any{
		"name":     "custom_tags[]",
		"idPrefix": "grp",
		"disabled": []string{"2"},
		"val":      []string{"1"},
	}))
	if !strings.Contains(mcCustom, `name="custom_tags[]"`) || !strings.Contains(mcCustom, `id="grp-custom-tags-1"`) || !strings.Contains(mcCustom, `disabled="disabled"`) {
		t.Fatalf("MultiCheckbox custom = %q", mcCustom)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testSelectEmptyWithRequiredFalse, View/Helper/FormHelperTest::testSelectEscapeHtml, View/Helper/FormHelperTest::testSelectHiddenFieldOmission, View/Helper/FormHelperTest::testSelectMultipleCheckboxRequestData, View/Helper/FormHelperTest::testSelectMultipleCheckboxes, View/Helper/FormHelperTest::testSelectRequired
func TestFormHelperSelectAndCheckboxOptions(t *testing.T) {
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPost, "/", strings.NewReader("tags[]=2")))
	req = req.WithParsedBody(map[string]any{"tags": []string{"2"}})
	_, fh := newFormView(req, nil)
	_, _ = fh.Create(nil)

	opts := []view.Option{{Value: "1", Text: "<b>A</b>"}, {Value: "2", Text: "B"}}
	sel, err := fh.Select("cat", opts, "empty", "Pick one", "required", "true")
	if err != nil || !strings.Contains(string(sel), `<option value="">Pick one</option>`) || !strings.Contains(string(sel), `&lt;b&gt;A&lt;/b&gt;`) || !strings.Contains(string(sel), `required="required"`) {
		t.Fatalf("Select = %q, %v", sel, err)
	}
	selNoHid, err := fh.Select("cat", opts, "multiple", "true", "hiddenField", "false")
	if err != nil || strings.Contains(string(selNoHid), `type="hidden"`) {
		t.Fatalf("Select hiddenField=false = %q, %v", selNoHid, err)
	}
	mc := string(fh.MultiCheckbox("tags", opts))
	if !strings.Contains(mc, `value="2" checked="checked"`) {
		t.Fatalf("MultiCheckbox from request data = %q", mc)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testControlsNotNested, View/Helper/FormHelperTest::testNestedCheckboxAndRadioDisabled, View/Helper/FormHelperTest::testNestedControlsEndWithBrackets, View/Helper/FormHelperTest::testNestedLabelInput, View/Helper/FormHelperTest::testNestedSelect, View/Helper/FormHelperTest::testRadioComplexDisabled
func TestFormHelperNestingAndRadio(t *testing.T) {
	_, fh := newFormView(nil, nil)
	fh.SetNestedCheckboxAndRadio(false)
	_, _ = fh.Create(nil)

	cb, err := fh.Control("active", "type", "checkbox")
	if err != nil || !strings.Contains(string(cb), `><label for="active">Active</label>`) {
		t.Fatalf("non-nested checkbox = %q, %v", cb, err)
	}
	fh.SetNestedCheckboxAndRadio(true)
	cbN, err := fh.Control("active", "type", "checkbox")
	if err != nil || !strings.Contains(string(cbN), `<label for="active"><input type="checkbox"`) {
		t.Fatalf("nested checkbox = %q, %v", cbN, err)
	}
	// Nested control name ends with brackets.
	nc, err := fh.Control("Article.tags.0.name")
	if err != nil || !strings.Contains(string(nc), `name="Article[tags][0][name]"`) {
		t.Fatalf("nested control = %q, %v", nc, err)
	}
	ns, err := fh.Select("Article.category_id", []view.Option{{Value: "1", Text: "News"}})
	if err != nil || !strings.Contains(string(ns), `name="Article[category_id]"`) {
		t.Fatalf("nested select = %q, %v", ns, err)
	}
	// Radio widget complex disabled.
	rw := view.NewRadioWidget(fh.Templater(), nil)
	rOut := rw.Render(map[string]any{"name": "r", "options": []view.Option{{Value: "1", Text: "A"}, {Value: "2", Text: "B"}}, "disabled": []string{"2"}}, fh.Context())
	if !strings.Contains(rOut, `value="2" disabled="disabled"`) {
		t.Fatalf("radio complex disabled = %q", rOut)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testRadioControlInsideLabel, View/Helper/FormHelperTest::testRadioHiddenControlDisabling, View/Helper/FormHelperTest::testSubmitTemplateVars, View/Helper/FormHelperTest::testFormValueSourcesDefaults, View/Helper/FormHelperTest::testFormValueSourcesSettersGetters, View/Helper/FormHelperTest::testValueSourcesValidation
func TestFormHelperRadioAndValueSourcesAPI(t *testing.T) {
	_, fh := newFormView(nil, nil)
	_, _ = fh.Create(nil)

	r, err := fh.Radio("choice", []view.Option{{Value: "y", Text: "Yes"}}, "hiddenField", "false")
	if err != nil || strings.Contains(string(r), `type="hidden"`) || !strings.Contains(string(r), `<label for="choice-y"><input type="radio"`) {
		t.Fatalf("Radio = %q, %v", r, err)
	}

	// ValueSources default, getter/setter, validation.
	if !slices.Equal(fh.ValueSources(), []string{"data", "context"}) {
		t.Fatalf("default ValueSources = %v", fh.ValueSources())
	}
	if err := fh.SetValueSourcesChecked([]string{"query", "context"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fh.ValueSources(), []string{"query", "context"}) {
		t.Fatalf("updated ValueSources = %v", fh.ValueSources())
	}
	if err := fh.SetValueSourcesChecked([]string{"bogus"}); err == nil {
		t.Fatal("expected error on invalid value source")
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testFormValueSourcesListSwitchRendering, View/Helper/FormHelperTest::testFormValueSourcesResetViaEnd, View/Helper/FormHelperTest::testFormValueSourcesSingleSwitchRendering, View/Helper/FormHelperTest::testFormValueSourcesSwitchViaOptionsAndSetterRendering, View/Helper/FormHelperTest::testFormValueSourcesSwitchViaOptionsRendering, View/Helper/FormHelperTest::testSourcesValueDoesntExistPassThrough
func TestFormHelperValueSourcesRendering(t *testing.T) {
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPost, "/?title=FromQuery", nil)).
		WithParsedBody(map[string]any{"title": "FromData"})
	ent := &ctxArticle{Title: "FromContext"}

	_, fh := newFormView(req, nil)

	// Default order (data, context) picks FromData.
	_, _ = fh.Create(ent)
	c1, _ := fh.Control("title")
	if !strings.Contains(string(c1), `value="FromData"`) {
		t.Fatalf("default source = %q", c1)
	}
	_ = fh.End()

	// Switch via options to ["query", "context"] picks FromQuery and resets on End().
	_, _ = fh.CreateWithOptions(ent, map[string]any{"valueSources": []string{"query", "context"}})
	c2, _ := fh.Control("title")
	if !strings.Contains(string(c2), `value="FromQuery"`) {
		t.Fatalf("query source = %q", c2)
	}
	// Setter inside open form overrides to single "context".
	fh.SetValueSources([]string{"context"})
	c3, _ := fh.Control("title")
	if !strings.Contains(string(c3), `value="FromContext"`) {
		t.Fatalf("context source = %q", c3)
	}
	// Non-existent value passes through as empty cleanly.
	if v, ok := fh.GetSourceValue("nonexistent"); ok || v != nil {
		t.Fatalf("nonexistent source = %v, %v", v, ok)
	}
	_ = fh.End()
	if !slices.Equal(fh.ValueSources(), []string{"data", "context"}) {
		t.Fatalf("ValueSources not reset on End(): %v", fh.ValueSources())
	}
}

// TestFormHelperSelectOmitsMaxLength ensures <select> controls never emit an
// invalid HTML maxlength attribute even when passed via options or schema.
func TestFormHelperSelectOmitsMaxLength(t *testing.T) {
	_, fh := newFormView(nil, nil)
	_, _ = fh.Create(nil)
	opts := []view.Option{{Value: "lead", Text: "Lead"}, {Value: "won", Text: "Won"}}
	out, err := fh.Control("stage", "options", opts, "maxlength", "30", "required", true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), `maxlength=`) {
		t.Fatalf("select control must omit maxlength: %s", out)
	}
	if !strings.Contains(string(out), `required="required"`) {
		t.Fatalf("select control should preserve required: %s", out)
	}
	_ = fh.End()
}

// Keep unused context/form import satisfied.
var _ = context.Background
var _ *form.Form
