package marshaltest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// MarArticle is MarshallerTest's open article: every field accessible.
type MarArticle struct {
	orm.Entity
	ID          int
	Title       string
	Body        *string
	AuthorID    *int
	NotInSchema *bool `orm:"not_in_schema"`
	User        *MarUser
	Comments    []MarComment
}

// MarUser is the article's author.
type MarUser struct {
	orm.Entity
	ID       int
	Username string
	Thing    string
}

// MarProtected opens only title and body, as MarshallerTest's
// ProtectedArticle does.
type MarProtected struct {
	orm.Entity
	ID          int
	Title       string
	Body        *string
	AuthorID    *int
	NotInSchema *bool `orm:"not_in_schema"`
}

func (MarProtected) Accessible() map[string]bool {
	return map[string]bool{"title": true, "body": true}
}

// MarComment is a comment with a creation time, for the cases that
// marshal date-time data and read the table.
type MarComment struct {
	orm.Entity
	ID        int
	ArticleID *int
	UserID    *int
	Comment   string
	Published string
	Created   time.Time
	Article   *MarArticle
	User      *MarUser
}

func strp(s string) *string { return &s }

// marArticles is MarshallerTest's articles table without a database:
// Users is a belongsTo on author_id.
func marArticles() (*orm.Table[MarArticle], *orm.Table[MarUser]) {
	articles := orm.NewTable[MarArticle](orm.TableConfig{Alias: "Articles"})
	users := orm.NewTable[MarUser](orm.TableConfig{Alias: "Users"})
	orm.AddBelongsTo(articles, "Users", users, orm.BelongsToConfig{ForeignKey: []string{"author_id"}})
	return articles, users
}

// Ports: ORM/MarshallerTest::testOneSimple
// NewEntity sets every field the data names and marks the entity dirty
// and new. (CakePHP also records the source alias on the entity; a Go
// entity's table is its type, see EntityTest::testGetAndSetSource.)
func TestMarshalOneSimple(t *testing.T) {
	articles, _ := marArticles()
	a, err := articles.NewEntity(t.Context(), map[string]any{"title": "My title", "body": "My content", "author_id": 1, "not_in_schema": true})
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "My title" || a.Body == nil || *a.Body != "My content" || a.AuthorID == nil || *a.AuthorID != 1 || a.NotInSchema == nil || !*a.NotInSchema {
		t.Errorf("entity = %+v", *a)
	}
	if len(a.Dirty()) != 4 || !articles.IsNew(a) {
		t.Errorf("dirty %v, new %v: want four dirty fields and new", a.Dirty(), articles.IsNew(a))
	}
}

// MarNumbered has fields whose names are numbers, as a PHP list's keys.
type MarNumbered struct {
	Zero     string `orm:"0"`
	One      int    `orm:"1"`
	Username string
}

// Ports: ORM/MarshallerTest::testOneWithNumericField
// Keys that are numbers are field names like any other.
func TestMarshalOneNumericField(t *testing.T) {
	table := orm.NewTable[MarNumbered](orm.TableConfig{Alias: "Articles"})
	e := ormtest.MustNewEntity(t, table, map[string]any{"0": "sample", "username": "test", "password": "secret", "1": 1})
	if e.Zero != "sample" || e.One != 1 || e.Username != "test" {
		t.Errorf("entity = %+v", *e)
	}
}

// Ports: ORM/MarshallerTest::testOneWithFields, ORM/MarshallerTest::testOneWithStrictFields
// Fields limits what a form sets to the fields an action expects; the
// rest of the data is still validated unless StrictFields says only
// those fields count.
func TestMarshalOneWithFields(t *testing.T) {
	articles, _ := marArticles()
	a, err := articles.NewEntity(t.Context(), map[string]any{"title": "My title", "body": "My content", "author_id": nil}, orm.Fields("title", "author_id"))
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "My title" || a.Body != nil || a.AuthorID != nil || !a.IsDirty("author_id") || a.IsDirty("body") {
		t.Errorf("entity = %+v, dirty %v", *a, a.Dirty())
	}

	articles.SetValidator(orm.DefaultValidator, validation.NewValidator().RequirePresence("title").NotEmptyString("title"))
	data := map[string]any{"title": "", "body": "My content", "author_id": "invalid"}
	a, err = articles.NewEntity(t.Context(), data, orm.Fields("body"))
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "" || a.Body == nil || *a.Body != "My content" || a.AuthorID != nil || !a.HasErrors() {
		t.Errorf("without StrictFields: %+v, errors %v (want body only, and title's error)", *a, a.Errors())
	}
	a, err = articles.NewEntity(t.Context(), data, orm.Fields("body"), orm.StrictFields())
	if err != nil {
		t.Fatal(err)
	}
	if a.Body == nil || *a.Body != "My content" || a.HasErrors() {
		t.Errorf("with StrictFields: %+v, errors %v (want body and no errors)", *a, a.Errors())
	}
}

