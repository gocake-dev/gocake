package marshaltest

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// marAssociated is MarshallerTest's set-up without a database: articles
// belong to users (on author_id) and have many comments, which belong to
// articles and users.
func marAssociated() (*orm.Table[MarArticle], *orm.Table[MarUser], *orm.Table[MarComment]) {
	articles, users := marArticles()
	comments := orm.NewTable[MarComment](orm.TableConfig{Alias: "Comments"})
	orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{})
	orm.AddBelongsTo(comments, "Articles", articles, orm.BelongsToConfig{})
	orm.AddBelongsTo(comments, "Users", users, orm.BelongsToConfig{})
	return articles, users, comments
}

// marCommentsData is the article form of testOneAssociationsSingle/Many.
func marCommentsData() map[string]any {
	return map[string]any{
		"title": "My title", "body": "My content", "author_id": 1,
		"comments": []any{
			map[string]any{"comment": "First post", "user_id": 2},
			map[string]any{"comment": "Second post", "user_id": 2},
		},
		"user": map[string]any{"username": "mark", "thing": "secret"},
	}
}

// Ports: ORM/MarshallerTest::testOneAssociationsSingle, ORM/MarshallerTest::testOneAssociationsMany
// Only the associations Associated names are marshalled: a form cannot
// create comments through an action that only expects its author. (In
// CakePHP the data of an association that takes no part is set on the
// entity as raw arrays; a Go property is typed, so it stays empty.)
func TestMarshalOneAssociations(t *testing.T) {
	articles, _, comments := marAssociated()
	a, err := articles.NewEntity(t.Context(), marCommentsData(), orm.Associated("Users"))
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "My title" || *a.Body != "My content" || *a.AuthorID != 1 {
		t.Errorf("fields: %+v", *a)
	}
	if a.User == nil || a.User.Username != "mark" || a.User.Thing != "secret" || !a.IsDirty("user") {
		t.Errorf("user %+v, dirty %v", a.User, a.IsDirty("user"))
	}
	if a.Comments != nil || a.IsDirty("comments") {
		t.Errorf("comments %+v were marshalled without being associated", a.Comments)
	}

	a, err = articles.NewEntity(t.Context(), marCommentsData(), orm.Associated("Comments"))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Comments) != 2 || a.Comments[0].Comment != "First post" || a.Comments[1].Comment != "Second post" || *a.Comments[0].UserID != 2 || !a.IsDirty("comments") {
		t.Fatalf("comments %+v, dirty %v", a.Comments, a.IsDirty("comments"))
	}
	if !a.Comments[0].IsDirty("comment") || !comments.IsNew(&a.Comments[0]) {
		t.Errorf("comment 0 is not a new dirty entity: %v", a.Comments[0].Dirty())
	}
	if a.User != nil {
		t.Errorf("user %+v was marshalled without being associated", a.User)
	}
}

// Ports: ORM/MarshallerTest::testOneHasManyInvalidData
// Data for a hasMany that is not a list of objects (one object's fields,
// a number) creates no comment.
func TestMarshalHasManyInvalidData(t *testing.T) {
	articles, _, _ := marAssociated()
	for _, comments := range []any{map[string]any{"id": 1}, 1, "x", []any{"a", 2}} {
		a, err := articles.NewEntity(t.Context(), map[string]any{"title": "new title", "comments": comments}, orm.Associated("Comments"))
		if err != nil {
			t.Fatal(err)
		}
		if len(a.Comments) != 0 {
			t.Errorf("%#v: comments %+v, want none", comments, a.Comments)
		}
	}
}

// A form posts list rows as comments[0], comments[1], ...; when the keys
// are not 0..n-1 the rows arrive as an object, and are read in the order
// of their numbers.
func TestMarshalHasManyKeyedRows(t *testing.T) {
	articles, _, _ := marAssociated()
	rows := map[string]any{}
	for i, text := range []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven"} {
		if i != 3 {
			rows[strconv.Itoa(i)] = map[string]any{"comment": text}
		}
	}
	a := ormtest.MustNewEntity(t, articles, map[string]any{"comments": rows})
	var got []string
	for _, c := range a.Comments {
		got = append(got, c.Comment)
	}
	want := []string{"zero", "one", "two", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven"}
	if len(got) != len(want) {
		t.Fatalf("comments %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("comments %v, want %v", got, want)
		}
	}
}

