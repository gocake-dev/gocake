package marshaltest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// A key in merged request data that cannot be a key of the table is a
// conversion error the caller can show, not a query the database refuses
// (a 500): the same error "_ids" gives.
func TestMergeManyKeyConversionError(t *testing.T) {
	comments := orm.NewTable[MarComment](orm.TableConfig{Alias: "Comments"})
	for _, id := range []any{"abc", []any{1, 2}} {
		entities := []*MarComment{cleanComment(1, "First post", 2)}
		_, err := comments.PatchEntities(t.Context(), entities, []any{
			map[string]any{"id": id, "comment": "Changed"},
		})
		var conv *orm.IDConversionError
		if !errors.As(err, &conv) {
			t.Errorf("PatchEntities with id %#v: error %v, want an *IDConversionError", id, err)
		}
	}

	// Under a hasMany property the error is a field error of the
	// entity, which Save then refuses.
	articles := orm.NewTable[MarArticle](orm.TableConfig{Alias: "Articles"})
	orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{})
	article := &MarArticle{ID: 1, Title: "First", Comments: []MarComment{*cleanComment(1, "First post", 2)}}
	article.Clean()
	err := articles.PatchEntity(t.Context(), article, map[string]any{
		"comments": []any{map[string]any{"id": "abc", "comment": "Changed"}},
	})
	if err != nil {
		t.Fatalf("PatchEntity: %v", err)
	}
	if errs := article.FieldErrors("comments"); len(errs) != 1 || errs[0].Message != "Cannot convert value `abc` of type `string` to int" {
		t.Errorf("comments errors = %v", errs)
	}
	if article.Comments[0].Comment != "First post" {
		t.Errorf("comment patched: %+v", article.Comments[0])
	}
}

// A key written as text a number reads from ("02", " 2") names the same
// row as 2, both for an entity given and for a stored row, so that the
// form patches that row instead of making a new entity whose INSERT fails
// on a duplicate key.
func TestMergeManyConvertsKeys(t *testing.T) {
	comments := orm.NewTable[MarComment](orm.TableConfig{Alias: "Comments"})
	entities := []*MarComment{cleanComment(2, "Second post", 2)}
	got, err := comments.PatchEntities(t.Context(), entities, []any{
		map[string]any{"id": " 2", "comment": "Changed 2"},
		map[string]any{"id": "02", "comment": "ignored: same key"},
	})
	if err != nil || len(got) != 1 || got[0] != entities[0] || got[0].Comment != "Changed 2" {
		t.Fatalf("given entity: %v, %v", got, err)
	}

	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		comments, _ := marComments(t, kind, dsn)
		ctx := context.Background()
		got, err := comments.PatchEntities(ctx, []*MarComment{cleanComment(1, "First post", 2)}, []any{
			map[string]any{"id": "02", "comment": "Changed 2"},
			map[string]any{"id": " 3", "comment": "Changed 3"},
		})
		if err != nil || len(got) != 2 {
			t.Fatalf("stored rows: %v, %v", got, err)
		}
		for i, want := range []int{2, 3} {
			if got[i].ID != want || comments.IsNew(got[i]) || got[i].IsDirty("id") || got[i].Published != "Y" {
				t.Errorf("row %d: %+v (want stored comment %d read and patched)", i, *got[i], want)
			}
		}
		if ok, err := comments.Save(ctx, got[0]); !ok || err != nil {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		stored, err := comments.Get(ctx, 2)
		if err != nil || stored.Comment != "Changed 2" {
			t.Errorf("stored = %+v, %v", stored, err)
		}
	})
}

// OsProfile is a user's profile.
type OsProfile struct {
	orm.Entity
	ID     int
	UserID int
	Bio    string
}

// OsUser has a profile.
type OsUser struct {
	orm.Entity
	ID      int
	Name    string
	Profile *OsProfile
}

// OsComment has an author.
type OsComment struct {
	orm.Entity
	ID        int
	ArticleID int
	UserID    int
	Body      string
	User      *OsUser
}

// OsArticle has comments.
type OsArticle struct {
	orm.Entity
	ID       int
	Title    string
	Comments []OsComment
}

// A beforeMarshal listener that marshals deeper for one row changes the
// options of that row only: the next rows of the same call keep the
// caller's Associated, so that one row's data cannot widen what the
// others marshal.
func TestBeforeMarshalDeeperPathIsPerRow(t *testing.T) {
	articles := orm.NewTable[OsArticle](orm.TableConfig{Alias: "Articles"})
	comments := orm.NewTable[OsComment](orm.TableConfig{Alias: "Comments"})
	users := orm.NewTable[OsUser](orm.TableConfig{Alias: "Users"})
	profiles := orm.NewTable[OsProfile](orm.TableConfig{Alias: "Profiles"})
	orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{})
	orm.AddBelongsTo(comments, "Users", users, orm.BelongsToConfig{})
	orm.AddHasOne(users, "Profiles", profiles, orm.HasOneConfig{})
	articles.OnBeforeMarshal(func(_ context.Context, _ *event.Event, data map[string]any, options *orm.MarshalEventOptions) error {
		if data["title"] == "deep" {
			options.Associated = []string{"Comments", "Comments.Users.Profiles"}
		}
		return nil
	})
	row := func(title string) map[string]any {
		return map[string]any{"title": title, "comments": []any{map[string]any{
			"body": "c", "user": map[string]any{"name": "u", "profile": map[string]any{"bio": "b"}},
		}}}
	}
	got, err := articles.NewEntities(t.Context(), []any{row("deep"), row("plain")}, orm.Associated("Comments.Users"))
	if err != nil || len(got) != 2 {
		t.Fatalf("NewEntities = %v, %v", got, err)
	}
	user := func(a *OsArticle) *OsUser {
		if len(a.Comments) != 1 || a.Comments[0].User == nil {
			t.Fatalf("article %q: comments %+v (want one with its user)", a.Title, a.Comments)
		}
		return a.Comments[0].User
	}
	if u := user(got[0]); u.Profile == nil || u.Profile.Bio != "b" {
		t.Errorf("deep row: profile %+v, want the listener's deeper path marshalled", u.Profile)
	}
	if u := user(got[1]); u.Profile != nil {
		t.Errorf("plain row: profile %+v, want none (the caller's Associated)", u.Profile)
	}
}
