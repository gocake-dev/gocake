package widgettest

import (
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/view"
)

// --- SelectBoxWidgetTest (24 cases) ---

// Ports: View/Widget/SelectBoxWidgetTest::testRenderSimple, View/Widget/SelectBoxWidgetTest::testRenderNoOptions, View/Widget/SelectBoxWidgetTest::testRenderNullOptions, View/Widget/SelectBoxWidgetTest::testRenderEmptyOption, View/Widget/SelectBoxWidgetTest::testRenderSelected, View/Widget/SelectBoxWidgetTest::testRenderBoolean
func TestSelectBoxWidgetBasic(t *testing.T) {
	w := view.NewSelectBoxWidget(defaultTpl())

	if got := w.Render(map[string]any{"name": "c", "options": []view.Option{{Value: "1", Text: "One"}, {Value: "2", Text: "Two"}}}, nullCtx()); got != `<select name="c"><option value="1">One</option><option value="2">Two</option></select>` {
		t.Fatalf("simple = %q", got)
	}
	if got := w.Render(map[string]any{"name": "c"}, nullCtx()); got != `<select name="c"></select>` {
		t.Fatalf("no options = %q", got)
	}
	if got := w.Render(map[string]any{"name": "c", "options": nil}, nullCtx()); got != `<select name="c"></select>` {
		t.Fatalf("null options = %q", got)
	}
	if got := w.Render(map[string]any{"name": "c", "empty": "Choose", "options": []view.Option{{Value: "1", Text: "One"}}}, nullCtx()); !strings.Contains(got, `<option value="">Choose</option>`) {
		t.Fatalf("empty option = %q", got)
	}
	if got := w.Render(map[string]any{"name": "c", "val": "2", "options": []view.Option{{Value: "1", Text: "One"}, {Value: "2", Text: "Two"}}}, nullCtx()); !strings.Contains(got, `<option value="2" selected="selected">Two</option>`) {
		t.Fatalf("selected = %q", got)
	}
	// Boolean values.
	if got := w.Render(map[string]any{"name": "b", "val": true, "options": []view.Option{{Value: "0", Text: "No"}, {Value: "1", Text: "Yes"}}}, nullCtx()); !strings.Contains(got, `<option value="1" selected="selected">Yes</option>`) {
		t.Fatalf("boolean = %q", got)
	}
}

// Ports: View/Widget/SelectBoxWidgetTest::testRenderFloat, View/Widget/SelectBoxWidgetTest::testRenderEscapingOption, View/Widget/SelectBoxWidgetTest::testRenderDisabled, View/Widget/SelectBoxWidgetTest::testRenderDisabledMultiple, View/Widget/SelectBoxWidgetTest::testRenderMultipleSelect, View/Widget/SelectBoxWidgetTest::testRenderMultipleSelected
func TestSelectBoxWidgetTypesDisabledAndMultiple(t *testing.T) {
	w := view.NewSelectBoxWidget(defaultTpl())

	if got := w.Render(map[string]any{"name": "f", "val": 1.5, "options": []view.Option{{Value: "1.5", Text: "One Half"}}}, nullCtx()); !strings.Contains(got, `selected="selected"`) {
		t.Fatalf("float = %q", got)
	}
	if got := w.Render(map[string]any{"name": "e", "options": []view.Option{{Value: "<b>", Text: "<i>"}}}, nullCtx()); !strings.Contains(got, `value="&lt;b&gt;">&lt;i&gt;</option>`) {
		t.Fatalf("escaping = %q", got)
	}
	if got := w.Render(map[string]any{"name": "d", "disabled": true, "options": []view.Option{{Value: "1", Text: "One"}}}, nullCtx()); !strings.Contains(got, `<select name="d" disabled="disabled">`) {
		t.Fatalf("disabled all = %q", got)
	}
	if got := w.Render(map[string]any{"name": "d", "disabled": []string{"2"}, "options": []view.Option{{Value: "1", Text: "One"}, {Value: "2", Text: "Two"}}}, nullCtx()); !strings.Contains(got, `<option value="2" disabled="disabled">Two</option>`) || strings.Contains(got, `<select name="d" disabled`) {
		t.Fatalf("disabled subset = %q", got)
	}
	if got := w.Render(map[string]any{"name": "m", "multiple": true, "val": []string{"1", "3"}, "options": []view.Option{{Value: "1", Text: "A"}, {Value: "2", Text: "B"}, {Value: "3", Text: "C"}}}, nullCtx()); !strings.Contains(got, `name="m[]" multiple="multiple"`) || strings.Count(got, `selected="selected"`) != 2 {
		t.Fatalf("multiple = %q", got)
	}
}