// marHasMany is marComments with the articles' hasMany Comments.
func marHasMany(t *testing.T, kind, dsn string) (*orm.Table[MarArticle], *orm.Table[MarComment]) {
	comments, articles := marComments(t, kind, dsn)
	orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{ForeignKey: []string{"article_id"}})
	return articles, comments
}

// commentIDs lists the ids of comments in order.
func commentIDs(comments []MarComment) []int {
	out := []int{}
	for _, c := range comments {
		out = append(out, c.ID)
	}
	return out
}

// Ports: ORM/MarshallerTest::testOneHasManyWithIds, ORM/MarshallerTest::testOneHasManyOnlyIdsRejectArray, ORM/MarshallerTest::testOneHasManyOnlyIdsWithIds, ORM/MarshallerTest::testMergeHasManyEntitiesFromIds, ORM/MarshallerTest::testMergeHasManyEntitiesFromIdsOnlyIds
// {"_ids": [...]} picks stored rows for a hasMany as it does for a
// belongsToMany, and OnlyIDs lets a form do nothing else: rows posted
// beside or instead of _ids are ignored, so it cannot create or edit
// comments.
func TestMarshalHasManyIDs(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles, comments := marHasMany(t, kind, dsn)
		ctx := context.Background()

		a := ormtest.MustNewEntity(t, articles, map[string]any{"title": "article", "comments": map[string]any{"_ids": []any{1, 2}}})
		if got := commentIDs(a.Comments); len(got) != 2 || got[0] != 1 || got[1] != 2 {
			t.Fatalf("_ids: comments %v", got)
		}
		stored, err := comments.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if a.Comments[0].Comment != stored.Comment || *a.Comments[0].UserID != *stored.UserID {
			t.Errorf("comment 1 %+v, stored %+v", a.Comments[0], *stored)
		}

		rows := []any{map[string]any{"comment": "first comment"}, map[string]any{"comment": "second comment"}}
		a, err = articles.NewEntity(ctx, map[string]any{"title": "article", "comments": rows}, orm.AssociatedWith("Comments", orm.OnlyIDs()))
		if err != nil || len(a.Comments) != 0 {
			t.Errorf("OnlyIDs without _ids: comments %+v, %v; want none", a.Comments, err)
		}
		a, err = articles.NewEntity(ctx, map[string]any{"title": "article", "comments": map[string]any{
			"_ids": []any{1, 2},
			"0":    map[string]any{"comment": "first comment"},
		}}, orm.AssociatedWith("Comments", orm.OnlyIDs()))
		if err != nil || len(a.Comments) != 2 {
			t.Errorf("OnlyIDs with _ids: comments %+v, %v; want two", a.Comments, err)
		}

		article, err := articles.Find().Contain("Comments").Where(map[string]any{"Articles.id": 1}).FirstOrFail(ctx)
		if err != nil || len(article.Comments) == 0 {
			t.Fatalf("article 1: %+v, %v", article, err)
		}
		ormtest.MustPatchEntity(t, articles, article, map[string]any{"comments": map[string]any{"_ids": []any{1, 2, 3}}})
		if got := commentIDs(article.Comments); len(got) != 3 || got[0] != 1 || got[2] != 3 || !article.IsDirty("comments") {
			t.Errorf("patched _ids: comments %v, dirty %v", got, article.IsDirty("comments"))
		}

		article, err = articles.Find().Contain("Comments").Where(map[string]any{"Articles.id": 1}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		err = articles.PatchEntity(ctx, article, map[string]any{"comments": map[string]any{
			"_ids": []any{1},
			"0":    map[string]any{"comment": "Nope"},
		}}, orm.AssociatedWith("Comments", orm.OnlyIDs()))
		if err != nil || len(article.Comments) != 1 || article.Comments[0].Comment == "Nope" || !article.IsDirty("comments") {
			t.Errorf("patched OnlyIDs: comments %+v, %v", article.Comments, err)
		}
	})
}

