package view_test

import (
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

type errUser struct {
	orm.Entity
	ID       int
	Username string
	Name     string
}

type errComment struct {
	orm.Entity
	Comment string
}

// Post is the root of the error tests; its root name is "Posts".
type Post struct {
	orm.Entity
	ID       int
	Title    string
	Name     string
	User     *errUser
	Comments []*errComment
}

var errorMessage = regexp.MustCompile(`<div class="error-message" id="[^"]*">(.*?)</div>`)

// formErrors returns whether the form for entity reports an error on
// field (IsFieldError) and the message Error writes for it.
func formErrors(t *testing.T, entity any, field string) (bool, string) {
	t.Helper()
	got := renderForm(t, `{{(form).Create .e}}{{(form).IsFieldError .f}}|{{(form).Error .f}}`, nil, map[string]any{"e": entity, "f": field})
	i := strings.LastIndex(got, "|")
	j := strings.LastIndexAny(got[:i], ">")
	if j < 0 {
		t.Fatalf("%s: no form in %s", field, got)
	}
	after := got[j+1:]
	has, rest, _ := strings.Cut(after, "|")
	msg := ""
	if m := errorMessage.FindStringSubmatch(rest); m != nil {
		msg = html.UnescapeString(m[1])
	}
	return has == "true", msg
}

func checkErrors(t *testing.T, entity any, want map[string]string) {
	t.Helper()
	for field, w := range want {
		has, msg := formErrors(t, entity, field)
		if has != (w != "") || msg != w {
			t.Errorf("%s: IsFieldError %v, Error %q; want %q", field, has, msg, w)
		}
	}
}

func fieldErr(msg string) validation.FieldErrors {
	return validation.FieldErrors{{Rule: "r", Message: msg}}
}

// Ports: View/Form/EntityContextTest::testHasError, View/Form/EntityContextTest::testHasErrorAssociated, View/Form/EntityContextTest::testError
// A form marks the fields that failed validation, the root entity's and an
// associated entity's alike, so that a reader sees which control to fix.
func TestEntityContextError(t *testing.T) {
	row := &Post{Title: "My title", User: &errUser{Username: "Mark"}}
	row.SetFieldErrors("title", nil, false)
	row.SetFieldErrors("body", fieldErr("Gotta have one"), false)
	row.SetFieldErrors("user_id", fieldErr("Required field"), false)
	row.User.SetFieldErrors("username", fieldErr("Required"), false)
	checkErrors(t, row, map[string]string{
		"title": "", "nope": "", "body": "Gotta have one", "user_id": "Required field",
		"user.username": "Required", "Posts.user.username": "Required",
		"user.nope": "", "no.nope": "",
	})
}

// Ports: View/Form/EntityContextTest::testErrorAssociatedHasMany
// Each row of a has-many association reports its own errors: the first
// comment's error is not shown under the second comment's control.
func TestEntityContextErrorAssociatedHasMany(t *testing.T) {
	row := &Post{Title: "My title", Comments: []*errComment{{Comment: ""}, {Comment: "Second comment"}}}
	row.Comments[0].SetFieldErrors("comment", fieldErr("Is required"), false)
	row.Comments[0].SetFieldErrors("article_id", fieldErr("Is required"), false)
	checkErrors(t, row, map[string]string{
		"title": "", "comments.0.user_id": "", "comments.0": "",
		"comments.0.comment": "Is required", "comments.0.article_id": "Is required",
		"comments.1": "", "comments.1.comment": "", "comments.1.article_id": "",
	})
}

// A nested field's errors are the nested entity's, never the root's for
// the same last segment: REV-55 found author.name showing the article's
// "name" error, which points the reader at the wrong control.
func TestFormNestedFieldErrorsReadTheNestedEntity(t *testing.T) {
	row := &Post{Name: "x", User: &errUser{}}
	row.SetFieldErrors("name", fieldErr("Root name"), false)
	checkErrors(t, row, map[string]string{"user.name": "", "name": "Root name"})

	row = &Post{User: &errUser{}}
	row.User.SetFieldErrors("name", fieldErr("User name"), false)
	checkErrors(t, row, map[string]string{"user.name": "User name", "name": ""})
}