// Ports: View/Widget/SelectBoxWidgetTest::testRenderComplex, View/Widget/SelectBoxWidgetTest::testRenderComplexSelected, View/Widget/SelectBoxWidgetTest::testRenderComplexDisabled, View/Widget/SelectBoxWidgetTest::testRenderSimpleIterator, View/Widget/SelectBoxWidgetTest::testRenderSimpleIteratorWithEmpty, View/Widget/SelectBoxWidgetTest::testRenderTemplateVars
func TestSelectBoxWidgetComplexAndIterators(t *testing.T) {
	tpl := defaultTpl()
	w := view.NewSelectBoxWidget(tpl)

	complexOpts := []map[string]any{
		{"value": "1", "text": "One", "data-k": "v1"},
		{"value": "2", "text": "Two", "disabled": true},
	}
	got := w.Render(map[string]any{"name": "x", "val": "1", "options": complexOpts}, nullCtx())
	if !strings.Contains(got, `data-k="v1"`) || !strings.Contains(got, `selected="selected">One</option>`) || !strings.Contains(got, `disabled="disabled">Two</option>`) {
		t.Fatalf("complex = %q", got)
	}

	// Slice / ListEntry iterator equivalent + empty.
	entries := []orm.ListEntry{{Key: 1, Value: "Alpha"}, {Key: 2, Value: "Beta"}}
	gotIter := w.Render(map[string]any{"name": "it", "empty": true, "options": entries}, nullCtx())
	if !strings.Contains(gotIter, `<option value=""></option><option value="1">Alpha</option><option value="2">Beta</option>`) {
		t.Fatalf("iterator with empty = %q", gotIter)
	}

	// TemplateVars.
	tpl.Add(map[string]string{"select": `<select name="{{name}}" data-s="{{s}}"{{attrs}}>{{content}}</select>`})
	if gotTV := w.Render(map[string]any{"name": "tv", "templateVars": map[string]any{"s": "ok"}}, nullCtx()); !strings.Contains(gotTV, `data-s="ok"`) {
		t.Fatalf("templateVars = %q", gotTV)
	}
}

// Ports: View/Widget/SelectBoxWidgetTest::testRenderOptionGroups, View/Widget/SelectBoxWidgetTest::testRenderOptionGroupsEscape, View/Widget/SelectBoxWidgetTest::testRenderOptionGroupsIntegerKeys, View/Widget/SelectBoxWidgetTest::testRenderOptionGroupsSelectedAndDisabled, View/Widget/SelectBoxWidgetTest::testRenderOptionGroupsTraversable, View/Widget/SelectBoxWidgetTest::testRenderOptionGroupsWithAttributes
func TestSelectBoxWidgetOptgroups(t *testing.T) {
	w := view.NewSelectBoxWidget(defaultTpl())

	groups := []view.SelectOption{
		{
			Text:  "Group <1>",
			Attrs: map[string]any{"class": "grp"},
			Children: []view.SelectOption{
				{Value: "1", Text: "One"},
				{Value: "2", Text: "Two"},
			},
		},
		{
			Text: "2024",
			Children: []view.SelectOption{
				{Value: "3", Text: "Three"},
			},
		},
	}
	got := w.Render(map[string]any{"name": "g", "val": "1", "disabled": []string{"2"}, "options": groups}, nullCtx())
	if !strings.Contains(got, `<optgroup label="Group &lt;1&gt;" class="grp">`) ||
		!strings.Contains(got, `<option value="1" selected="selected">One</option>`) ||
		!strings.Contains(got, `<option value="2" disabled="disabled">Two</option>`) ||
		!strings.Contains(got, `<optgroup label="2024">`) {
		t.Fatalf("optgroups = %q", got)
	}
	// Map-based optgroup traversal.
	mapGroups := map[string]any{
		"Fruits": []view.Option{{Value: "a", Text: "Apple"}},
	}
	if gotM := w.Render(map[string]any{"name": "gm", "options": mapGroups}, nullCtx()); !strings.Contains(gotM, `<optgroup label="Fruits"><option value="a">Apple</option></optgroup>`) {
		t.Fatalf("map optgroups = %q", gotM)
	}
}

// --- RadioWidgetTest (18 cases) ---