// Ports: ORM/MarshallerTest::testMergeMultipleAssociations
// Patching an article's comments from a form edits the comments it holds
// (matched by id, whatever the order of the rows), reads the stored
// comments the form names that it does not hold, and adds the rows
// without an id as new comments; the author is patched in place.
func TestMarshalMergeMultipleAssociations(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles, _ := marHasMany(t, kind, dsn)
		orm.AddBelongsTo(articles, "Users", orm.NewTable[MarUser](orm.TableConfig{Alias: "Users"}), orm.BelongsToConfig{ForeignKey: []string{"author_id"}})

		user := &MarUser{Username: "mark", Thing: "secret"}
		c1 := MarComment{ID: 1, Comment: "A comment"}
		c2 := MarComment{ID: 2, Comment: "Another comment"}
		c1.Clean()
		c2.Clean()
		article := &MarArticle{Title: "My Title", User: user, Comments: []MarComment{c1, c2}}
		article.Clean()
		ormtest.MustPatchEntity(t, articles, article, map[string]any{
			"title": "Another title",
			"user":  map[string]any{"thing": "not so secret"},
			"comments": []any{
				map[string]any{"comment": "Extra comment 1"},
				map[string]any{"id": 2, "comment": "Altered comment 2"},
				map[string]any{"id": 1, "comment": "Altered comment 1"},
				map[string]any{"id": 3, "comment": "Extra comment 3"},
				map[string]any{"id": 4, "comment": "Extra comment 4"},
				map[string]any{"comment": "Extra comment 2"},
			},
		})
		if article.User != user || user.Thing != "not so secret" || !article.IsDirty("user") {
			t.Errorf("user %+v, dirty %v; want the same user patched", article.User, article.IsDirty("user"))
		}
		if !article.IsDirty("comments") || len(article.Comments) != 6 {
			t.Fatalf("comments %+v, dirty %v", article.Comments, article.IsDirty("comments"))
		}
		want := []struct {
			id      int
			comment string
			userID  int
		}{{1, "Altered comment 1", 0}, {2, "Altered comment 2", 0}, {3, "Extra comment 3", 1}, {4, "Extra comment 4", 1}, {0, "Extra comment 1", 0}, {0, "Extra comment 2", 0}}
		for i, w := range want {
			c := article.Comments[i]
			userID := 0
			if c.UserID != nil {
				userID = *c.UserID
			}
			if c.ID != w.id || c.Comment != w.comment || userID != w.userID {
				t.Errorf("comment %d = %d %q user %d, want %d %q user %d", i, c.ID, c.Comment, userID, w.id, w.comment, w.userID)
			}
		}
		if got := article.Comments[2].Dirty(); len(got) != 1 || got[0] != "comment" {
			t.Errorf("stored comment 3: dirty %v, want only comment", got)
		}
	})
}

// Ports: ORM/MarshallerTest::testManyAssociations
// NewEntities marshals each row's associations as NewEntity does.
func TestMarshalManyAssociations(t *testing.T) {
	_, _, comments := marAssociated()
	got, err := comments.NewEntities(t.Context(), []any{
		map[string]any{"comment": "First post", "user_id": 2, "user": map[string]any{"username": "mark"}},
		map[string]any{"comment": "Second post", "user_id": 2, "user": map[string]any{"username": "jose"}},
	}, orm.Associated("Users"))
	if err != nil || len(got) != 2 {
		t.Fatalf("NewEntities = %v, %v", got, err)
	}
	if got[0].User == nil || got[0].User.Username != "mark" || got[1].User == nil || got[1].User.Username != "jose" {
		t.Errorf("users %+v, %+v", got[0].User, got[1].User)
	}
}

