package view_test

import (
	"context"
	"html/template"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

// formArticle is an entity for form contexts.
type formArticle struct {
	ID    int
	Title string
	Body  string
}

// renderForm renders src as a template for req, with vars.
func renderForm(t *testing.T, src string, req *cakehttp.ServerRequest, vars map[string]any) string {
	t.Helper()
	set := view.NewTemplates(fstest.MapFS{"Forms/f.html": {Data: []byte(src)}}, false)
	out, err := view.NewBuilder().SetTemplatePath("Forms").SetTemplate("f").DisableAutoLayout().
		SetVars(vars, false).Build(set, req).Render(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func formReq(t *testing.T, method, target, body string) *cakehttp.ServerRequest {
	t.Helper()
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// Ports: View/Helper/FormHelperTest::testCreateWithSecurity
// Every POST form carries the request's CSRF token, so forms pass the CSRF
// middleware without the template doing anything.
func TestFormCreateWithSecurity(t *testing.T) {
	req := formReq(t, "GET", "/articles/add", "").WithAttribute(cakehttp.CsrfAttribute, "testKey")
	got := renderForm(t, `{{(form).Create .article "url" "/articles/publish"}}`, req, map[string]any{"article": &formArticle{}})
	want := `<form method="post" accept-charset="utf-8" action="/articles/publish"><div hidden="hidden"><input type="hidden" name="_csrfToken" value="testKey"></div>`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	got = renderForm(t, `{{(form).Create .article "url" "/articles/publish" "id" "MyForm"}}`, req, map[string]any{"article": &formArticle{}})
	if !strings.HasPrefix(got, `<form method="post" accept-charset="utf-8" id="MyForm" action="/articles/publish">`) {
		t.Errorf("got %s", got)
	}
}

// Ports: View/Helper/FormHelperTest::testCreateEndGetNoSecurity, View/Helper/FormHelperTest::testCreateGet
// A GET form must not leak the token into URLs.
func TestFormCreateGetNoSecurity(t *testing.T) {
	req := formReq(t, "GET", "/", "").WithAttribute(cakehttp.CsrfAttribute, "testKey")
	got := renderForm(t, `{{(form).Create nil "type" "get" "url" "/contacts/add"}}{{(form).End}}`, req, nil)
	if want := `<form method="get" accept-charset="utf-8" action="/contacts/add"></form>`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Ports: View/Helper/FormHelperTest::testCreateAutoUrl, View/Helper/FormHelperTest::testCreateUpdateForm
// Without a url a form posts back to the page it is on, query included;
// an existing entity makes an edit form with _method PUT.
func TestFormCreateAutoURL(t *testing.T) {
	req := formReq(t, "GET", "/users/login?redirect=%2Farticles%2Fadd&x=1", "")
	got := renderForm(t, `{{(form).Create nil}}`, req, nil)
	if want := `<form method="post" accept-charset="utf-8" action="/users/login?redirect=%2Farticles%2Fadd&amp;x=1">`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	got = renderForm(t, `{{(form).Create .a}}`, formReq(t, "GET", "/articles/edit/1", ""), map[string]any{"a": formArticle{ID: 1}})
	if want := `<form method="post" accept-charset="utf-8" action="/articles/edit/1"><div hidden="hidden"><input type="hidden" name="_method" value="PUT"></div>`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Ports: View/Helper/FormHelperTest::testFormEnd
func TestFormEnd(t *testing.T) {
	if got := renderForm(t, `{{(form).End}}`, nil, nil); got != "</form>" {
		t.Errorf("got %s", got)
	}
}

// Ports: View/Helper/FormHelperTest::testButton
// Button titles are escaped, so a label cannot inject markup.
func TestFormButton(t *testing.T) {
	for src, want := range map[string]string{
		`{{(form).Button "Hi"}}`:                                        `<button type="submit">Hi</button>`,
		`{{(form).Button "<Clear Form>" "type" "reset"}}`:               `<button type="reset">&lt;Clear Form&gt;</button>`,
		`{{(form).Button "Clear" "type" "reset" "id" "clearForm"}}`:     `<button type="reset" id="clearForm">Clear</button>`,
		`{{(form).Button "Upload" "onClick" "x('#a');return false;'"}}`: `<button type="submit" onClick="x(&#39;#a&#39;);return false;&#39;">Upload</button>`,
	} {
		if got := renderForm(t, src, nil, nil); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", src, got, want)
		}
	}
}

// Ports: View/Helper/FormHelperTest::testSubmitButton
func TestFormSubmit(t *testing.T) {
	for caption, want := range map[string]string{
		"":            `<div class="submit"><input type="submit" value=""></div>`,
		"Test Submit": `<div class="submit"><input type="submit" value="Test Submit"></div>`,
		"Next >":      `<div class="submit"><input type="submit" value="Next &gt;"></div>`,
	} {
		f := &view.FormHelper{}
		if got := f.Submit(caption); got != template.HTML(want) {
			t.Errorf("Submit(%q) = %s", caption, got)
		}
	}
}

// Ports: View/Helper/FormHelperTest::testControlCustomization, View/Helper/FormHelperTest::testFormMagicControlLabel, View/Helper/FormHelperTest::testTextBoxDataAndError
// Controls guess their type from the name, label themselves, and show the
// submitted value (escaped) before the entity's, so a failed form keeps
// what the visitor typed; a password is never filled (specs/view.md).
func TestFormControl(t *testing.T) {
	req := formReq(t, "POST", "/users/add", "email=a%22%3Cb%40example.com&password=secret")
	got := renderForm(t, `{{(form).Create .u}}{{(form).Control "email"}}{{(form).Control "password"}}{{(form).Control "title"}}{{(form).Control "Contact.user_id" "label" "Owner"}}{{(form).End}}`,
		req, map[string]any{"u": &formArticle{Title: "From <entity>"}})
	for _, want := range []string{
		`<div class="input email"><label for="email">Email</label><input type="email" name="email" id="email" value="a&#34;&lt;b@example.com"></div>`,
		`<div class="input password"><label for="password">Password</label><input type="password" name="password" id="password"></div>`,
		`<div class="input text"><label for="title">Title</label><input type="text" name="title" id="title" value="From &lt;entity&gt;"></div>`,
		`<div class="input select"><label for="contact-user-id">Owner</label><select name="Contact[user_id]" id="contact-user-id"></select></div>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s\nin %s", want, got)
		}
	}
	// Without an entity (NullContext) no field is the primary key, and a
	// field named rows is a text input: rows and cols are options.
	got = renderForm(t, `{{(form).Control "author_id"}}{{(form).Control "id"}}{{(form).Control "rows"}}`, nil, nil)
	for _, want := range []string{
		`<div class="input select"><label for="author-id">Author</label><select name="author_id" id="author-id"></select></div>`,
		`<div class="input text"><label for="id">Id</label><input type="text" name="id" id="id"></div>`,
		`<div class="input text"><label for="rows">Rows</label><input type="text" name="rows" id="rows"></div>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s\nin %s", want, got)
		}
	}
}

// Odd option lists are template errors, not panics.
func TestFormOddOptions(t *testing.T) {
	set := view.NewTemplates(fstest.MapFS{"Forms/f.html": {Data: []byte(`{{(form).Control "a" "type"}}`)}}, false)
	if _, err := view.NewBuilder().SetTemplatePath("Forms").SetTemplate("f").DisableAutoLayout().Build(set, nil).Render(context.Background()); err == nil {
		t.Error("want an error")
	}
}

// invalidArticle is an entity that carries validation errors.
type invalidArticle struct {
	orm.Entity
	ID    int
	Title string
	Body  string
}

// A control whose field has validation errors shows them next to the
// input, marks the input for styles and assistive technology, and
// escapes the messages, so a form tells the user what to fix.
func TestFormControlShowsErrors(t *testing.T) {
	a := &invalidArticle{Title: "x"}
	a.SetFieldErrors("title", validation.FieldErrors{{Rule: "minLength", Message: "Too <short>"}}, false)
	a.SetFieldErrors("body", validation.FieldErrors{{Rule: "notBlank", Message: "Cannot be empty"}, {Rule: "email", Message: "No good!"}}, false)
	src := `{{(form).Create .article "url" "/a"}}{{(form).Control "title"}}|{{(form).Control "body" "class" "wide"}}|{{(form).Error "id"}}|{{(form).IsFieldError "title"}}`
	got := renderForm(t, src, nil, map[string]any{"article": a})
	got = got[strings.Index(got, ">")+1:] // after <form ...>
	want := `<div class="input text error"><label for="title">Title</label>` +
		`<input type="text" name="title" id="title" class="form-error" aria-invalid="true" aria-describedby="title-error" value="x">` +
		`<div class="error-message" id="title-error">Too &lt;short&gt;</div></div>|` +
		`<div class="input text error"><label for="body">Body</label>` +
		`<input type="text" name="body" id="body" class="wide form-error" aria-invalid="true" aria-describedby="body-error" value="">` +
		`<div class="error-message" id="body-error"><ul><li>Cannot be empty</li><li>No good!</li></ul></div></div>||true`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Ports: View/Helper/FormHelperTest::testPostLink, View/Helper/FormHelperTest::testPostLinkWithConfirm
// A link cannot POST, so postLink pairs a hidden form (with the method to
// fake and the CSRF token) with a link that submits it; that is how a page
// offers "delete" without a GET that changes data.
func TestFormPostLink(t *testing.T) {
	req := formReq(t, "GET", "/posts", "").WithAttribute(cakehttp.CsrfAttribute, "testKey")
	re := regexp.MustCompile(`^<form name="(post_\w+)" method="post" hidden="hidden" action="/posts/delete/1">` +
		`<input type="hidden" name="_method" value="POST"><input type="hidden" name="_csrfToken" value="testKey"></form>` +
		`<a href="#" onclick="document\.(post_\w+)\.requestSubmit\(\); event\.returnValue = false; return false;">Delete</a>$`)
	got := renderForm(t, `{{(form).PostLink "Delete" "/posts/delete/1"}}`, req, nil)
	m := re.FindStringSubmatch(got)
	if m == nil || m[1] != m[2] {
		t.Errorf("got %s", got)
	}
	if again := renderForm(t, `{{(form).PostLink "Delete" "/posts/delete/1"}}`, req, nil); strings.Contains(again, m[1]) {
		t.Errorf("two links share the form name %s", m[1])
	}

	got = renderForm(t, `{{(form).PostLink "Delete" "/posts/delete/1" "method" "delete"}}`, nil, nil)
	if !strings.Contains(got, `<input type="hidden" name="_method" value="DELETE"></form>`) {
		t.Errorf("method delete: %s", got)
	}

	got = renderForm(t, `{{(form).PostLink "Delete" "/posts/delete/1" "target" "_blank" "class" "btn btn-danger"}}`, nil, nil)
	if !regexp.MustCompile(`^<form name="post_\w+" method="post" hidden="hidden" target="_blank" action="/posts/delete/1">.*<a href="#" class="btn btn-danger" onclick="[^"]+">Delete</a>$`).MatchString(got) {
		t.Errorf("target and class: %s", got)
	}

	got = renderForm(t, `{{(form).PostLink "Delete" "/posts/delete/1" "confirm" "Confirm?"}}`, nil, nil)
	if !regexp.MustCompile(`<a href="#" data-confirm-message="Confirm\?" onclick="if \(confirm\(this\.dataset\.confirmMessage\)\) \{ document\.post_\w+\.requestSubmit\(\); \} event\.returnValue = false; return false;">Delete</a>$`).MatchString(got) {
		t.Errorf("confirm: %s", got)
	}
	got = renderForm(t, `{{(form).PostLink "<b>Delete</b>" "/posts/delete/1" "confirm" "'Confirm'\nthis \"deletion\"?"}}`, nil, nil)
	if !strings.Contains(got, `data-confirm-message="&#39;Confirm&#39;`+"\n"+`this &#34;deletion&#34;?"`) || !strings.HasSuffix(got, ">&lt;b&gt;Delete&lt;/b&gt;</a>") {
		t.Errorf("escaping: %s", got)
	}
}
