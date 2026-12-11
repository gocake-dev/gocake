package view_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/view"
)

// Ports: View/Helper/FormHelperTest::testPostButton, View/Helper/FormHelperTest::testPostButtonMethodType, View/Helper/FormHelperTest::testPostButtonFormOptions, View/Helper/FormHelperTest::testPostButtonNestedData
// postButton is a form with one submit button: an action that changes data
// (delete) without the inline onclick of postLink, so pages keep working
// under a strict Content-Security-Policy.
func TestFormPostButton(t *testing.T) {
	got := renderForm(t, `{{(form).PostButton "Hi" "/controller/action"}}`, nil, nil)
	if want := `<form method="post" accept-charset="utf-8" action="/controller/action"><button type="submit">Hi</button></form>`; got != want {
		t.Errorf("plain:\n got %s\nwant %s", got, want)
	}

	got = renderForm(t, `{{(form).PostButton "Send" "/" "data.extra" "value"}}`, nil, nil)
	if !strings.Contains(got, `<input type="hidden" name="extra" value="value"`) {
		t.Errorf("data: %s", got)
	}

	got = renderForm(t, `{{(form).PostButton "Hi" "/controller/action" "method" "patch"}}`, nil, nil)
	if want := `<form method="post" accept-charset="utf-8" action="/controller/action"><div hidden="hidden"><input type="hidden" name="_method" value="PATCH"></div><button type="submit">Hi</button></form>`; got != want {
		t.Errorf("method patch:\n got %s\nwant %s", got, want)
	}

	got = renderForm(t, `{{(form).PostButton "Hi" "/controller/action" "form.class" "inline"}}`, nil, nil)
	if want := `<form method="post" accept-charset="utf-8" class="inline" action="/controller/action"><button type="submit">Hi</button></form>`; got != want {
		t.Errorf("form options:\n got %s\nwant %s", got, want)
	}

	got = renderForm(t, `{{(form).PostButton "Send" "/" "data.one.two.0" "3" "data.one.two.1" "4" "data.one.two.2" "5"}}`, nil, nil)
	for _, want := range []string{
		`<input type="hidden" name="one[two][0]" value="3"`,
		`<input type="hidden" name="one[two][1]" value="4"`,
		`<input type="hidden" name="one[two][2]" value="5"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("nested data: want %s in %s", want, got)
		}
	}
}

// The token and the button's own attributes: the form carries the
// request's CSRF token like every form Create opens, and options that are
// neither form.* nor data.* are the button's, escaped.
func TestFormPostButtonTokenAndButtonOptions(t *testing.T) {
	req := formReq(t, "GET", "/posts", "").WithAttribute(cakehttp.CsrfAttribute, "testKey")
	got := renderForm(t, `{{(form).PostButton "<b>Delete</b>" "/posts/delete/1" "class" "btn btn-danger" "form.url" "/elsewhere"}}`, req, nil)
	want := `<form method="post" accept-charset="utf-8" action="/elsewhere"><div hidden="hidden"><input type="hidden" name="_csrfToken" value="testKey"></div>` +
		`<button type="submit" class="btn btn-danger">&lt;b&gt;Delete&lt;/b&gt;</button></form>`
	if got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	if _, err := renderFormErr(`{{(form).PostButton "Hi" "/" "class"}}`, nil, nil); err == nil {
		t.Error("an odd option list is not an error")
	}
}

// Ports: View/Helper/FormHelperTest::testButtonWithConfirm
// A button that deletes asks first: the question is kept in
// data-confirm-message and CakePHP's default confirmJs template makes it
// the onclick handler.
func TestFormButtonWithConfirm(t *testing.T) {
	got := renderForm(t, `{{(form).Button "Hi" "confirm" "Confirm me!"}}`, nil, nil)
	want := `<button type="submit" data-confirm-message="Confirm me!" onclick="if (confirm(this.dataset.confirmMessage)) { return true; } return false;">Hi</button>`
	if got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	got = renderForm(t, `{{(form).Button "Hi" "confirm" "Confirm \"me\"!"}}`, nil, nil)
	want = `<button type="submit" data-confirm-message="Confirm &#34;me&#34;!" onclick="if (confirm(this.dataset.confirmMessage)) { return true; } return false;">Hi</button>`
	if got != want {
		t.Errorf("quoted:\n got %s\nwant %s", got, want)
	}
}

// The bootstrap set writes no inline handler, so a page works under a
// Content-Security-Policy without 'unsafe-inline'; the question stays in
// data-confirm-message for ConfirmScript. A postButton passes "confirm"
// to its button, and a postLink keeps only the handler that submits.
func TestBootstrapConfirmHasNoInlineHandler(t *testing.T) {
	got := renderWithSet(t, view.TemplateSetBootstrap, `{{(form).PostButton "Delete" "/posts/delete/1" "confirm" "Are you sure?"}}`, nil)
	want := `<form method="post" accept-charset="utf-8" action="/posts/delete/1"><button type="submit" class="btn btn-primary" data-confirm-message="Are you sure?">Delete</button></form>`
	if got != want {
		t.Errorf("postButton:\n got %s\nwant %s", got, want)
	}
	got = renderWithSet(t, view.TemplateSetBootstrap, `{{(form).PostLink "Delete" "/posts/delete/1" "confirm" "Are you sure?"}}`, nil)
	if !regexp.MustCompile(`<a href="#" data-confirm-message="Are you sure\?" onclick="document\.post_\w+\.requestSubmit\(\); event\.returnValue = false; return false;">Delete</a>$`).MatchString(got) {
		t.Errorf("postLink: %s", got)
	}
	got = renderWithSet(t, view.TemplateSetDefault, `{{(form).PostButton "Delete" "/posts/delete/1" "confirm" "Sure?"}}`, nil)
	if !strings.Contains(got, `data-confirm-message="Sure?" onclick="if (confirm(this.dataset.confirmMessage)) { return true; } return false;"`) {
		t.Errorf("default set postButton: %s", got)
	}
}