// Ports: ORM/MarshallerTest::testOneAccessibleFieldsOption
// An action can open or close fields for one marshalling without
// changing the entity type: an admin form sets the author, another
// closes the body.
func TestMarshalOneAccessibleFieldsOption(t *testing.T) {
	table := orm.NewTable[MarProtected](orm.TableConfig{Alias: "Articles"})
	data := map[string]any{"title": "My title", "body": "My content", "author_id": 1, "not_in_schema": true}
	a, err := table.NewEntity(t.Context(), data, orm.AccessibleFields(map[string]bool{"body": false}))
	if err != nil || a.Body != nil || a.Title != "My title" {
		t.Fatalf("body closed: %+v, %v", a, err)
	}
	a, err = table.NewEntity(t.Context(), data, orm.AccessibleFields(map[string]bool{"author_id": true}))
	if err != nil || a.AuthorID == nil || *a.AuthorID != 1 || a.NotInSchema != nil {
		t.Fatalf("author_id opened: %+v, %v", a, err)
	}
	a, err = table.NewEntity(t.Context(), data, orm.AccessibleFields(map[string]bool{"*": true}))
	if err != nil || a.AuthorID == nil || *a.AuthorID != 1 || a.NotInSchema == nil || !*a.NotInSchema {
		t.Fatalf("all opened: %+v, %v", a, err)
	}
	if !orm.IsAccessible(a, "author_id") {
		t.Error("the rule should stay on the entity, as Entity::setAccess keeps it")
	}

	// An entity that cannot keep rules has them for this marshalling.
	plain := orm.NewTable[ormtest.ProtectedArticle](orm.TableConfig{Alias: "Articles"})
	p, err := plain.NewEntity(t.Context(), data, orm.AccessibleFields(map[string]bool{"author_id": true, "body": false}))
	if err != nil || p.AuthorID != 1 || p.Body != "" || p.Title != "My title" {
		t.Fatalf("plain entity: %+v, %v", p, err)
	}
}

// Ports: ORM/MarshallerTest::testSkipValidation
// SkipValidation turns validation off for the entity it is given to: at
// the top it leaves the associated entities validated, and given to an
// association it leaves the top validated.
func TestMarshalSkipValidation(t *testing.T) {
	articles, users := marArticles()
	v := validation.NewValidator().RequirePresence("thing")
	articles.SetValidator(orm.DefaultValidator, v)
	users.SetValidator(orm.DefaultValidator, v)
	data := map[string]any{"title": "foo", "body": "bar", "user": map[string]any{"username": "Susan"}}

	a, err := articles.NewEntity(t.Context(), data, orm.SkipValidation(), orm.Associated("Users"))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.FieldErrors("thing")) != 0 || a.User == nil || len(a.User.FieldErrors("thing")) == 0 {
		t.Errorf("top skipped: article errors %v, user %+v", a.Errors(), a.User)
	}
	a, err = articles.NewEntity(t.Context(), data, orm.AssociatedWith("Users", orm.SkipValidation()))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.FieldErrors("thing")) == 0 || a.User == nil || len(a.User.FieldErrors("thing")) != 0 {
		t.Errorf("association skipped: article errors %v, user %+v", a.Errors(), a.User)
	}
}

// Ports: ORM/MarshallerTest::testOneWithAdditionalName
// Data posted under the table's alias (a form's Articles[title]) reads
// as top-level data, where keys at the top level win.
func TestMarshalOneWithAdditionalName(t *testing.T) {
	articles, _ := marArticles()
	a, err := articles.NewEntity(t.Context(), map[string]any{
		"title": "Original Title",
		"Articles": map[string]any{
			"title": "My title", "body": "My content", "author_id": 1, "not_in_schema": true,
			"user": map[string]any{"username": "mark"},
		},
	}, orm.Associated("Users"))
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "Original Title" || a.Body == nil || *a.Body != "My content" || a.User == nil || a.User.Username != "mark" {
		t.Errorf("entity = %+v, user %+v", *a, a.User)
	}
	if !articles.IsNew(a) || len(a.Dirty()) == 0 || orm.HasColumn(a, "Articles") {
		t.Errorf("new %v dirty %v", articles.IsNew(a), a.Dirty())
	}
}

