package view_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

// renderWithSet renders src as a template of an application that uses the
// template set name.
func renderWithSet(t *testing.T, name, src string, vars map[string]any) string {
	t.Helper()
	set := view.NewTemplates(fstest.MapFS{"Forms/f.html": {Data: []byte(src)}}, false).UseTemplateSet(name)
	out, err := view.NewBuilder().SetTemplatePath("Forms").SetTemplate("f").DisableAutoLayout().
		SetVars(vars, false).Build(set, nil).Render(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The bootstrap set gives every kind of control Bootstrap's class and a
// labelled container, so an application's forms are styled and accessible
// without any markup of its own.
func TestBootstrapSetControls(t *testing.T) {
	vars := map[string]any{"opts": []string{"a", "b"}}
	cases := []struct{ src, want string }{
		{`{{(form).Control "title"}}`,
			`<div class="mb-3 text"><label for="title" class="form-label">Title</label><input type="text" name="title" id="title" class="form-control"></div>`},
		{`{{(form).Control "password"}}`,
			`<div class="mb-3 password"><label for="password" class="form-label">Password</label><input type="password" name="password" id="password" class="form-control"></div>`},
		{`{{(form).Control "email"}}`,
			`<div class="mb-3 email"><label for="email" class="form-label">Email</label><input type="email" name="email" id="email" class="form-control"></div>`},
		{`{{(form).Control "price" "type" "number"}}`,
			`<div class="mb-3 number"><label for="price" class="form-label">Price</label><input type="number" name="price" id="price" class="form-control"></div>`},
		{`{{(form).Control "body" "type" "textarea" "class" "wide"}}`,
			`<div class="mb-3 textarea"><label for="body" class="form-label">Body</label><textarea name="body" id="body" class="wide form-control"></textarea></div>`},
		{`{{(form).Control "size" "options" .opts}}`,
			`<div class="mb-3 select"><label for="size" class="form-label">Size</label><select name="size" id="size" class="form-select"><option value="0">a</option><option value="1">b</option></select></div>`},
		{`{{(form).Control "sizes._ids" "options" .opts}}`,
			`<div class="mb-3 select"><label for="sizes-ids" class="form-label">Sizes</label><input type="hidden" name="sizes[_ids]" value=""><select name="sizes[_ids][]" multiple="multiple" id="sizes-ids" class="form-select"><option value="0">a</option><option value="1">b</option></select></div>`},
		{`{{(form).Select "size" .opts}}`,
			`<select name="size" class="form-select"><option value="0">a</option><option value="1">b</option></select>`},
		{`{{(form).Control "photo" "type" "file"}}`,
			`<div class="mb-3 file"><label for="photo" class="form-label">Photo</label><input type="file" name="photo" id="photo" class="form-control"></div>`},
		{`{{(form).Control "starts" "type" "date"}}`,
			`<div class="mb-3 date"><label for="starts" class="form-label">Starts</label><input type="date" name="starts" id="starts" class="form-control"></div>`},
		{`{{(form).Control "at" "type" "time"}}`,
			`<div class="mb-3 time"><label for="at" class="form-label">At</label><input type="time" name="at" id="at" class="form-control"></div>`},
		{`{{(form).Control "level" "type" "range"}}`,
			`<div class="mb-3 range"><label for="level" class="form-label">Level</label><input type="range" name="level" id="level" class="form-range"></div>`},
		{`{{(form).Control "id" "type" "hidden"}}`, `<input type="hidden" name="id" id="id">`},
		{`{{(form).Submit "Save"}}`, `<div class="mb-3"><input type="submit" value="Save" class="btn btn-primary"></div>`},
		{`{{(form).Button "Save"}}`, `<button type="submit" class="btn btn-primary">Save</button>`},
		{`{{(form).Button "Delete" "class" "btn btn-danger"}}`, `<button type="submit" class="btn btn-danger">Delete</button>`},
	}
	for _, c := range cases {
		if got := renderWithSet(t, view.TemplateSetBootstrap, c.src, vars); got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.src, got, c.want)
		}
	}
}

