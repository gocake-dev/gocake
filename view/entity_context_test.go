package view_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/view"
)

var valueAttr = regexp.MustCompile(`<input type="text" name="[^"]*" id="[^"]*"(?: value="([^"]*)")?`)

// contextVal renders a text control for field in a form for entity and
// returns its value attribute; ok is false when the control has none.
func contextVal(t *testing.T, entity any, field string) (string, bool) {
	t.Helper()
	got := renderForm(t, `{{(form).Create .e}}{{(form).Control .f "type" "text"}}`, nil, map[string]any{"e": entity, "f": field})
	m := valueAttr.FindStringSubmatch(got)
	if m == nil {
		t.Fatalf("%s: no text input in %s", field, got)
	}
	return m[1], strings.Contains(m[0], ` value="`)
}

func checkVals(t *testing.T, entity any, want map[string]string) {
	t.Helper()
	for field, w := range want {
		got, ok := contextVal(t, entity, field)
		switch {
		case w == "" && ok:
			t.Errorf("%s: value %q, want none", field, got)
		case w != "" && got != w:
			t.Errorf("%s: value %q (%v), want %q", field, got, ok, w)
		}
	}
}

type ecUser struct {
	ID       int
	Username string
	Fname    string
	Articles []*Article
	Sections []ecSection
}

type ecSection struct {
	ID    int
	Title string
}

type ecComment struct{ Comment string }

type ecProfile struct{ ID int }

// Article is named as CakePHP's test entity, so that its root name is
// "Articles".
type Article struct {
	ID       int
	Title    string
	Body     string
	User     *ecUser
	Profile  *ecProfile
	Comments []ecComment
}

// Ports: View/Form/EntityContextTest::testValBasic, View/Form/EntityContextTest::testValMissingAssociation
// A form fills its controls from the entity's own columns; a field of an
// association that is not loaded has no value rather than the root
// entity's column of the same name.
func TestEntityContextValBasic(t *testing.T) {
	row := &Article{ID: 1, Title: "Test entity", Body: "Something new"}
	checkVals(t, row, map[string]string{
		"title": "Test entity", "body": "Something new", "nope": "",
		"id": "1", "profile.id": "",
	})
}

// Ports: View/Form/EntityContextTest::testValAssociated, View/Form/EntityContextTest::testValAssociatedHasMany
// Nested fields read the nested entity: editing an article together with
// its author or its comments shows their values, not the article's.
func TestEntityContextValAssociated(t *testing.T) {
	row := &Article{
		ID:    3,
		Title: "First post",
		User: &ecUser{ID: 7, Username: "mark", Fname: "Mark", Articles: []*Article{
			{Title: "First post"}, {Title: "Second post"},
		}},
		Comments: []ecComment{{Comment: "Test comment"}, {Comment: "Second comment"}},
	}
	checkVals(t, row, map[string]string{
		"user.fname":                  "Mark",
		"user.id":                     "7",
		"comments.0.comment":          "Test comment",
		"comments.1.comment":          "Second comment",
		"comments.0.nope":             "",
		"comments.0.nope.no_way":      "",
		"comments.5.comment":          "",
		"user.articles.0.title":       "First post",
		"user.articles.1.title":       "Second post",
		"Articles.user.fname":         "Mark",
		"Articles.comments.1.comment": "Second comment",
	})
}

// Ports: View/Form/EntityContextTest::testValOnCollections, View/Form/EntityContextTest::testValOnCollectionsWithRootName
// A form over a list of entities (editing several rows at once) reads each
// row by its index, with or without the table's name in front.
func TestEntityContextValOnCollections(t *testing.T) {
	rows := []*Article{
		{ID: 1, Title: "First post", User: &ecUser{Username: "mark"}},
		{ID: 2, Title: "Second post", User: &ecUser{Username: "jose"}},
	}
	checkVals(t, rows, map[string]string{
		"0.title": "First post", "0.user.username": "mark",
		"1.title": "Second post", "1.user.username": "jose",
		"nope": "", "99.title": "",
		"Articles.0.title": "First post", "Articles.0.user.username": "mark",
		"Articles.1.title": "Second post", "Articles.1.user.username": "jose",
		"Articles.99.title": "",
	})
}

// Ports: View/Form/EntityContextTest::testValAssociatedDefaultIds
// A nested "_ids" select is selected from the nested association's ids.
func TestEntityContextValAssociatedDefaultIds(t *testing.T) {
	row := &Article{Title: "First post", User: &ecUser{Username: "mark", Sections: []ecSection{
		{ID: 1, Title: "PHP"}, {ID: 2, Title: "Javascript"}, {ID: 3, Title: "Go"},
	}}}
	opts := []view.Option{{Value: "1", Text: "PHP"}, {Value: "2", Text: "Javascript"}, {Value: "4", Text: "Ruby"}}
	row.User.Sections = row.User.Sections[:2]
	got := renderForm(t, `{{(form).Create .e}}{{(form).Select "user.sections._ids" .opts "multiple" "true"}}`, nil, map[string]any{"e": row, "opts": opts})
	for _, want := range []string{`<option value="1" selected="selected">PHP</option>`, `<option value="2" selected="selected">Javascript</option>`, `<option value="4">Ruby</option>`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
}

// The control of a nested primary key is hidden and carries the nested
// entity's id, never the root's: REV-54 found "author.id" writing the
// article's id, which would re-point the association on save.
func TestFormControlNestedPrimaryKeyValue(t *testing.T) {
	row := &Article{ID: 3, User: &ecUser{ID: 9}}
	got := renderForm(t, `{{(form).Create .e}}{{(form).Control "user.id"}}`, nil, map[string]any{"e": row})
	if !strings.Contains(got, `<input type="hidden" name="user[id]" id="user-id" value="9">`) {
		t.Errorf("got %s", got)
	}
}