// MarAliasField has a field named like its table's alias.
type MarAliasField struct {
	ID       int
	Articles string `orm:"Articles"`
	Title    string
}

// Ports: ORM/MarshallerTest::testOneWithFieldMatchingTableAlias
// Only an object under the alias is prefixed data; text is a field.
func TestMarshalOneFieldMatchingTableAlias(t *testing.T) {
	table := orm.NewTable[MarAliasField](orm.TableConfig{Alias: "Articles"})
	e := ormtest.MustNewEntity(t, table, map[string]any{"Articles": "a title", "title": "First post", "body": "Content here", "author_id": 1})
	if e.Articles != "a title" || e.Title != "First post" {
		t.Errorf("entity = %+v", *e)
	}
}

// Ports: ORM/MarshallerTest::testEnsurePrimaryKeyBeingReadFromTableForHandlingEmptyStringPrimaryKey
// The empty key NewEntity skips is the table's primary key, whatever its
// name.
func TestMarshalOneEmptyKeyFromTable(t *testing.T) {
	table := orm.NewTable[MarArticle](orm.TableConfig{Alias: "Articles", PrimaryKey: []string{"id"}})
	a := ormtest.MustNewEntity(t, table, map[string]any{"id": ""})
	if a.IsDirty("id") || a.ID != 0 {
		t.Errorf("id dirty %v, id %d", a.IsDirty("id"), a.ID)
	}
}

// Ports: ORM/MarshallerTest::testManySimple, ORM/MarshallerTest::testManyFields, ORM/MarshallerTest::testManyInvalidData
// NewEntities builds one entity per row of a list (a form editing many
// rows), with the same options, and skips what is not a row, such as a
// CSRF token posted beside them.
func TestMarshalMany(t *testing.T) {
	comments := orm.NewTable[MarComment](orm.TableConfig{Alias: "Comments"})
	got, err := comments.NewEntities(t.Context(), []any{
		map[string]any{"comment": "First post", "user_id": 2},
		map[string]any{"comment": "Second post", "user_id": 2},
	})
	if err != nil || len(got) != 2 || got[0].Comment != "First post" || got[1].Comment != "Second post" {
		t.Fatalf("NewEntities = %v, %v", got, err)
	}
	got, err = comments.NewEntities(t.Context(), []any{
		map[string]any{"comment": "First post", "user_id": 2, "published": "Y"},
		map[string]any{"comment": "Second post", "user_id": 2, "published": "Y"},
	}, orm.Fields("comment", "user_id"))
	if err != nil || len(got) != 2 {
		t.Fatalf("with fields: %v, %v", got, err)
	}
	for _, c := range got {
		if c.Published != "" || c.UserID == nil || *c.UserID != 2 {
			t.Errorf("with fields: %+v", *c)
		}
	}
	got, err = comments.NewEntities(t.Context(), []any{
		map[string]any{"id": 2, "comment": "Changed 2", "user_id": 2},
		map[string]any{"id": 1, "comment": "Changed 1", "user_id": 1},
		"abc123",
	})
	if err != nil || len(got) != 2 {
		t.Fatalf("invalid data: %d entities, %v", len(got), err)
	}
}

// storedArticle is an article as read from the database: not new, clean.
func storedArticle(title string, body *string, authorID *int) *MarArticle {
	a := &MarArticle{ID: 1, Title: title, Body: body, AuthorID: authorID}
	a.SetAccess(true, "*")
	a.Clean()
	return a
}