// Ports: ORM/MarshallerTest::testAssociationsFields, ORM/MarshallerTest::testMergeWithSingleAssociationAndFields
// Fields applies level by level: the article's fields name the user
// property, and the user's own Fields name what the user may set.
func TestMarshalAssociationFields(t *testing.T) {
	articles, _ := marArticles()
	data := map[string]any{"title": "My title", "body": "My content", "author_id": 1, "user": map[string]any{"username": "mark", "thing": "secret", "foo": "bar"}}
	a, err := articles.NewEntity(t.Context(), data, orm.Fields("title", "body", "user"), orm.AssociatedWith("Users", orm.Fields("username", "foo")))
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "My title" || *a.Body != "My content" || a.AuthorID != nil {
		t.Errorf("article %+v", *a)
	}
	if a.User == nil || a.User.Username != "mark" || a.User.Thing != "" {
		t.Errorf("user %+v, want only the username", a.User)
	}

	user := &MarUser{Username: "user"}
	stored := &MarArticle{ID: 1, Title: "title for post", Body: strp("body"), User: user}
	stored.Clean()
	user.Clean()
	if err := articles.PatchEntity(t.Context(), stored, map[string]any{"title": "Chelsea", "user": map[string]any{"username": "dee"}}, orm.Fields("title", "user"), orm.Associated("Users")); err != nil {
		t.Fatal(err)
	}
	if stored.User != user || user.Username != "dee" || !stored.IsDirty("user") || stored.Title != "Chelsea" {
		t.Errorf("patched: %+v, user %+v, dirty %v", *stored, stored.User, stored.Dirty())
	}
}

// An association property that Fields (or the access rules) does not let
// be set is left alone, including the entity it holds. CakePHP patches
// that entity in place anyway before refusing the property
// (testMergeAssociationWithfields, declared in specs/deviations/ORM.tsv);
// gocake does not marshal data into a property it will not set.
func TestMarshalRefusedAssociationIsUntouched(t *testing.T) {
	articles, _ := marArticles()
	user := &MarUser{Username: "mark", Thing: "secret"}
	stored := &MarArticle{ID: 1, Title: "My Title", User: user}
	stored.Clean()
	user.Clean()
	data := map[string]any{"body": "My Content", "title": "else", "user": map[string]any{"thing": "not a secret", "username": "data"}}
	if err := articles.PatchEntity(t.Context(), stored, data, orm.Fields("title"), orm.AssociatedWith("Users", orm.Fields("username"))); err != nil {
		t.Fatal(err)
	}
	if stored.Body != nil || stored.Title != "else" || stored.User != user || user.Username != "mark" || user.Thing != "secret" || stored.IsDirty("user") {
		t.Errorf("article %+v, user %+v", *stored, *user)
	}
}

// MarGuardedUser opens only title and body, which it does not have.
type MarGuardedUser struct {
	orm.Entity
	ID       int
	Username string
}

func (MarGuardedUser) Accessible() map[string]bool {
	return map[string]bool{"title": true, "body": true}
}

// MarGuarded is a ProtectedArticle with its user.
type MarGuarded struct {
	orm.Entity
	ID       int
	Title    string
	Body     *string
	AuthorID *int
	User     *MarGuardedUser
}

func (MarGuarded) Accessible() map[string]bool {
	return map[string]bool{"title": true, "body": true}
}

// Ports: ORM/MarshallerTest::testOneAccessibleFieldsOptionForAssociations
// AccessibleFields opens or closes fields at each level of the data: the
// article's user property is opened, and in the user only id.
func TestMarshalAccessibleFieldsForAssociations(t *testing.T) {
	articles := orm.NewTable[MarGuarded](orm.TableConfig{Alias: "Articles"})
	users := orm.NewTable[MarGuardedUser](orm.TableConfig{Alias: "Users"})
	orm.AddBelongsTo(articles, "Users", users, orm.BelongsToConfig{ForeignKey: []string{"author_id"}})
	data := map[string]any{"title": "My title", "body": "My content", "user": map[string]any{"id": 1, "username": "mark"}}
	a, err := articles.NewEntity(t.Context(), data,
		orm.AssociatedWith("Users", orm.AccessibleFields(map[string]bool{"id": true})),
		orm.AccessibleFields(map[string]bool{"body": false, "user": true}))
	if err != nil {
		t.Fatal(err)
	}
	if a.Body != nil || a.Title != "My title" || a.User == nil || a.User.ID != 1 || a.User.Username != "" {
		t.Errorf("article %+v, user %+v", *a, a.User)
	}
}

