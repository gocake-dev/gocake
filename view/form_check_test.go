package view_test

import (
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

// checkArticle is an entity with a boolean column and validation errors.
type checkArticle struct {
	orm.Entity
	ID        int
	Title     string
	Published bool
	Active    *bool
}

// formBody strips the form tags and the hidden block of Create from a
// rendered form, leaving the controls.
func formBody(got string) string {
	if strings.HasPrefix(got, "<form") {
		got = got[strings.Index(got, ">")+1:]
		if strings.HasPrefix(got, "<div hidden") {
			got = got[strings.Index(got, "</div>")+len("</div>"):]
		}
	}
	return strings.TrimSuffix(got, "</form>")
}

// Ports: View/Helper/FormHelperTest::testCheckbox, View/Helper/FormHelperTest::testCheckboxHiddenField, View/Helper/FormHelperTest::testCheckboxCustomNameAttribute
// An unchecked box sends nothing, so the hidden input of the same name in
// front of it is what tells the controller the box was cleared; its value
// can be chosen or the input left out, and a custom name applies to both.
func TestFormCheckbox(t *testing.T) {
	cases := []struct{ src, want string }{
		{`{{(form).Checkbox "Model.field"}}`,
			`<input type="hidden" name="Model[field]" value="0"><input type="checkbox" name="Model[field]" value="1">`},
		{`{{(form).Checkbox "Model.field" "id" "theID" "value" "myvalue" "form" "my-form"}}`,
			`<input type="hidden" name="Model[field]" value="0" form="my-form"><input type="checkbox" name="Model[field]" value="myvalue" id="theID" form="my-form">`},
		{`{{(form).Checkbox "UserForm.something" "hiddenField" false}}`,
			`<input type="checkbox" name="UserForm[something]" value="1">`},
		{`{{(form).Checkbox "UserForm.something" "value" "Y" "hiddenField" ""}}`,
			`<input type="hidden" name="UserForm[something]" value=""><input type="checkbox" name="UserForm[something]" value="Y">`},
		{`{{(form).Checkbox "UserForm.something" "value" "Y" "hiddenField" "N"}}`,
			`<input type="hidden" name="UserForm[something]" value="N"><input type="checkbox" name="UserForm[something]" value="Y">`},
		{`{{(form).Checkbox "Test.test" "name" "myField"}}`,
			`<input type="hidden" name="myField" value="0"><input type="checkbox" name="myField" value="1">`},
		{`{{(form).Checkbox "x" "disabled" true}}`,
			`<input type="hidden" name="x" value="0" disabled="disabled"><input type="checkbox" name="x" value="1" disabled="disabled">`},
	}
	for _, c := range cases {
		if got := renderForm(t, c.src, nil, nil); got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.src, got, c.want)
		}
	}
}