// Ports: ORM/MarshallerTest::testMergeSimple, ORM/MarshallerTest::testMergeWhitelist, ORM/MarshallerTest::testMergeUnchangedNullValue, ORM/MarshallerTest::testMergeDirty
// PatchEntity changes the fields the data names and the access rules
// open, leaves the others, and marks dirty only what changed, so that an
// unchanged form saves nothing.
func TestMarshalMergeSimple(t *testing.T) {
	articles, _ := marArticles()
	a := storedArticle("Foo", strp("My Content"), nil)
	if err := articles.PatchEntity(t.Context(), a, map[string]any{"title": "My title", "author_id": 1, "not_in_schema": true}); err != nil {
		t.Fatal(err)
	}
	if a.Title != "My title" || *a.Body != "My Content" || a.AuthorID == nil || *a.AuthorID != 1 || a.NotInSchema == nil || len(a.Dirty()) == 0 || articles.IsNew(a) {
		t.Errorf("merge: %+v, dirty %v", *a, a.Dirty())
	}

	a = storedArticle("Foo", strp("My Content"), nil)
	a.SetAccess(false, "*")
	a.SetAccess(true, "author_id")
	ormtest.MustPatchEntity(t, articles, a, map[string]any{"title": "My title", "author_id": 1, "not_in_schema": true})
	if a.Title != "Foo" || *a.Body != "My Content" || a.AuthorID == nil || *a.AuthorID != 1 || a.NotInSchema != nil {
		t.Errorf("whitelist: %+v", *a)
	}

	a = storedArticle("Foo", nil, nil)
	ormtest.MustPatchEntity(t, articles, a, map[string]any{"title": "My title", "author_id": 1, "body": nil})
	if a.IsDirty("body") {
		t.Error("an unchanged null should not be dirty")
	}

	a = storedArticle("Foo", nil, ormtest.Intp(1))
	ormtest.MustPatchEntity(t, articles, a, map[string]any{"title": "Foo", "author_id": 1, "not_in_schema": true})
	if a.IsDirty("title") || a.IsDirty("author_id") || !a.IsDirty("not_in_schema") {
		t.Errorf("dirty %v, want only not_in_schema", a.Dirty())
	}
	a = storedArticle("Foo", nil, ormtest.Intp(1))
	ormtest.MustPatchEntity(t, articles, a, map[string]any{"title": "Foo", "author_id": 2})
	if a.Title != "Foo" || a.IsDirty("title") || !a.IsDirty("author_id") || *a.AuthorID != 2 {
		t.Errorf("entity %+v dirty %v, want author_id 2 and only it dirty", *a, a.Dirty())
	}
}

// Ports: ORM/MarshallerTest::testMergeWithFields, ORM/MarshallerTest::testMergeWithFieldsStrict, ORM/MarshallerTest::testMergeAccessibleFields
// Fields sets exactly the fields an action names, even ones the entity
// closes, without opening them; AccessibleFields opens fields and the
// entity keeps them open.
func TestMarshalMergeWithFields(t *testing.T) {
	articles, _ := marArticles()
	a := storedArticle("Foo", strp("My content"), ormtest.Intp(2))
	a.SetAccess(false, "*")
	ormtest.MustPatchEntity(t, articles, a, map[string]any{"title": "My title", "body": nil, "author_id": 1})
	if a.Title != "Foo" {
		t.Fatalf("closed entity was patched: %+v", *a)
	}
	if err := articles.PatchEntity(t.Context(), a, map[string]any{"title": "My title", "body": nil, "author_id": 1}, orm.Fields("title", "body")); err != nil {
		t.Fatal(err)
	}
	if a.Title != "My title" || a.Body != nil || *a.AuthorID != 2 || orm.IsAccessible(a, "*") {
		t.Errorf("fields: %+v, * accessible %v", *a, orm.IsAccessible(a, "*"))
	}

	articles.SetValidator(orm.DefaultValidator, validation.NewValidator().RequirePresence("title").NotEmptyString("title"))
	data := map[string]any{"title": nil, "body": "My body", "author_id": 1}
	for _, strict := range []bool{false, true} {
		a := storedArticle("Foo", strp("My content"), ormtest.Intp(2))
		a.SetAccess(false, "*")
		opts := []orm.MarshalOption{orm.Fields("body")}
		if strict {
			opts = append(opts, orm.StrictFields())
		}
		if err := articles.PatchEntity(t.Context(), a, data, opts...); err != nil {
			t.Fatal(err)
		}
		if a.Title != "Foo" || *a.Body != "My body" || *a.AuthorID != 2 || orm.IsAccessible(a, "*") {
			t.Errorf("strict %v: %+v", strict, *a)
		}
		if a.HasErrors() == strict {
			t.Errorf("strict %v: errors %v", strict, a.Errors())
		}
	}
	articles.SetValidator(orm.DefaultValidator, validation.NewValidator())

	a = storedArticle("Foo", strp("My Content"), nil)
	a.SetAccess(false, "*")
	if err := articles.PatchEntity(t.Context(), a, map[string]any{"title": "My title", "body": "New content", "author_id": 1, "not_in_schema": true},
		orm.AccessibleFields(map[string]bool{"body": true})); err != nil {
		t.Fatal(err)
	}
	if a.Title != "Foo" || *a.Body != "New content" || a.AuthorID != nil || a.NotInSchema != nil || !orm.IsAccessible(a, "body") {
		t.Errorf("accessibleFields: %+v", *a)
	}
}