// Ports: ORM/MarshallerTest::testMergeCreateAssociation, ORM/MarshallerTest::testMergeAssociationNullOut, ORM/MarshallerTest::testAssociationNoChanges
// Patching creates an associated entity the property lacks, empties the
// property for data that is not an object, and leaves it clean when the
// data changes nothing in the entity it holds, so that Save writes no row.
func TestMarshalMergeSingleAssociation(t *testing.T) {
	articles, users := marArticles()
	stored := &MarArticle{ID: 1, Title: "My Title"}
	stored.Clean()
	ormtest.MustPatchEntity(t, articles, stored, map[string]any{"body": "My Content", "user": map[string]any{"username": "mark", "thing": "not a secret"}})
	if *stored.Body != "My Content" || stored.User == nil || stored.User.Username != "mark" || stored.User.Thing != "not a secret" {
		t.Fatalf("created: %+v, user %+v", *stored, stored.User)
	}
	if !stored.IsDirty("user") || !stored.IsDirty("body") || !users.IsNew(stored.User) {
		t.Errorf("created: dirty %v, user new %v", stored.Dirty(), users.IsNew(stored.User))
	}

	stored = &MarArticle{ID: 1, Title: "title for post", AuthorID: ormtest.Intp(1), User: &MarUser{ID: 1, Username: "user"}}
	stored.Clean()
	ormtest.MustPatchEntity(t, articles, stored, map[string]any{"title": "Chelsea", "author_id": "", "user": ""})
	if stored.User != nil || stored.AuthorID != nil || !stored.IsDirty("user") {
		t.Errorf("nulled out: %+v, dirty %v", *stored, stored.Dirty())
	}

	user := &MarUser{Username: "mark", Thing: "not a secret"}
	user.Clean()
	stored = &MarArticle{ID: 1, Title: "My Title", User: user}
	stored.Clean()
	ormtest.MustPatchEntity(t, articles, stored, map[string]any{"body": "My Content", "user": map[string]any{"username": "mark", "thing": "not a secret"}})
	if *stored.Body != "My Content" || stored.User != user || stored.IsDirty("user") || !users.IsNew(user) {
		t.Errorf("no changes: %+v, dirty %v", *stored, stored.Dirty())
	}
}

// MarAuthor is a user with one article.
type MarAuthor struct {
	orm.Entity
	ID       int
	Username string
	Article  *MarArticle
}

// Ports: ORM/MarshallerTest::testOneAssociationBeforeMarshalMutation
// A target's Model.beforeMarshal that removes all of an association's
// data leaves an associated entity with no fields set: the property is
// not dirty, so that Save does not insert an empty row.
func TestMarshalAssociationBeforeMarshalMutation(t *testing.T) {
	users := orm.NewTable[MarAuthor](orm.TableConfig{Alias: "Users"})
	articles := orm.NewTable[MarArticle](orm.TableConfig{Alias: "Articles"})
	orm.AddHasOne(users, "Articles", articles, orm.HasOneConfig{ForeignKey: []string{"author_id"}})
	articles.OnBeforeMarshal(func(_ context.Context, _ *event.Event, data map[string]any, _ *orm.MarshalEventOptions) error {
		delete(data, "not_a_real_field")
		return nil
	})
	data := map[string]any{"username": "Jen", "article": map[string]any{"not_a_real_field": "whatever"}}
	u, err := users.NewEntity(t.Context(), data, orm.Associated("Articles"))
	if err != nil {
		t.Fatal(err)
	}
	if !u.IsDirty("username") || u.IsDirty("article") {
		t.Errorf("NewEntity: dirty %v, want username only", u.Dirty())
	}
	stored := &MarAuthor{Username: "Jenny"}
	stored.Clean()
	if err := users.PatchEntity(t.Context(), stored, data, orm.Associated("Articles")); err != nil {
		t.Fatal(err)
	}
	if !stored.IsDirty("username") || stored.IsDirty("article") {
		t.Errorf("PatchEntity: dirty %v, want username only", stored.Dirty())
	}
}