// Ports: View/Helper/FormHelperTest::testCheckboxDefaultValue, View/Helper/FormHelperTest::testCheckboxZeroValue
// The submitted value wins over the default, so a box the user cleared
// stays cleared when the form comes back with errors; the default applies
// only when there is no value at all. A box whose value is "0" is still a
// box of its own, with the hidden value chosen for it. (The last block of
// testCheckboxDefaultValue reads a schema default, which an entity of Go
// has as its zero value; TestFormControlCheckbox checks a bool property.)
func TestFormCheckboxDefaultValue(t *testing.T) {
	base := formReq(t, "POST", "/", "")
	cases := []struct {
		data any
		src  string
		want string
	}{
		{false, `{{(form).Checkbox "Model.field" "default" true "hiddenField" false}}`,
			`<input type="checkbox" name="Model[field]" value="1">`},
		{nil, `{{(form).Checkbox "Model.field" "default" true "hiddenField" false}}`,
			`<input type="checkbox" name="Model[field]" value="1" checked="checked">`},
		{true, `{{(form).Checkbox "Model.field" "default" false "hiddenField" false}}`,
			`<input type="checkbox" name="Model[field]" value="1" checked="checked">`},
		{nil, `{{(form).Checkbox "Model.field" "default" false "hiddenField" false}}`,
			`<input type="checkbox" name="Model[field]" value="1">`},
		{nil, `{{(form).Control "User.get_spam" "type" "checkbox" "value" "0" "hiddenField" "1"}}`,
			`<div class="input checkbox"><label for="user-get-spam"><input type="hidden" name="User[get_spam]" value="1"><input type="checkbox" name="User[get_spam]" value="0" id="user-get-spam">Get Spam</label></div>`},
		{nil, `{{(form).Control "User.get_spam" "type" "checkbox" "value" "0" "hiddenField" ""}}`,
			`<div class="input checkbox"><label for="user-get-spam"><input type="hidden" name="User[get_spam]" value=""><input type="checkbox" name="User[get_spam]" value="0" id="user-get-spam">Get Spam</label></div>`},
	}
	for _, c := range cases {
		req := base
		if c.data != nil {
			req = base.WithParsedBody(map[string]any{"Model": map[string]any{"field": c.data}})
		}
		if got := renderForm(t, c.src, req, nil); got != c.want {
			t.Errorf("data %v: %s\ngot  %s\nwant %s", c.data, c.src, got, c.want)
		}
	}
}

// Ports: View/Helper/FormHelperTest::testCheckboxCheckedAndError
// A box with an error keeps the submitted state and carries the error
// class, so the user sees what they chose and that it was refused.
func TestFormCheckboxCheckedAndError(t *testing.T) {
	a := &checkArticle{}
	a.SetFieldErrors("published", validation.FieldErrors{{Rule: "x", Message: "Bad"}}, false)
	vars := map[string]any{"a": a}
	req := formReq(t, "POST", "/", "published=myvalue")
	got := formBody(renderForm(t, `{{(form).Create .a}}{{(form).Checkbox "published" "id" "theID" "value" "myvalue"}}{{(form).End}}`, req, vars))
	want := `<input type="hidden" name="published" value="0" class="form-error"><input type="checkbox" name="published" value="myvalue" id="theID" class="form-error" checked="checked">`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	req = formReq(t, "POST", "/", "published=")
	got = formBody(renderForm(t, `{{(form).Create .a}}{{(form).Checkbox "published"}}{{(form).End}}`, req, vars))
	want = `<input type="hidden" name="published" value="0" class="form-error"><input type="checkbox" name="published" value="1" class="form-error">`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Ports: View/Helper/FormHelperTest::testControlCheckbox
// A boolean field becomes a checkbox nested in its label, with the hidden
// input before the label; without a label the inputs stand alone. The
// entity's Go type stands for the schema's boolean column. (The escape
// option of the label is not ported.)
func TestFormControlCheckbox(t *testing.T) {
	on := true
	vars := map[string]any{"a": &checkArticle{}, "b": &checkArticle{ID: 1, Active: &on}}
	cases := []struct{ src, want string }{
		{`{{(form).Create .a}}{{(form).Control "active"}}{{(form).End}}`,
			`<div class="input checkbox"><input type="hidden" name="active" value="0"><label for="active"><input type="checkbox" name="active" value="1" id="active">Active</label></div>`},
		{`{{(form).Control "Articles.active" "label" false "checked" true}}`,
			`<div class="input checkbox"><input type="hidden" name="Articles[active]" value="0"><input type="checkbox" name="Articles[active]" value="1" id="articles-active" checked="checked"></div>`},
		{`{{(form).Control "Articles.active" "label" false "checked" 1}}`,
			`<div class="input checkbox"><input type="hidden" name="Articles[active]" value="0"><input type="checkbox" name="Articles[active]" value="1" id="articles-active" checked="checked"></div>`},
		{`{{(form).Control "Articles.active" "label" false "checked" "1"}}`,
			`<div class="input checkbox"><input type="hidden" name="Articles[active]" value="0"><input type="checkbox" name="Articles[active]" value="1" id="articles-active" checked="checked"></div>`},
		{`{{(form).Control "Articles.disabled" "label" "Disabled" "type" "checkbox" "data-foo" "disabled"}}`,
			`<div class="input checkbox"><input type="hidden" name="Articles[disabled]" value="0"><label for="articles-disabled"><input type="checkbox" name="Articles[disabled]" value="1" id="articles-disabled" data-foo="disabled">Disabled</label></div>`},
		{`{{(form).Create .a}}{{(form).Control "published"}}{{(form).End}}`,
			`<div class="input checkbox"><input type="hidden" name="published" value="0"><label for="published"><input type="checkbox" name="published" value="1" id="published">Published</label></div>`},
		{`{{(form).Create .b}}{{(form).Control "active"}}{{(form).End}}`,
			`<div class="input checkbox"><input type="hidden" name="active" value="0"><label for="active"><input type="checkbox" name="active" value="1" id="active" checked="checked">Active</label></div>`},
	}
	for _, c := range cases {
		if got := formBody(renderForm(t, c.src, nil, vars)); got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.src, got, c.want)
		}
	}
}