// Ports: ORM/MarshallerTest::testMergeFalseyValues
// Zero is a value: patching a field that was null with 0 or "0" sets it
// and marks it dirty.
func TestMarshalMergeFalseyValues(t *testing.T) {
	articles, _ := marArticles()
	for _, value := range []any{0, "0"} {
		a := &MarArticle{}
		a.Clean()
		ormtest.MustPatchEntity(t, articles, a, map[string]any{"author_id": value})
		if a.AuthorID == nil || *a.AuthorID != 0 || !a.IsDirty("author_id") {
			t.Errorf("%#v: author_id %v dirty %v", value, a.AuthorID, a.IsDirty("author_id"))
		}
	}
}

// marComments creates the articles and comments tables with
// MarshallerTest's rows on the test's database: comments belong to
// articles.
func marComments(t *testing.T, kind, dsn string) (*orm.Table[MarComment], *orm.Table[MarArticle]) {
	t.Helper()
	name := ormtest.CreateTable(t, kind, dsn, "author_id INTEGER, title VARCHAR(255), body TEXT, not_in_schema INTEGER", "mar_articles")
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE mar_comments (id " + pk + ", article_id INTEGER, user_id INTEGER, comment VARCHAR(255), published CHAR(1), created TIMESTAMP NULL)",
		"INSERT INTO mar_articles (author_id, title, body) VALUES (1, 'First Article', 'First Article Body'), (3, 'Second Article', 'Second Article Body')",
		"INSERT INTO mar_comments (article_id, user_id, comment, published) VALUES (1, 2, 'First Comment for First Article', 'Y'), (1, 4, 'Second Comment for First Article', 'Y'), (1, 1, 'Third Comment for First Article', 'Y'), (1, 1, 'Fourth Comment for First Article', 'N')",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	comments := orm.NewTable[MarComment](orm.TableConfig{Alias: "Comments", Table: "mar_comments", Connection: name})
	articles := orm.NewTable[MarArticle](orm.TableConfig{Alias: "Articles", Table: "mar_articles", Connection: name})
	orm.AddBelongsTo(comments, "Articles", articles, orm.BelongsToConfig{})
	return comments, articles
}

// Ports: ORM/MarshallerTest::testOneWithDatetimeField, ORM/MarshallerTest::testMergeComplexType, ORM/MarshallerTest::testMergeWithSameObjectValue
// A date-time field reads the forms a browser posts: separate date and
// time selects (with a meridian), text, or a Unix timestamp; and the same
// instant posted again is no change.
func TestMarshalDateTimeField(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		comments, _ := marComments(t, kind, dsn)
		layout := "2006-01-02 15:04:05"
		for _, tc := range []struct {
			created any
			want    string
		}{
			{map[string]any{"year": "2014", "month": "2", "day": 14}, "2014-02-14 00:00:00"},
			{map[string]any{"year": "2014", "month": "2", "day": 14, "hour": 9, "minute": 25, "meridian": "pm"}, "2014-02-14 21:25:00"},
			{map[string]any{"year": "2014", "month": "2", "day": 14, "hour": 9, "minute": 25}, "2014-02-14 09:25:00"},
			{"2014-02-14 09:25:00", "2014-02-14 09:25:00"},
		} {
			c := ormtest.MustNewEntity(t, comments, map[string]any{"comment": "My Comment text", "created": tc.created})
			if got := c.Created.Format(layout); got != tc.want {
				t.Errorf("%v: created %s, want %s", tc.created, got, tc.want)
			}
		}
		c := ormtest.MustNewEntity(t, comments, map[string]any{"comment": "My Comment text", "created": 1392387900})
		if c.Created.Unix() != 1392387900 {
			t.Errorf("timestamp: created %v", c.Created)
		}

		stored := &MarComment{ID: 1, Comment: "My Comment text"}
		stored.Clean()
		ormtest.MustPatchEntity(t, comments, stored, map[string]any{"created": map[string]any{"year": "2014", "month": "2", "day": 14}})
		if stored.Created.Format("2006-01-02") != "2014-02-14" {
			t.Errorf("merged parts: created %v", stored.Created)
		}

		created := time.Date(2020, 10, 29, 0, 0, 0, 0, time.UTC)
		stored = &MarComment{ID: 1, Comment: "foo", Created: created}
		stored.Clean()
		ormtest.MustPatchEntity(t, comments, stored, map[string]any{"comment": "bar", "created": created})
		if stored.IsDirty("created") || !stored.IsDirty("comment") {
			t.Errorf("same instant: dirty %v, want only comment", stored.Dirty())
		}
	})
}