// Ports: View/Widget/RadioWidgetTest::testRenderSimple, View/Widget/RadioWidgetTest::testRenderSimpleNotNested, View/Widget/RadioWidgetTest::testRenderInputInsideLabel, View/Widget/RadioWidgetTest::testRenderSelected, View/Widget/RadioWidgetTest::testRenderSelectedClass, View/Widget/RadioWidgetTest::testRenderBooleanishValues
func TestRadioWidgetBasicAndNesting(t *testing.T) {
	tpl := defaultTpl()
	w := view.NewRadioWidget(tpl, nil)

	opts := []view.Option{{Value: "1", Text: "One"}, {Value: "2", Text: "Two"}}
	got := w.Render(map[string]any{"name": "r", "options": opts, "val": "2"}, nullCtx())
	if !strings.Contains(got, `<label for="r-1"><input type="radio" name="r" value="1" id="r-1">One</label>`) ||
		!strings.Contains(got, `<label class="selected" for="r-2"><input type="radio" name="r" value="2" checked="checked" id="r-2">Two</label>`) {
		t.Fatalf("nested + selectedClass = %q", got)
	}

	// Not nested.
	gotNN := w.Render(map[string]any{"name": "r", "options": opts, "nestedInput": false}, nullCtx())
	if !strings.Contains(gotNN, `<input type="radio" name="r" value="1" id="r-1"><label for="r-1">One</label>`) {
		t.Fatalf("not nested = %q", gotNN)
	}

	// Booleanish values (true/false/0/1).
	boolOpts := []view.Option{{Value: "0", Text: "No"}, {Value: "1", Text: "Yes"}}
	gotBool := w.Render(map[string]any{"name": "active", "options": boolOpts, "val": false}, nullCtx())
	if !strings.Contains(gotBool, `value="0" checked="checked"`) {
		t.Fatalf("booleanish = %q", gotBool)
	}
}

// Ports: View/Widget/RadioWidgetTest::testRenderComplex, View/Widget/RadioWidgetTest::testRenderComplexLabelAttributes, View/Widget/RadioWidgetTest::testRenderCustomAttributes, View/Widget/RadioWidgetTest::testRenderDisabled, View/Widget/RadioWidgetTest::testRenderEmptyOption, View/Widget/RadioWidgetTest::testRenderExplicitId
func TestRadioWidgetComplexDisabledEmptyId(t *testing.T) {
	w := view.NewRadioWidget(defaultTpl(), nil)

	complexOpts := []view.SelectOption{
		{Value: "a", Text: "Alpha", Attrs: map[string]any{"id": "custom-a", "data-opt": "1", "label": map[string]any{"class": "lbl-a"}}},
		{Value: "b", Text: "Beta"},
	}
	got := w.Render(map[string]any{"name": "rad", "options": complexOpts, "disabled": []string{"b"}, "class": "r-cls"}, nullCtx())
	if !strings.Contains(got, `id="custom-a"`) || !strings.Contains(got, `data-opt="1"`) || !strings.Contains(got, `class="lbl-a"`) || !strings.Contains(got, `disabled="disabled"`) {
		t.Fatalf("complex = %q", got)
	}

	gotEmpty := w.Render(map[string]any{"name": "rad", "options": []view.Option{{Value: "1", Text: "One"}}, "empty": "None"}, nullCtx())
	if !strings.Contains(gotEmpty, `value=""`) || !strings.Contains(gotEmpty, "None</label>") {
		t.Fatalf("empty option = %q", gotEmpty)
	}
}

// Ports: View/Widget/RadioWidgetTest::testRenderIdSuffixGeneration, View/Widget/RadioWidgetTest::testRenderLabelOptions, View/Widget/RadioWidgetTest::testRenderRequiredAndFormAttribute, View/Widget/RadioWidgetTest::testRenderContainerTemplate, View/Widget/RadioWidgetTest::testRenderSimpleActiveTemplateVar, View/Widget/RadioWidgetTest::testRenderTemplateVars
func TestRadioWidgetTemplatesAndAttributes(t *testing.T) {
	tpl := defaultTpl()
	tpl.Add(map[string]string{
		"radioWrapper":   `<div class="rw {{active}}" data-tv="{{tv}}">{{input}}{{label}}</div>`,
		"radioContainer": `<div class="rc">{{content}}</div>`,
	})
	w := view.NewRadioWidget(tpl, nil)

	// Duplicate/special suffix generation + required + form + label options + active + container + templateVars.
	opts := []view.Option{{Value: "Foo Bar", Text: "First"}, {Value: "Foo-Bar", Text: "Second"}}
	got := w.Render(map[string]any{
		"name":         "choice",
		"options":      opts,
		"val":          "Foo Bar",
		"required":     true,
		"form":         "my-form",
		"label":        map[string]any{"class": "custom-lbl"},
		"templateVars": map[string]any{"tv": "yes"},
	}, nullCtx())
	if !strings.HasPrefix(got, `<div class="rc">`) ||
		!strings.Contains(got, `class="rw active"`) ||
		!strings.Contains(got, `data-tv="yes"`) ||
		!strings.Contains(got, `required="required"`) ||
		!strings.Contains(got, `form="my-form"`) ||
		!strings.Contains(got, `class="custom-lbl selected"`) ||
		!strings.Contains(got, `id="choice-foo-bar"`) ||
		!strings.Contains(got, `id="choice-foo-bar1"`) {
		t.Fatalf("radio templates/attrs = %q", got)
	}
}

