package view_test

import (
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/view"
)

// Ports: View/Helper/FormHelperTest::testCreateTypeOptions
// Every type but post needs a hidden _method, because a browser can only
// send GET and POST; the routing reads _method to reach the edit, patch
// or delete action.
func TestFormCreateTypeOptions(t *testing.T) {
	req := formReq(t, "GET", "/articles/add", "")
	for _, c := range []struct{ kind, override string }{
		{"post", ""}, {"put", "PUT"}, {"patch", "PATCH"}, {"delete", "DELETE"},
	} {
		got := renderForm(t, `{{(form).Create nil "type" .kind}}`, req, map[string]any{"kind": c.kind})
		want := `<form method="post" accept-charset="utf-8" action="/articles/add">`
		if c.override != "" {
			want += `<div hidden="hidden"><input type="hidden" name="_method" value="` + c.override + `"></div>`
		}
		if got != want {
			t.Errorf("type %s:\ngot  %s\nwant %s", c.kind, got, want)
		}
	}
}

// Ports: View/Helper/FormHelperTest::testCreateFile, View/Helper/FormHelperTest::testCreateExplicitMethodEnctype, View/Helper/FormHelperTest::testCreateWithAcceptCharset
// A file form is multipart and still posts as the entity's form would:
// an edit form with an upload must reach the PUT action, so it carries
// _method PUT. The method option is an alias of type, so a form asked for
// with method get is a single GET form without a CSRF token.
func TestFormCreateFileAndMethod(t *testing.T) {
	req := formReq(t, "GET", "/articles/add", "")
	cases := []struct {
		src  string
		vars map[string]any
		want string
	}{
		{`{{(form).Create nil "type" "file"}}`, nil,
			`<form enctype="multipart/form-data" method="post" accept-charset="utf-8" action="/articles/add">` +
				`<div hidden="hidden"><input type="hidden" name="_method" value="POST"></div>`},
		{`{{(form).Create .a "type" "file"}}`, map[string]any{"a": &formArticle{ID: 3}},
			`<form enctype="multipart/form-data" method="post" accept-charset="utf-8" action="/articles/add">` +
				`<div hidden="hidden"><input type="hidden" name="_method" value="PUT"></div>`},
		{`{{(form).Create nil "type" "get" "method" "put" "enctype" "multipart/form-data"}}`, nil,
			`<form method="post" enctype="multipart/form-data" accept-charset="utf-8" action="/articles/add">` +
				`<div hidden="hidden"><input type="hidden" name="_method" value="PUT"></div>`},
		{`{{(form).Create nil "type" "file" "enctype" "Text/Plain"}}`, nil,
			`<form enctype="text/plain" method="post" accept-charset="utf-8" action="/articles/add">` +
				`<div hidden="hidden"><input type="hidden" name="_method" value="POST"></div>`},
		{`{{(form).Create .a "type" "post" "url" "/Articles" "encoding" "iso-8859-1"}}`, map[string]any{"a": &formArticle{ID: 3}},
			`<form method="post" accept-charset="iso-8859-1" action="/Articles">`},
		{`{{(form).Create nil "encoding" ""}}`, nil, `<form method="post" action="/articles/add">`},
	}
	for _, c := range cases {
		if got := renderForm(t, c.src, req, c.vars); got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.src, got, c.want)
		}
	}

	view.RegisterTemplateSet("test-hidden-class", view.TemplateSet{Form: map[string]string{"hiddenClass": "hidden"}})
	got := renderWithSet(t, "test-hidden-class", `{{(form).Create nil "type" "file" "url" "/articles/add"}}`, nil)
	want := `<form enctype="multipart/form-data" method="post" accept-charset="utf-8" action="/articles/add">` +
		`<div class="hidden"><input type="hidden" name="_method" value="POST"></div>`
	if got != want {
		t.Errorf("hiddenClass:\ngot  %s\nwant %s", got, want)
	}

	csrf := req.WithAttribute(cakehttp.CsrfAttribute, "testKey")
	got = renderForm(t, `{{(form).Create nil "type" "post" "method" "get"}}`, csrf, nil)
	if want := `<form method="get" accept-charset="utf-8" action="/articles/add">`; got != want {
		t.Errorf("method get:\ngot  %s\nwant %s", got, want)
	}
	if strings.Count(got, "method=") != 1 || strings.Contains(got, "_csrfToken") {
		t.Errorf("method get writes one method and no token: %s", got)
	}
}