// Ports: ORM/MarshallerTest::testValidateWithAssociationsAndCustomValidator
// Each table validates its own entities: ValidateWith picks the article's
// validator only, an association's entities use their table's default
// unless AssociatedWith gives them one, and the errors stay on the entity
// they belong to.
func TestMarshalValidateAssociations(t *testing.T) {
	articles, users, comments := marAssociated()
	articles.SetValidator("custom", validation.NewValidator().Numeric("body"))
	users.SetValidator("customThing", validation.NewValidator().RequirePresence("thing"))
	comments.SetValidator(orm.DefaultValidator, validation.NewValidator().RequirePresence("thing"))
	data := map[string]any{"title": "foo", "body": "bar", "user": map[string]any{"username": "Susan"}, "comments": []any{map[string]any{"comment": "foo"}}}

	a, err := articles.NewEntity(t.Context(), data, orm.ValidateWith("custom"), orm.Associated("Users", "Comments"))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.FieldErrors("body")) == 0 || a.Body != nil {
		t.Errorf("custom was not used: body %v, errors %v", a.Body, a.Errors())
	}
	if a.User == nil || len(a.User.FieldErrors("thing")) != 0 {
		t.Errorf("user %+v: want no errors with the default validator", a.User)
	}
	if len(a.Comments) != 1 || len(a.Comments[0].FieldErrors("thing")) == 0 {
		t.Errorf("comments %+v: want the comment's thing error", a.Comments)
	}

	a, err = articles.NewEntity(t.Context(), data, orm.ValidateWith("custom"), orm.AssociatedWith("Users", orm.ValidateWith("customThing")), orm.Associated("Comments"))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.FieldErrors("body")) == 0 || a.User == nil || len(a.User.FieldErrors("thing")) == 0 || len(a.Comments[0].FieldErrors("thing")) == 0 {
		t.Errorf("customThing was not used: article %v, user %+v, comments %+v", a.Errors(), a.User, a.Comments)
	}
}

// Ports: ORM/MarshallerTest::testMergeWithCreate
// Rules that apply on update run when PatchEntity patches a stored entity
// (one with a primary key), not a new one.
func TestMarshalMergeWithCreate(t *testing.T) {
	articles, _ := marArticles()
	articles.SetValidator(orm.DefaultValidator, validation.NewValidator().
		RequirePresence("thing", validation.On(validation.OnUpdate)).
		Numeric("author_id", validation.On(validation.OnUpdate)))
	data := map[string]any{"title": "My title", "author_id": "foo"}

	fresh := &MarArticle{Title: "Foo", Body: strp("My Content"), AuthorID: ormtest.Intp(1)}
	fresh.Clean()
	ormtest.MustPatchEntity(t, articles, fresh, data)
	if len(fresh.FieldErrors("author_id")) != 0 || len(fresh.FieldErrors("thing")) != 0 {
		t.Errorf("new entity: errors %v, want none", fresh.Errors())
	}

	stored := &MarArticle{ID: 1, Title: "Foo", Body: strp("My Content"), AuthorID: ormtest.Intp(1)}
	stored.Clean()
	ormtest.MustPatchEntity(t, articles, stored, data)
	if len(stored.FieldErrors("author_id")) == 0 || len(stored.FieldErrors("thing")) == 0 {
		t.Errorf("stored entity: errors %v, want author_id and thing", stored.Errors())
	}
}

// Ports: ORM/MarshallerTest::testOneInvalidAssociation, ORM/MarshallerTest::testManyInvalidAssociation, ORM/MarshallerTest::testMergeInvalidAssociation
// Naming an association the table does not have is a programming error,
// whichever way the data is marshalled.
func TestMarshalInvalidAssociationEverywhere(t *testing.T) {
	articles, _, comments := marAssociated()
	data := map[string]any{"title": "My title", "derp": map[string]any{"id": 1, "username": "mark"}}
	want := "orm: unknown association: Cannot marshal data for `Derp` association. It is not associated with `Articles`."
	if _, err := articles.NewEntity(t.Context(), data, orm.Associated("Derp")); !errors.Is(err, orm.ErrUnknownAssociation) || err.Error() != want {
		t.Errorf("NewEntity: %v", err)
	}
	if err := articles.PatchEntity(t.Context(), &MarArticle{Title: "title for post"}, data, orm.Associated("Derp")); !errors.Is(err, orm.ErrUnknownAssociation) || err.Error() != want {
		t.Errorf("PatchEntity: %v", err)
	}
	rows := []any{map[string]any{"comment": "First post", "user": map[string]any{"username": "mark"}}}
	if _, err := comments.NewEntities(t.Context(), rows, orm.Associated("Users", "People")); !errors.Is(err, orm.ErrUnknownAssociation) {
		t.Errorf("NewEntities: %v", err)
	}
}