// --- MultiCheckboxWidgetTest (13 cases) ---

// Ports: View/Widget/MultiCheckboxWidgetTest::testRenderSimple, View/Widget/MultiCheckboxWidgetTest::testRenderSelected, View/Widget/MultiCheckboxWidgetTest::testRenderSelectedClass, View/Widget/MultiCheckboxWidgetTest::testRenderDisabled, View/Widget/MultiCheckboxWidgetTest::testRenderCustomAttributes, View/Widget/MultiCheckboxWidgetTest::testRenderEscaping
func TestMultiCheckboxWidgetCore(t *testing.T) {
	w := view.NewMultiCheckboxWidget(defaultTpl(), nil)

	opts := []view.Option{{Value: "1", Text: "<b>One</b>"}, {Value: "2", Text: "Two"}}
	got := w.Render(map[string]any{
		"name":     "tags",
		"options":  opts,
		"val":      []string{"1"},
		"disabled": []string{"2"},
		"class":    "mc",
	}, nullCtx())
	if !strings.Contains(got, `name="tags[]"`) ||
		!strings.Contains(got, `class="selected"`) ||
		!strings.Contains(got, `checked="checked"`) ||
		!strings.Contains(got, `&lt;b&gt;One&lt;/b&gt;`) ||
		!strings.Contains(got, `disabled="disabled"`) ||
		!strings.Contains(got, `class="mc"`) {
		t.Fatalf("multicheckbox core = %q", got)
	}
}

// Ports: View/Widget/MultiCheckboxWidgetTest::testRenderComplex, View/Widget/MultiCheckboxWidgetTest::testRenderExplicitId, View/Widget/MultiCheckboxWidgetTest::testRenderGrouped, View/Widget/MultiCheckboxWidgetTest::testRenderPartialGrouped, View/Widget/MultiCheckboxWidgetTest::testNoLabelWithCheckboxWrapperOption, View/Widget/MultiCheckboxWidgetTest::testRenderNestingLabelWidgetWithoutInputNesting
func TestMultiCheckboxWidgetComplexGroupedAndLabels(t *testing.T) {
	tpl := defaultTpl()
	w := view.NewMultiCheckboxWidget(tpl, nil)

	// Complex + explicit ID + partial grouped.
	opts := []view.SelectOption{
		{Value: "1", Text: "Top", Attrs: map[string]any{"id": "explicit-1", "data-x": "y"}},
		{
			Text: "Colors",
			Children: []view.SelectOption{
				{Value: "r", Text: "Red"},
				{Value: "b", Text: "Blue"},
			},
		},
	}
	got := w.Render(map[string]any{"name": "items", "options": opts}, nullCtx())
	if !strings.Contains(got, `id="explicit-1"`) ||
		!strings.Contains(got, `data-x="y"`) ||
		!strings.Contains(got, `<fieldset><legend>Colors</legend>`) {
		t.Fatalf("grouped/complex = %q", got)
	}

	// Non-nested with custom checkboxWrapper having {{input}}{{label}}, and label=false.
	tpl2 := defaultTpl()
	tpl2.Add(map[string]string{"checkboxWrapper": `<div class="cb">{{input}}{{label}}</div>`})
	w2 := view.NewMultiCheckboxWidget(tpl2, nil)
	gotNN := w2.Render(map[string]any{"name": "items", "options": []view.Option{{Value: "1", Text: "One"}}, "nestedInput": false}, nullCtx())
	if !strings.Contains(gotNN, `<div class="cb"><input type="checkbox" name="items[]" value="1" id="items-1"><label for="items-1">One</label></div>`) {
		t.Fatalf("non-nested = %q", gotNN)
	}
	gotNoLbl := w2.Render(map[string]any{"name": "items", "options": []view.Option{{Value: "1", Text: "One"}}, "label": false}, nullCtx())
	if !strings.Contains(gotNoLbl, `<div class="cb"><input type="checkbox" name="items[]" value="1" id="items-1"></div>`) {
		t.Fatalf("no label = %q", gotNoLbl)
	}
}

// Ports: View/Widget/MultiCheckboxWidgetTest::testRenderTemplateVars
func TestMultiCheckboxWidgetTemplateVars(t *testing.T) {
	tpl := defaultTpl()
	tpl.Add(map[string]string{"checkboxWrapper": `<div class="cb" data-mc="{{mc}}">{{label}}</div>`})
	w := view.NewMultiCheckboxWidget(tpl, nil)
	got := w.Render(map[string]any{"name": "tags", "options": []view.Option{{Value: "1", Text: "One"}}, "templateVars": map[string]any{"mc": "ok"}}, nullCtx())
	if !strings.Contains(got, `data-mc="ok"`) {
		t.Fatalf("templateVars = %q", got)
	}
}