// Ports: View/Helper/FormHelperTest::testRadio, View/Helper/FormHelperTest::testRadioNoLabel, View/Helper/FormHelperTest::testRadioHiddenFieldValue, View/Helper/FormHelperTest::testRadioOutOfRange
// Each button sits in a label pointing at it, so a click on the text
// chooses it; the hidden input in front sends the field when no button is
// chosen. Ids come from the given id or the input name and the value, and
// a value that matches no choice checks nothing. (Per-choice attribute
// arrays and enum values are not ported.)
func TestFormRadio(t *testing.T) {
	a := &checkArticle{Title: "N"}
	vars := map[string]any{"ab": []string{"option A", "option B"}, "yn": []view.Option{{Value: "yes", Text: "Yes"}, {Value: "no", Text: "No"}},
		"pu": []view.Option{{Value: "Y", Text: "Published"}, {Value: "N", Text: "Unpublished"}}, "a": a,
		"one": []string{"option A"}, "v": []view.Option{{Value: "v", Text: "value"}}}
	cases := []struct{ src, want string }{
		{`{{(form).Radio "Model.field" .ab}}`,
			`<input type="hidden" name="Model[field]" value="" id="model-field">` +
				`<label for="model-field-0"><input type="radio" name="Model[field]" value="0" id="model-field-0">option A</label>` +
				`<label for="model-field-1"><input type="radio" name="Model[field]" value="1" id="model-field-1">option B</label>`},
		{`{{(form).Radio "Employee.vegetarian" .yn "form" "my-form" "id" "id-veg"}}`,
			`<input type="hidden" name="Employee[vegetarian]" value="" form="my-form" id="id-veg">` +
				`<label for="id-veg-yes"><input type="radio" name="Employee[vegetarian]" value="yes" id="id-veg-yes" form="my-form">Yes</label>` +
				`<label for="id-veg-no"><input type="radio" name="Employee[vegetarian]" value="no" id="id-veg-no" form="my-form">No</label>`},
		{`{{(form).Radio "Model.field" .ab "name" "Model[custom]"}}`,
			`<input type="hidden" name="Model[custom]" value="" id="model-field">` +
				`<label for="model-custom-0"><input type="radio" name="Model[custom]" value="0" id="model-custom-0">option A</label>` +
				`<label for="model-custom-1"><input type="radio" name="Model[custom]" value="1" id="model-custom-1">option B</label>`},
		{`{{(form).Create .a}}{{(form).Radio "title" .pu}}{{(form).End}}`,
			`<input type="hidden" name="title" value="" id="title">` +
				`<label for="title-y"><input type="radio" name="title" value="Y" id="title-y">Published</label>` +
				`<label for="title-n"><input type="radio" name="title" value="N" id="title-n" checked="checked">Unpublished</label>`},
		{`{{(form).Radio "Model.field" .ab "label" false}}`,
			`<input type="hidden" name="Model[field]" value="" id="model-field">` +
				`<input type="radio" name="Model[field]" value="0" id="model-field-0">` +
				`<input type="radio" name="Model[field]" value="1" id="model-field-1">`},
		{`{{(form).Radio "title" .one "hiddenField" "N"}}`,
			`<input type="hidden" name="title" value="N" id="title"><label for="title-0"><input type="radio" name="title" value="0" id="title-0">option A</label>`},
		{`{{(form).Radio "title" .one "hiddenField" ""}}`,
			`<input type="hidden" name="title" value="" id="title"><label for="title-0"><input type="radio" name="title" value="0" id="title-0">option A</label>`},
		{`{{(form).Radio "Model.field" .v "value" "nope"}}`,
			`<input type="hidden" name="Model[field]" value="" id="model-field"><label for="model-field-v"><input type="radio" name="Model[field]" value="v" id="model-field-v">value</label>`},
		{`{{(form).Radio "f" .v "hiddenField" false "empty" "true" "disabled" true}}`,
			`<label for="f"><input type="radio" name="f" value="" id="f" disabled="disabled">empty</label>` +
				`<label for="f-v"><input type="radio" name="f" value="v" id="f-v" disabled="disabled">value</label>`},
	}
	for _, c := range cases {
		if got := formBody(renderForm(t, c.src, nil, vars)); got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.src, got, c.want)
		}
	}
}

