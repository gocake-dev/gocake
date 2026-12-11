package view_test

import (
	"testing"

	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

// ariaPost is a form entity whose title has a validation error.
func ariaPost() *Post {
	p := &Post{}
	p.SetErrors(validation.Errors{"title": fieldErr("Required")}, true)
	return p
}

// Ports: View/Helper/FormHelperTest::testControlLabelFalse
// A control without a label has no accessible name unless the placeholder
// becomes its aria-label; screen readers would otherwise announce a bare
// text box. (CakePHP's required attribute and validity message, which the
// PHP case also checks, come from validation rules gocake's FormHelper does
// not read yet.)
func TestFormControlLabelFalse(t *testing.T) {
	cases := []struct{ src, want string }{
		{`{{(form).Control "title" "label" false}}`,
			`<div class="input text"><input type="text" name="title" id="title"></div>`},
		{`{{(form).Control "title" "label" false "placeholder" "Add title"}}`,
			`<div class="input text"><input type="text" name="title" id="title" placeholder="Add title" aria-label="Add title"></div>`},
		{`{{(form).Control "title" "placeholder" "Add title"}}`,
			`<div class="input text"><label for="title">Title</label><input type="text" name="title" id="title" placeholder="Add title"></div>`},
		{`{{(form).Control "title" "label" false "placeholder" "Add title" "aria-label" "Own"}}`,
			`<div class="input text"><input type="text" name="title" id="title" placeholder="Add title" aria-label="Own"></div>`},
	}
	for _, c := range cases {
		if got := formBody(renderForm(t, c.src, nil, nil)); got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.src, got, c.want)
		}
	}
}

// aria-describedby points at the error message only when the templates
// will write that message with the id (FormHelper.php's check on the error
// and inputContainerError templates); otherwise it would name an element
// that does not exist.
func TestFormControlAriaDescribedByNeedsErrorID(t *testing.T) {
	src := `{{(form).Create .p}}{{(form).Control "title"}}{{(form).End}}`
	vars := map[string]any{"p": ariaPost()}
	want := `<div class="input text error"><label for="title">Title</label><input type="text" name="title" id="title" class="form-error" aria-invalid="true" aria-describedby="title-error" value=""><div class="error-message" id="title-error">Required</div></div>`
	if got := formBody(renderForm(t, src, nil, vars)); got != want {
		t.Errorf("default set\ngot  %s\nwant %s", got, want)
	}

	view.RegisterTemplateSet("test-error-no-id", view.TemplateSet{Form: map[string]string{
		"error": `<div class="error-message">{{content}}</div>`,
	}})
	want = `<div class="input text error"><label for="title">Title</label><input type="text" name="title" id="title" class="form-error" aria-invalid="true" value=""><div class="error-message">Required</div></div>`
	if got := formBody(renderWithSet(t, "test-error-no-id", src, vars)); got != want {
		t.Errorf("error without id\ngot  %s\nwant %s", got, want)
	}

	// The error is shown by the form group instead of the container: the
	// group gets {{error}} (FormHelper::_groupTemplate), but the container
	// does not show it, so no aria-describedby.
	view.RegisterTemplateSet("test-error-in-group", view.TemplateSet{Form: map[string]string{
		"formGroup":           `{{label}}{{input}}{{error}}`,
		"inputContainerError": `<div class="{{type}} error">{{content}}</div>`,
	}})
	want = `<div class="text error"><label for="title">Title</label><input type="text" name="title" id="title" class="form-error" aria-invalid="true" value=""><div class="error-message" id="title-error">Required</div></div>`
	if got := formBody(renderWithSet(t, "test-error-in-group", src, vars)); got != want {
		t.Errorf("error in group\ngot  %s\nwant %s", got, want)
	}
}

// A multiple select normally sends an empty list through a hidden input,
// so that clearing every choice is seen by the server; hiddenField false
// leaves it out (FormHelper::select) and is not written as an attribute.
func TestFormSelectMultipleHiddenFieldFalse(t *testing.T) {
	vars := map[string]any{"opts": []string{"a", "b"}}
	cases := []struct{ src, want string }{
		{`{{(form).Select "tags" .opts "multiple" "true" "hiddenField" "false"}}`,
			`<select name="tags[]" multiple="multiple"><option value="0">a</option><option value="1">b</option></select>`},
		{`{{(form).Control "tags" "options" .opts "multiple" true "hiddenField" false}}`,
			`<div class="input select"><label for="tags">Tags</label><select name="tags[]" multiple="multiple" id="tags"><option value="0">a</option><option value="1">b</option></select></div>`},
		{`{{(form).Select "tags" .opts "multiple" "true" "hiddenField" "true"}}`,
			`<input type="hidden" name="tags" value=""><select name="tags[]" multiple="multiple"><option value="0">a</option><option value="1">b</option></select>`},
		{`{{(form).Select "tag" .opts "hiddenField" "false"}}`,
			`<select name="tag"><option value="0">a</option><option value="1">b</option></select>`},
	}
	for _, c := range cases {
		if got := formBody(renderForm(t, c.src, nil, vars)); got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.src, got, c.want)
		}
	}
}

// RadioWidget's empty option: only true means the label "empty" (any
// other text, "1" included, is the label), and a choice list that already
// has a "" choice gets one empty radio, first, not two.
func TestFormRadioEmpty(t *testing.T) {
	vars := map[string]any{
		"v":         []view.Option{{Value: "v", Text: "value"}},
		"withEmpty": []view.Option{{Value: "v", Text: "value"}, {Value: "", Text: "none"}},
	}
	cases := []struct{ src, want string }{
		{`{{(form).Radio "f" .v "hiddenField" false "empty" "1"}}`,
			`<label for="f"><input type="radio" name="f" value="" id="f">1</label>` +
				`<label for="f-v"><input type="radio" name="f" value="v" id="f-v">value</label>`},
		{`{{(form).Radio "f" .withEmpty "hiddenField" false "empty" true}}`,
			`<label for="f"><input type="radio" name="f" value="" id="f">empty</label>` +
				`<label for="f-v"><input type="radio" name="f" value="v" id="f-v">value</label>`},
		{`{{(form).Radio "f" .withEmpty "hiddenField" false}}`,
			`<label for="f-v"><input type="radio" name="f" value="v" id="f-v">value</label>` +
				`<label for="f"><input type="radio" name="f" value="" id="f">none</label>`},
	}
	for _, c := range cases {
		if got := formBody(renderForm(t, c.src, nil, vars)); got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.src, got, c.want)
		}
	}
}