// cleanComment is a stored comment, as read from the database.
func cleanComment(id int, comment string, userID int) *MarComment {
	c := &MarComment{ID: id, Comment: comment, UserID: &userID}
	c.Clean()
	return c
}

// Ports: ORM/MarshallerTest::testMergeManySimple, ORM/MarshallerTest::testMergeManyFields, ORM/MarshallerTest::testMergeManyInvalidData
// PatchEntities matches each row of a form to the entity with its key,
// whatever the order of the rows, and patches it in place.
func TestMarshalMergeManySimple(t *testing.T) {
	comments := orm.NewTable[MarComment](orm.TableConfig{Alias: "Comments"})
	entities := []*MarComment{cleanComment(1, "First post", 2), cleanComment(2, "Second post", 2)}
	got, err := comments.PatchEntities(t.Context(), entities, []any{
		map[string]any{"id": 2, "comment": "Changed 2", "user_id": 2},
		map[string]any{"id": 1, "comment": "Changed 1", "user_id": 1},
		"abc123",
	})
	if err != nil || len(got) != 2 || got[0] != entities[0] || got[1] != entities[1] {
		t.Fatalf("PatchEntities = %v, %v", got, err)
	}
	if got[0].Comment != "Changed 1" || *got[0].UserID != 1 || got[1].Comment != "Changed 2" || !got[0].IsDirty("user_id") || got[1].IsDirty("user_id") {
		t.Errorf("merged: %+v, %+v", *got[0], *got[1])
	}

	entities = []*MarComment{cleanComment(1, "First post", 2), cleanComment(2, "Second post", 2)}
	got, err = comments.PatchEntities(t.Context(), entities, []any{
		map[string]any{"id": 2, "comment": "Changed 2", "user_id": 10},
		map[string]any{"id": "1", "comment": "Changed 1", "user_id": 20},
	}, orm.Fields("id", "comment"))
	if err != nil || len(got) != 2 || got[0] != entities[0] || got[1] != entities[1] {
		t.Fatalf("with fields = %v, %v", got, err)
	}
	if got[0].Comment != "Changed 1" || *got[0].UserID != 2 || got[1].Comment != "Changed 2" || *got[1].UserID != 2 {
		t.Errorf("with fields: %+v, %+v", *got[0], *got[1])
	}
}