// Ports: View/Helper/FormHelperTest::testControlRadio, View/Helper/FormHelperTest::testRadioDefaultValue
// A radio control's label names the group and points at no single input;
// the buttons keep their own labels even when the group has none. The
// entity's value checks its button. (The enum column part of
// testControlRadio is not ported; testRadioDefaultValue's schema default
// is the entity's value here.)
func TestFormControlRadio(t *testing.T) {
	vars := map[string]any{"ab": []string{"A", "B"}, "pn": []view.Option{{Value: "1", Text: "positive"}, {Value: "-1", Text: "negative"}},
		"a": &checkArticle{Title: "1"}, "titles": []string{"option A", "option B"}}
	cases := []struct{ src, want string }{
		{`{{(form).Control "test" "type" "radio" "options" .ab}}`,
			`<div class="input radio"><label>Test</label><input type="hidden" name="test" value="" id="test">` +
				`<label for="test-0"><input type="radio" name="test" value="0" id="test-0">A</label>` +
				`<label for="test-1"><input type="radio" name="test" value="1" id="test-1">B</label></div>`},
		{`{{(form).Control "test" "type" "radio" "options" .ab "value" "0"}}`,
			`<div class="input radio"><label>Test</label><input type="hidden" name="test" value="" id="test">` +
				`<label for="test-0"><input type="radio" name="test" value="0" id="test-0" checked="checked">A</label>` +
				`<label for="test-1"><input type="radio" name="test" value="1" id="test-1">B</label></div>`},
		{`{{(form).Control "test" "type" "radio" "options" .ab "label" false}}`,
			`<div class="input radio"><input type="hidden" name="test" value="" id="test">` +
				`<label for="test-0"><input type="radio" name="test" value="0" id="test-0">A</label>` +
				`<label for="test-1"><input type="radio" name="test" value="1" id="test-1">B</label></div>`},
		{`{{(form).Control "accept" "type" "radio" "options" .pn "label" false}}`,
			`<div class="input radio"><input type="hidden" name="accept" value="" id="accept">` +
				`<label for="accept-1"><input type="radio" name="accept" value="1" id="accept-1">positive</label>` +
				`<label for="accept--1"><input type="radio" name="accept" value="-1" id="accept--1">negative</label></div>`},
		{`{{(form).Create .a}}{{(form).Control "title" "type" "radio"}}{{(form).End}}`,
			`<div class="input radio"><label>Title</label><input type="hidden" name="title" value="" id="title">` +
				`<label for="title-0"><input type="radio" name="title" value="0" id="title-0">option A</label>` +
				`<label for="title-1"><input type="radio" name="title" value="1" id="title-1" checked="checked">option B</label></div>`},
	}
	for _, c := range cases {
		if got := formBody(renderForm(t, c.src, nil, vars)); got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.src, got, c.want)
		}
	}
}