// A control's type is guessed from its options before its name, as
// _inputType does: rows or cols make a textarea, checked a checkbox and
// options a select, so a template asking for a five-row body gets a
// textarea, not an input with a rows attribute. A foreign key is a select
// even before the view sets its options, and only the entity's primary key
// is hidden.
func TestFormControlInputType(t *testing.T) {
	vars := map[string]any{"a": &formArticle{ID: 3}, "opts": []string{"x", "y"}}
	cases := []struct{ src, want string }{
		{`{{(form).Control "body" "rows" "5"}}`,
			`<div class="input textarea"><label for="body">Body</label><textarea name="body" id="body" rows="5"></textarea></div>`},
		{`{{(form).Control "body" "cols" "40"}}`,
			`<div class="input textarea"><label for="body">Body</label><textarea name="body" id="body" cols="40"></textarea></div>`},
		{`{{(form).Control "email" "rows" "5"}}`,
			`<div class="input email"><label for="email">Email</label><input type="email" name="email" id="email" rows="5"></div>`},
		{`{{(form).Control "active" "checked" "checked"}}`,
			`<div class="input checkbox"><input type="hidden" name="active" value="0"><label for="active"><input type="checkbox" name="active" value="1" id="active" checked="checked">Active</label></div>`},
		{`{{(form).Control "password" "checked" "checked"}}`,
			`<div class="input checkbox"><input type="hidden" name="password" value="0"><label for="password"><input type="checkbox" name="password" value="1" id="password" checked="checked">Password</label></div>`},
		{`{{(form).Control "email" "options" .opts}}`,
			`<div class="input select"><label for="email">Email</label><select name="email" id="email"><option value="0">x</option><option value="1">y</option></select></div>`},
		{`{{(form).Control "author_id" "rows" "5"}}`,
			`<div class="input select"><label for="author-id">Author</label><select name="author_id" id="author-id" rows="5"></select></div>`},
		{`{{(form).Create .a}}{{(form).Control "id"}}{{(form).Control "author.id" "value" ""}}{{(form).End}}`,
			`<input type="hidden" name="id" id="id" value="3"><input type="hidden" name="author[id]" id="author-id" value="">`},
		{`{{(form).Control "id"}}`,
			`<div class="input text"><label for="id">Id</label><input type="text" name="id" id="id"></div>`},
	}
	for _, c := range cases {
		got := renderForm(t, c.src, nil, vars)
		if i := strings.Index(got, "</div>"); strings.HasPrefix(got, "<form") && i >= 0 {
			got = got[i+len("</div>"):]
		}
		got = strings.TrimSuffix(got, "</form>")
		if got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.src, got, c.want)
		}
	}
}

func TestDateAndTimeInputFormatting(t *testing.T) {
	when := time.Date(2027, 1, 20, 14, 35, 0, 0, time.UTC)
	cal := database.NewDate(2027, time.January, 20)
	tod := database.NewTimeOfDay(9, 15, 30, 0)
	entity := struct {
		ExpectedClose *time.Time          `orm:"expected_close"`
		CalendarDate  *database.Date      `orm:"calendar_date"`
		ZeroDate      time.Time           `orm:"zero_date"`
		ScheduledAt   *time.Time          `orm:"scheduled_at"`
		OpensAt       *database.TimeOfDay `orm:"opens_at"`
	}{
		ExpectedClose: &when,
		CalendarDate:  &cal,
		ScheduledAt:   &when,
		OpensAt:       &tod,
	}

	req := formReq(t, "GET", "/deals/edit/1", "")
	got := renderForm(t,
		`{{(form).Create .e}}{{(form).Control "expected_close" "type" "date"}}{{(form).Control "calendar_date" "type" "date"}}{{(form).Control "zero_date" "type" "date"}}{{(form).Control "scheduled_at" "type" "datetime-local"}}{{(form).Control "opens_at" "type" "time"}}{{(form).End}}`,
		req, map[string]any{"e": &entity},
	)
	for _, want := range []string{
		`<input type="date" name="expected_close" id="expected-close" value="2027-01-20">`,
		`<input type="date" name="calendar_date" id="calendar-date" value="2027-01-20">`,
		`<input type="date" name="zero_date" id="zero-date" value="">`,
		`<input type="datetime-local" name="scheduled_at" id="scheduled-at" value="2027-01-20T14:35:00">`,
		`<input type="time" name="opens_at" id="opens-at" value="09:15:30">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("form lacks %s:\n%s", want, got)
		}
	}

	// Raw request data stays verbatim on validation redisplay.
	badReq := formReq(t, "POST", "/deals/edit/1", "expected_close=not-a-date")
	gotBad := renderForm(t, `{{(form).Create .e}}{{(form).Control "expected_close" "type" "date"}}{{(form).End}}`, badReq, map[string]any{"e": &entity})
	if !strings.Contains(gotBad, `value="not-a-date"`) {
		t.Errorf("invalid request value not preserved:\n%s", gotBad)
	}
}

func TestFormControlDeduplicatesAttributes(t *testing.T) {
	req := formReq(t, "GET", "/deals/edit/1", "")
	got := renderForm(t, `{{(form).Create nil}}{{(form).Control "value" "type" "number" "step" "any" "step" "0.01" "min" "0" "required" true "required" false}}{{(form).End}}`, req, nil)
	if strings.Count(got, `step=`) != 1 || !strings.Contains(got, `step="0.01"`) {
		t.Errorf("expected single step=\"0.01\"; got:\n%s", got)
	}
	if strings.Contains(got, `required`) {
		t.Errorf("required=false should omit required attribute; got:\n%s", got)
	}
}