// An invalid control is marked with is-invalid and aria-invalid, and its
// message is in an .invalid-feedback element that aria-describedby names,
// so both sighted users and screen readers learn what to fix.
func TestBootstrapSetMarksErrors(t *testing.T) {
	a := &invalidArticle{Title: "x"}
	a.SetFieldErrors("title", validation.FieldErrors{{Rule: "minLength", Message: "Too <short>"}}, false)
	a.SetFieldErrors("body", validation.FieldErrors{{Rule: "notBlank", Message: "Cannot be empty"}, {Rule: "email", Message: "No good!"}}, false)
	src := `{{(form).Create .article "url" "/a"}}{{(form).Control "title"}}|{{(form).Control "body" "type" "textarea"}}{{(form).End}}`
	got := renderWithSet(t, view.TemplateSetBootstrap, src, map[string]any{"article": a})
	got = strings.TrimSuffix(got[strings.Index(got, ">")+1:], "</form>")
	want := `<div class="mb-3 text error"><label for="title" class="form-label">Title</label>` +
		`<input type="text" name="title" id="title" class="form-control is-invalid" aria-invalid="true" aria-describedby="title-error" value="x">` +
		`<div class="invalid-feedback" id="title-error">Too &lt;short&gt;</div></div>|` +
		`<div class="mb-3 textarea error"><label for="body" class="form-label">Body</label>` +
		`<textarea name="body" id="body" class="form-control is-invalid" aria-invalid="true" aria-describedby="body-error"></textarea>` +
		`<div class="invalid-feedback" id="body-error"><ul class="mb-0"><li>Cannot be empty</li><li>No good!</li></ul></div></div>`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// registerPlainSet registers the test's own set once, however often the
// tests run (go test -count).
var registerPlainSet = sync.OnceFunc(func() {
	view.RegisterTemplateSet("test-plain", view.TemplateSet{Form: map[string]string{
		"inputContainer": `<p class="{{type}}">{{content}}</p>`,
		"inputClass":     "field",
	}})
})

// The default set is CakePHP's markup, so choosing it explicitly changes
// nothing, and an application's own set replaces only the templates it
// names.
func TestTemplateSetDefaultAndCustom(t *testing.T) {
	src := `{{(form).Control "title"}}`
	want := `<div class="input text"><label for="title">Title</label><input type="text" name="title" id="title"></div>`
	if got := renderWithSet(t, view.TemplateSetDefault, src, nil); got != want {
		t.Errorf("default set: %s", got)
	}
	registerPlainSet()
	want = `<p class="text"><label for="title">Title</label><input type="text" name="title" id="title" class="field"></p>`
	if got := renderWithSet(t, "test-plain", src, nil); got != want {
		t.Errorf("custom set: %s", got)
	}
	bs, ok := view.LookupTemplateSet(view.TemplateSetBootstrap)
	if !ok || bs.Form["errorClass"] != "is-invalid" {
		t.Fatalf("LookupTemplateSet(bootstrap) = %v, %v", bs, ok)
	}
	bs.Form["errorClass"] = "changed"
	if again, _ := view.LookupTemplateSet(view.TemplateSetBootstrap); again.Form["errorClass"] != "is-invalid" {
		t.Error("changing a looked-up set changed the registered one")
	}
}

// Choosing or registering sets is start-up configuration: a mistake there
// panics at once rather than rendering unstyled pages.
func TestTemplateSetMisuse(t *testing.T) {
	mustPanic := func(what string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s did not panic", what)
			}
		}()
		f()
	}
	mustPanic("unknown set", func() { view.NewTemplates(fstest.MapFS{}, false).UseTemplateSet("no-such-set") })
	mustPanic("duplicate set", func() { view.RegisterTemplateSet(view.TemplateSetBootstrap, view.TemplateSet{}) })
	mustPanic("empty name", func() { view.RegisterTemplateSet("", view.TemplateSet{}) })
}