// Ports: ORM/MarshallerTest::testMergeManyWithAppend, ORM/MarshallerTest::testMergeManyExistQueryFails, ORM/MarshallerTest::testMergeManyExistingQueryAliases
// Rows that match none of the given entities are looked up in the table
// (a listener narrowing or widening that find is respected) and the rest
// become new entities, so a form may add rows; given entities no row
// names are dropped.
func TestMarshalMergeManyLooksUpTheRest(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		comments, _ := marComments(t, kind, dsn)
		ctx := context.Background()

		unsaved := &MarComment{Comment: "First post", UserID: ormtest.Intp(2)}
		unsaved.Clean()
		second := cleanComment(2, "Second post", 2)
		got, err := comments.PatchEntities(ctx, []*MarComment{unsaved, second}, []any{
			map[string]any{"id": 2, "comment": "Changed 2", "user_id": 2},
			map[string]any{"id": 1, "comment": "Comment 1", "user_id": 1},
		})
		if err != nil || len(got) != 2 {
			t.Fatalf("append: %v, %v", got, err)
		}
		if got[0] != second || got[0].Comment != "Changed 2" || got[1] == unsaved || got[1].Comment != "Comment 1" || got[1].ID != 1 || comments.IsNew(got[1]) {
			t.Errorf("append: %+v, %+v (want the stored comment 1 read and patched)", *got[0], *got[1])
		}

		// A listener that only lets published comments be found: id 4 is
		// not published, so its row becomes a new entity.
		comments.OnBeforeFind(orm.FindCallback[MarComment](func(_ context.Context, _ *event.Event, q *orm.Query[MarComment], _ bool) error {
			q.Where(map[string]any{"Comments.published": "Y"}).Contain("Articles")
			return nil
		}))
		entities := []*MarComment{cleanComment(1, "First post", 2), cleanComment(2, "Second post", 2)}
		got, err = comments.PatchEntities(ctx, entities, []any{
			map[string]any{"id": 2, "comment": "Changed 2", "user_id": 2},
			map[string]any{"id": 1, "comment": "Changed 1", "user_id": 1},
			map[string]any{"id": 3, "comment": "New 1"},
			map[string]any{"id": 4, "comment": "New 2"},
		})
		if err != nil || len(got) != 4 {
			t.Fatalf("narrowed find: %v, %v", got, err)
		}
		if got[0] != entities[0] || got[0].Comment != "Changed 1" || *got[0].UserID != 1 || got[1].Comment != "Changed 2" {
			t.Errorf("given: %+v, %+v", *got[0], *got[1])
		}
		if got[2].Comment != "New 1" || got[2].Article == nil || got[2].Article.Title != "First Article" || got[2].Published != "Y" {
			t.Errorf("found: %+v (want comment 3 read with its article)", *got[2])
		}
		if got[3].Comment != "New 2" || got[3].Published != "" || got[3].ID != 4 || !got[3].IsDirty("id") {
			t.Errorf("not found: %+v (want a new entity)", *got[3])
		}
	})
}

// An association the Associated option names that the table does not have
// is a programming error reported to the caller, with CakePHP's message.
func TestMarshalUnknownAssociation(t *testing.T) {
	articles, _ := marArticles()
	_, err := articles.NewEntity(t.Context(), map[string]any{"title": "x"}, orm.Associated("Users", "Nope"))
	if !errors.Is(err, orm.ErrUnknownAssociation) || err.Error() != "orm: unknown association: Cannot marshal data for `Nope` association. It is not associated with `Articles`." {
		t.Errorf("err = %v", err)
	}
	if _, err := articles.NewEntity(t.Context(), map[string]any{"title": "x"}, orm.Associated("Users", "_ids")); err != nil {
		t.Errorf("_ids is not an association name: %v", err)
	}
}

// Ports: ORM/MarshallerTest::testOneDeepAssociations
// Associated() with no names marshals no association, and a dotted path
// reaches an association's own associations.
func TestMarshalAssociatedPaths(t *testing.T) {
	articles, users := marArticles()
	a := ormtest.MustNewEntity(t, articles, map[string]any{"title": "x", "user": map[string]any{"username": "mark"}})
	if a.User == nil {
		t.Fatal("by default every association marshals")
	}
	a, err := articles.NewEntity(t.Context(), map[string]any{"title": "x", "user": map[string]any{"username": "mark"}}, orm.Associated())
	if err != nil || a.User != nil {
		t.Fatalf("Associated(): user %+v, %v", a.User, err)
	}
	_ = users

	comments := orm.NewTable[MarComment](orm.TableConfig{Alias: "Comments"})
	orm.AddBelongsTo(comments, "Articles", articles, orm.BelongsToConfig{})
	data := map[string]any{"comment": "c", "article": map[string]any{"title": "t", "user": map[string]any{"username": "mark"}}}
	c := ormtest.MustNewEntity(t, comments, data)
	if c.Article == nil || c.Article.User != nil {
		t.Fatalf("default depth is one level: %+v", c.Article)
	}
	c, err = comments.NewEntity(t.Context(), data, orm.Associated("Articles.Users"))
	if err != nil || c.Article == nil || c.Article.User == nil || c.Article.User.Username != "mark" || !c.Article.IsDirty("user") {
		t.Fatalf("Articles.Users: %+v, %v", c.Article, err)
	}
}