// The bootstrap set writes checks as Bootstrap's .form-check: the input
// before its form-check-label, the hidden input first; radio buttons each
// in their own .form-check under a form-label naming the group.
func TestBootstrapSetChecks(t *testing.T) {
	vars := map[string]any{"ab": []string{"A", "B"}}
	cases := []struct{ src, want string }{
		{`{{(form).Control "agree" "type" "checkbox"}}`,
			`<div class="mb-3 form-check checkbox"><input type="hidden" name="agree" value="0">` +
				`<input type="checkbox" name="agree" value="1" id="agree" class="form-check-input">` +
				`<label for="agree" class="form-check-label">Agree</label></div>`},
		{`{{(form).Checkbox "agree"}}`,
			`<input type="hidden" name="agree" value="0"><input type="checkbox" name="agree" value="1" class="form-check-input">`},
		{`{{(form).Control "size" "type" "radio" "options" .ab}}`,
			`<div class="mb-3 radio"><label class="form-label">Size</label><input type="hidden" name="size" value="" id="size">` +
				`<div class="form-check"><input type="radio" name="size" value="0" id="size-0" class="form-check-input"><label for="size-0" class="form-check-label">A</label></div>` +
				`<div class="form-check"><input type="radio" name="size" value="1" id="size-1" class="form-check-input"><label for="size-1" class="form-check-label">B</label></div></div>`},
	}
	for _, c := range cases {
		if got := renderWithSet(t, view.TemplateSetBootstrap, c.src, vars); got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.src, got, c.want)
		}
	}
}

// An invalid check is marked like any control: is-invalid, aria-invalid
// and aria-describedby on the input, the message in an .invalid-feedback
// that Bootstrap shows because it follows an .is-invalid element.
func TestBootstrapSetMarksInvalidChecks(t *testing.T) {
	a := &checkArticle{}
	a.SetFieldErrors("published", validation.FieldErrors{{Rule: "x", Message: "Must agree"}}, false)
	a.SetFieldErrors("title", validation.FieldErrors{{Rule: "x", Message: "Pick one"}}, false)
	vars := map[string]any{"a": a, "ab": []string{"A"}}
	got := formBody(renderWithSet(t, view.TemplateSetBootstrap, `{{(form).Create .a "url" "/a"}}{{(form).Control "published"}}|{{(form).Control "title" "type" "radio" "options" .ab}}{{(form).End}}`, vars))
	want := `<div class="mb-3 form-check checkbox error"><input type="hidden" name="published" value="0" class="is-invalid">` +
		`<input type="checkbox" name="published" value="1" id="published" class="form-check-input is-invalid" aria-invalid="true" aria-describedby="published-error">` +
		`<label for="published" class="form-check-label">Published</label>` +
		`<div class="invalid-feedback" id="published-error">Must agree</div></div>|` +
		`<div class="mb-3 radio error"><div class="is-invalid"><label class="form-label">Title</label><input type="hidden" name="title" value="" id="title" class="is-invalid">` +
		`<div class="form-check"><input type="radio" name="title" value="0" id="title-0" class="form-check-input is-invalid" aria-invalid="true" aria-describedby="title-error"><label for="title-0" class="form-check-label">A</label></div>` +
		`</div><div class="invalid-feedback" id="title-error">Pick one</div></div>`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
