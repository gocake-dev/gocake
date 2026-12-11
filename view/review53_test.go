package view_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

type formAccount struct {
	ID       int
	Email    string
	Password string
}

// A password control is never filled from the entity or the posted data:
// writing a password (or its hash) back into the page would put it in
// the HTML, caches and the browser's history. CakePHP fills it; gocake
// does not (specs/view.md). A value given explicitly is still written.
func TestFormPasswordIsNotPrefilled(t *testing.T) {
	post := formReq(t, "POST", "/login", "email=a%40b.c&password=secret")
	got := renderForm(t, `{{(form).Create .account "url" "/login"}}{{(form).Control "email"}}{{(form).Control "password"}}`, post,
		map[string]any{"account": &formAccount{Email: "a@b.c", Password: "$2y$hash"}})
	if strings.Contains(got, "secret") || strings.Contains(got, "hash") {
		t.Errorf("the password was written into the page: %s", got)
	}
	if !strings.Contains(got, `value="a@b.c"`) {
		t.Errorf("the email lost its value: %s", got)
	}
	got = renderForm(t, `{{(form).Create nil "url" "/x"}}{{(form).Control "password" "value" "given"}}`, post, nil)
	if !strings.Contains(got, `value="given"`) {
		t.Errorf("an explicit value was dropped: %s", got)
	}
}

type taggedWithErrors struct {
	orm.Entity
	ID   int
	Tags []formTag
}

// The errors of a tags._ids select are the association's: Error writes
// them with the id tags-error, as FormHelper::error strips "._ids", and
// the control's aria-describedby names that same element (CakePHP points
// it at tags-ids-error, which no element has).
func TestFormIdsFieldErrors(t *testing.T) {
	a := &taggedWithErrors{}
	a.SetFieldErrors("tags", validation.FieldErrors{{Rule: "count", Message: "Pick a tag"}}, false)
	got := renderForm(t, `{{(form).Create .article "url" "/a"}}{{(form).Control "tags._ids" "options" .tags}}|{{(form).Error "tags._ids"}}`,
		nil, map[string]any{"article": a, "tags": []view.Option{{Value: "1", Text: "blue"}}})
	if !strings.Contains(got, `aria-describedby="tags-error"`) {
		t.Errorf("aria-describedby does not name tags-error: %s", got)
	}
	_, after, _ := strings.Cut(got, "|")
	if want := `<div class="error-message" id="tags-error">Pick a tag</div>`; after != want {
		t.Errorf("Error(tags._ids) = %s, want %s", after, want)
	}
}

// An unknown serialize option is a programming error reported as one,
// not a 200 whose body is null.
func TestJSONViewUnsupportedSerializeOption(t *testing.T) {
	_, out, err := renderJSON(t, map[string]any{"a": 1}, map[string]any{"serialize": 42}, nil, nil)
	if !errors.Is(err, view.ErrSerializeOption) || out != "" {
		t.Errorf("got %q, %v; want ErrSerializeOption", out, err)
	}
}

// The zero Builder is usable, as a Go zero value should be.
func TestZeroBuilderIsUsable(t *testing.T) {
	var b view.Builder
	b.SetVar("a", 1).SetOption("serialize", "a")
	if b.Var("a") != 1 || b.Option("serialize") != "a" {
		t.Fatalf("var %v option %v", b.Var("a"), b.Option("serialize"))
	}
	var b2 view.Builder
	if b2.SetVars(map[string]any{"x": 2}, true).Var("x") != 2 {
		t.Error("SetVars on the zero Builder lost the variable")
	}
}

// A template path that already ends in the view class's sub-directory is
// not given it twice: Articles/json renders Articles/json/index.html,
// View::_getTemplateFileName.
func TestSerializedViewTemplatePathEndingInSubDir(t *testing.T) {
	set := view.NewTemplates(fstest.MapFS{"Articles/json/index.html": {Data: []byte(`{"ok":true}`)}}, false)
	for _, p := range []string{"Articles", "Articles/json"} {
		out, err := view.NewBuilder().SetTemplatePath(p).SetTemplate("index").SetClass(view.JSONView).
			Build(set, nil).Render(context.Background())
		if err != nil || out != `{"ok":true}` {
			t.Errorf("template path %s: %q, %v", p, out, err)
		}
	}
}
