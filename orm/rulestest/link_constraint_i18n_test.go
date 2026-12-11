package rulestest

import (
	"context"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/i18n"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Ports: ORM/RulesCheckerIntegrationTest::testIsLinkedToMessageWithI18n, ORM/RulesCheckerIntegrationTest::testIsNotLinkedToMessageWithI18n
// When the "cake" i18n domain defines a translation for the link constraint
// failure message, IsLinkedTo and IsNotLinkedTo translate their default error
// message using the association name as `{0}`.
func TestLinkConstraintMessageWithI18n(t *testing.T) {
	t.Cleanup(i18n.Clear)
	i18n.Clear()

	tr, err := i18n.GetTranslator("cake")
	if err != nil {
		t.Fatalf("GetTranslator(cake): %v", err)
	}
	const messageID = "Cannot modify row: a constraint for the `{0}` association fails."
	const translated = `Zeile kann nicht geändert werden: Eine Einschränkung für die "{0}" Beziehung schlägt fehl.`
	tr.Package().AddMessage(messageID, i18n.StringMessage(translated))

	const wantMsg = `Zeile kann nicht geändert werden: Eine Einschränkung für die "Articles" Beziehung schlägt fehl.`

	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, name := ormtest.OpenDB(t, kind, dsn,
			`CREATE TABLE articles (id INTEGER PRIMARY KEY, title VARCHAR(255))`,
			`CREATE TABLE comments (id INTEGER PRIMARY KEY, article_id INTEGER, user_id INTEGER, comment VARCHAR(255))`,
			`INSERT INTO articles (id, title) VALUES (1, 'First Article')`,
			`INSERT INTO comments (id, article_id, user_id, comment) VALUES (1, 1, 1, 'First Comment')`,
			`INSERT INTO comments (id, article_id, user_id, comment) VALUES (2, 9999, 1, 'Orphaned Comment')`,
		)

		type article struct {
			orm.Entity
			ID    int
			Title string
		}
		type comment struct {
			orm.Entity
			ID        int
			ArticleID int
			UserID    int
			Comment   string
			Article   *article `orm:"article"`
		}

		t.Run("IsLinkedTo", func(t *testing.T) {
			articles := orm.NewTable[article](orm.TableConfig{Alias: "Articles", Connection: name})
			comments := orm.NewTable[comment](orm.TableConfig{Alias: "Comments", Connection: name})
			orm.AddBelongsTo(comments, "Articles", articles, orm.BelongsToConfig{ForeignKey: []string{"article_id"}})
			comments.Rules().AddUpdate(comments.Rules().IsLinkedTo("Articles", "article", ""))

			c, err := comments.Get(ctx, 2)
			if err != nil {
				t.Fatalf("Get(2): %v", err)
			}
			c.SetDirty("comment", true)
			saved, err := comments.Save(ctx, c)
			if err != nil || saved {
				t.Fatalf("Save = (%v, %v), want (false, nil)", saved, err)
			}
			want := validation.Errors{"article": {{Rule: "_isLinkedTo", Message: wantMsg}}}
			if got := c.Errors(); !reflect.DeepEqual(got, want) {
				t.Errorf("errors = %#v, want %#v", got, want)
			}
		})

		t.Run("IsNotLinkedTo", func(t *testing.T) {
			articles := orm.NewTable[article](orm.TableConfig{Alias: "Articles", Connection: name})
			comments := orm.NewTable[comment](orm.TableConfig{Alias: "Comments", Connection: name})
			orm.AddBelongsTo(comments, "Articles", articles, orm.BelongsToConfig{ForeignKey: []string{"article_id"}})
			comments.Rules().AddUpdate(comments.Rules().IsNotLinkedTo("Articles", "articles", ""))

			c, err := comments.Get(ctx, 1)
			if err != nil {
				t.Fatalf("Get(1): %v", err)
			}
			c.SetDirty("comment", true)
			saved, err := comments.Save(ctx, c)
			if err != nil || saved {
				t.Fatalf("Save = (%v, %v), want (false, nil)", saved, err)
			}
			want := validation.Errors{"articles": {{Rule: "_isNotLinkedTo", Message: wantMsg}}}
			if got := c.Errors(); !reflect.DeepEqual(got, want) {
				t.Errorf("errors = %#v, want %#v", got, want)
			}
		})
	})
}
