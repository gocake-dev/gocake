package tabletest

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// lcArticle is CakePHP's Articles fixture, with the properties of the
// associations the link constraint tests add.
type lcArticle struct {
	orm.Entity
	ID        int
	AuthorID  *int
	Title     string
	Body      string
	Published string
	Comments  []lcComment
	Comment   *lcComment
	Tags      []lcTag
}

// lcComment is CakePHP's Comments fixture.
type lcComment struct {
	orm.Entity
	ID          int
	ArticleID   *int
	UserID      int
	Comment     string
	Published   string
	Article     *lcArticle
	Attachments []lcAttachment
}

// lcTag is CakePHP's Tags fixture.
type lcTag struct {
	orm.Entity
	ID          int
	Name        string
	Description *string
	Articles    []lcArticle
}

// lcArticleTag is CakePHP's ArticlesTags fixture, the junction of
// articles and tags.
type lcArticleTag struct {
	orm.Entity
	ArticleID int
	TagID     int
	Article   *lcArticle
}

// lcAttachment is CakePHP's Attachments fixture.
type lcAttachment struct {
	orm.Entity
	ID         int
	CommentID  int
	Attachment string
}

// lcTables are the fixture tables of the link constraint tests, without
// associations.
type lcTables struct {
	articles     *orm.Table[lcArticle]
	comments     *orm.Table[lcComment]
	tags         *orm.Table[lcTag]
	articlesTags *orm.Table[lcArticleTag]
	attachments  *orm.Table[lcAttachment]
	conn         *database.Connection
	name         string
}

// seedLinks connects to the database and returns a function that makes
// CakePHP's articles, comments, tags, articles_tags and attachments
// fixtures afresh, with new tables, for each case: articles 1 and 2 have
// comments (4 and 2; comment 4 unpublished), article 3 none; tags 1 to 3
// are linked to articles 1 and 2; comment 5 has the one attachment.
func seedLinks(t *testing.T, kind, dsn string) func(t *testing.T) lcTables {
	t.Helper()
	name := ormtest.Connect(t, kind, dsn)
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	return func(t *testing.T) lcTables {
		t.Helper()
		for _, stmt := range []string{
			"DROP TABLE IF EXISTS articles",
			"DROP TABLE IF EXISTS comments",
			"DROP TABLE IF EXISTS tags",
			"DROP TABLE IF EXISTS articles_tags",
			"DROP TABLE IF EXISTS attachments",
			"CREATE TABLE articles (id " + pk + ", author_id INTEGER NULL, title VARCHAR(255), body TEXT, published VARCHAR(1) DEFAULT 'N')",
			"INSERT INTO articles (author_id, title, body, published) VALUES (1, 'First Article', 'First Article Body', 'Y'), " +
				"(3, 'Second Article', 'Second Article Body', 'Y'), (1, 'Third Article', 'Third Article Body', 'Y')",
			"CREATE TABLE comments (id " + pk + ", article_id INTEGER NULL, user_id INTEGER NOT NULL, comment TEXT, published VARCHAR(1) DEFAULT 'N', created TIMESTAMP NULL)",
			"INSERT INTO comments (article_id, user_id, comment, published, created) VALUES " +
				"(1, 2, 'First Comment for First Article', 'Y', '2007-03-18 10:45:23'), " +
				"(1, 4, 'Second Comment for First Article', 'Y', '2007-03-18 10:47:23'), " +
				"(1, 1, 'Third Comment for First Article', 'Y', '2007-03-18 10:49:23'), " +
				"(1, 1, 'Fourth Comment for First Article', 'N', '2007-03-18 10:51:23'), " +
				"(2, 1, 'First Comment for Second Article', 'Y', '2007-03-18 10:53:23'), " +
				"(2, 2, 'Second Comment for Second Article', 'Y', '2007-03-18 10:55:23')",
			"CREATE TABLE tags (id " + pk + ", name VARCHAR(50), description TEXT NULL)",
			"INSERT INTO tags (name, description) VALUES ('tag1', 'A big description'), ('tag2', 'Another big description'), ('tag3', 'Yet another one')",
			"CREATE TABLE articles_tags (article_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (article_id, tag_id))",
			"INSERT INTO articles_tags VALUES (1, 1), (1, 2), (2, 1), (2, 3)",
			"CREATE TABLE attachments (id " + pk + ", comment_id INTEGER, attachment VARCHAR(100))",
			"INSERT INTO attachments (comment_id, attachment) VALUES (5, 'attachment.zip')",
		} {
			if _, err := conn.Execute(context.Background(), stmt); err != nil {
				t.Fatal(err)
			}
		}
		return lcTables{
			articles:     orm.NewTable[lcArticle](orm.TableConfig{Alias: "Articles", Connection: name}),
			comments:     orm.NewTable[lcComment](orm.TableConfig{Alias: "Comments", Connection: name}),
			tags:         orm.NewTable[lcTag](orm.TableConfig{Alias: "Tags", Connection: name}),
			articlesTags: orm.NewTable[lcArticleTag](orm.TableConfig{Alias: "ArticlesTags", Connection: name, PrimaryKey: []string{"article_id", "tag_id"}}),
			attachments:  orm.NewTable[lcAttachment](orm.TableConfig{Alias: "Attachments", Connection: name}),
			conn:         conn,
			name:         name,
		}
	}
}

// tagsToArticles adds Tags belongsToMany Articles through articles_tags,
// as CakePHP's TagsTable does.
func (lt lcTables) tagsToArticles() {
	orm.AddBelongsToMany(lt.tags, "Articles", lt.articles, orm.BelongsToManyConfig{})
}

// orphanComment saves comment 7, whose article 9999 does not exist.
func (lt lcTables) orphanComment(t *testing.T) *lcComment {
	t.Helper()
	missing := 9999
	c := &lcComment{ArticleID: &missing, UserID: 1, Comment: "Orphaned Comment"}
	if saved, err := lt.comments.Save(context.Background(), c); err != nil || !saved {
		t.Fatalf("orphan saved %v, %v", saved, err)
	}
	if c.ID != 7 {
		t.Fatalf("orphan id %d, want 7", c.ID)
	}
	return c
}

// errorHolder is an entity that collects errors.
type errorHolder interface{ Errors() validation.Errors }

// wantLinkError checks that e's only error is message under field, keyed
// by rule; field "" checks that e has no error.
func wantLinkError(t *testing.T, e errorHolder, field, rule, message string) {
	t.Helper()
	want := validation.Errors{}
	if field != "" {
		want[field] = validation.FieldErrors{{Rule: rule, Message: message}}
	}
	if got := e.Errors(); len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
		t.Errorf("errors = %#v, want %#v", got, want)
	}
}

// linkRule is the rule CakePHP's tests add as
// add(new LinkConstraint(association, status), '_isLinkedTo', ['errorField' => field]).
func linkRule[E any](rules *orm.RulesChecker[E], association string, status orm.LinkStatus, name, field string) orm.RuleInvoker[E] {
	return orm.RuleInvoker[E]{Name: name, ErrorField: field, Rule: rules.LinkConstraintRule(association, status)}
}

// Ports: ORM/Rule/LinkConstraintTest::testInvalidConstructorArgumentTwo
// A status other than linked or not linked is a programming mistake,
// caught when the rule is made rather than when it silently passes.
func TestLinkConstraintStatus(t *testing.T) {
	rules := orm.NewTable[lcArticle](orm.TableConfig{Alias: "Articles"}).Rules()
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(string), "LinkStatusLinked or LinkStatusNotLinked") {
			t.Errorf("recovered %v", r)
		}
	}()
	rules.LinkConstraintRule("Association", orm.LinkStatus("invalid"))
}

// Ports: ORM/Rule/LinkConstraintTest::testNonExistentAssociation, ORM/Rule/LinkConstraintTest::testMissingPrimaryKeyValues, ORM/Rule/LinkConstraintTest::testInvalidRepository
// A link rule that cannot count (an association the table lacks, a key
// it cannot build, no table to count in) fails the delete with an error
// instead of letting the row go or refusing it as if it were linked.
// gocake's checker always has its table, so the third of CakePHP's
// testInvalidRepository data sets (a checker made without one) cannot
// arise; the two others are options holding no table.
func TestLinkConstraintSetupErrors(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		seed := seedLinks(t, kind, dsn)
		t.Run("NonExistentAssociation", func(t *testing.T) {
			lt := seed(t)
			rules := lt.articles.Rules()
			rules.AddDelete(orm.RuleInvoker[lcArticle]{Rule: rules.LinkConstraintRule("NonExistent", orm.LinkStatusNotLinked)})
			article, err := lt.articles.Get(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			_, err = lt.articles.Delete(ctx, article)
			if !errors.Is(err, orm.ErrUnknownAssociation) || !strings.Contains(err.Error(), "The `NonExistent` association is not defined on `Articles`.") {
				t.Errorf("err = %v", err)
			}
		})
		t.Run("MissingPrimaryKeyValues", func(t *testing.T) {
			lt := seed(t)
			articles := orm.NewTable[lcArticle](orm.TableConfig{Alias: "Articles", Connection: lt.name, PrimaryKey: []string{"id", "nonexistent"}})
			orm.AddHasMany(articles, "Comments", lt.comments, orm.HasManyConfig{ForeignKey: []string{"article_id"}, BindingKey: []string{"id"}})
			rules := articles.Rules()
			rules.AddDelete(orm.RuleInvoker[lcArticle]{Rule: rules.LinkConstraintRule("Comments", orm.LinkStatusNotLinked)})
			article, err := lt.articles.Get(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			_, err = rules.Check(ctx, article, orm.RulesDelete, nil)
			want := "LinkConstraint rule on `Articles` requires all primary key values for building the counting " +
				"conditions, expected values for `(id, nonexistent)`, got `(1, )`."
			if !errors.Is(err, orm.ErrLinkConstraint) || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v", err)
			}
		})
		t.Run("InvalidRepository", func(t *testing.T) {
			lt := seed(t)
			rules := lt.articles.Rules()
			rules.AddDelete(orm.RuleInvoker[lcArticle]{Rule: rules.LinkConstraintRule("Comments", orm.LinkStatusNotLinked)})
			article, err := lt.articles.Get(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			for _, repository := range []any{nil, struct{}{}} {
				_, err := rules.Check(ctx, article, orm.RulesDelete, orm.Options{"repository": repository})
				if !errors.Is(err, orm.ErrLinkConstraint) || !strings.Contains(err.Error(), "`repository` key that holds a table") {
					t.Errorf("repository %#v: err = %v", repository, err)
				}
			}
		})
	})
}

// Ports: ORM/Rule/LinkConstraintTest::testMustBeLinkedViaBelongsToIsLinked, ORM/Rule/LinkConstraintTest::testMustBeLinkedViaBelongsToIsNotLinked, ORM/Rule/LinkConstraintTest::testMustBeLinkedViaBelongsToManyToIsLinked, ORM/Rule/LinkConstraintTest::testMustBeLinkedViaBelongsToManyIsNotLinked
// A required link holds through a belongsTo (a comment's article) and a
// belongsToMany (a tag's articles): a row that lost it cannot be updated.
func TestLinkConstraintMustBeLinkedOwning(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		seed := seedLinks(t, kind, dsn)
		t.Run("BelongsTo", func(t *testing.T) {
			for _, c := range []struct {
				id    int
				saved bool
			}{{1, true}, {7, false}} {
				lt := seed(t)
				orm.AddBelongsTo(lt.comments, "Articles", lt.articles, orm.BelongsToConfig{})
				lt.orphanComment(t)
				rules := lt.comments.Rules()
				rules.AddUpdate(linkRule(rules, "Articles", orm.LinkStatusLinked, "_isLinkedTo", "article"))
				comment, err := lt.comments.Get(ctx, c.id)
				if err != nil {
					t.Fatal(err)
				}
				comment.SetDirty("comment", true)
				if saved, err := lt.comments.Save(ctx, comment); err != nil || saved != c.saved {
					t.Fatalf("comment %d: saved %v, %v", c.id, saved, err)
				}
				if c.saved {
					wantLinkError(t, comment, "", "", "")
				} else {
					wantLinkError(t, comment, "article", "_isLinkedTo", "invalid")
				}
			}
		})
		t.Run("BelongsToMany", func(t *testing.T) {
			for _, c := range []struct {
				id    int
				saved bool
			}{{1, true}, {4, false}} {
				lt := seed(t)
				lt.tagsToArticles()
				if saved, err := lt.tags.Save(ctx, &lcTag{Name: "Orphaned Tag"}); err != nil || !saved {
					t.Fatalf("orphan saved %v, %v", saved, err)
				}
				rules := lt.tags.Rules()
				rules.AddUpdate(linkRule(rules, "Articles", orm.LinkStatusLinked, "_isLinkedTo", "articles"))
				tag, err := lt.tags.Get(ctx, c.id)
				if err != nil {
					t.Fatal(err)
				}
				tag.SetDirty("name", true)
				if saved, err := lt.tags.Save(ctx, tag); err != nil || saved != c.saved {
					t.Fatalf("tag %d: saved %v, %v", c.id, saved, err)
				}
				if c.saved {
					wantLinkError(t, tag, "", "", "")
				} else {
					wantLinkError(t, tag, "articles", "_isLinkedTo", "invalid")
				}
			}
		})
	})
}

// Ports: ORM/Rule/LinkConstraintTest::testMustBeLinkedViaHasManyIsLinked, ORM/Rule/LinkConstraintTest::testMustBeLinkedViaHasManyIsNotLinked, ORM/Rule/LinkConstraintTest::testMustBeLinkedViaHasOneIsLinked, ORM/Rule/LinkConstraintTest::testMustBeLinkedViaHasOneIsNotLinked
// A required link holds through a hasMany and a hasOne: an article
// without comments (article 3) cannot be updated.
func TestLinkConstraintMustBeLinkedOwned(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		seed := seedLinks(t, kind, dsn)
		for _, kind := range []string{"hasMany", "hasOne"} {
			t.Run(kind, func(t *testing.T) {
				for _, c := range []struct {
					id    int
					saved bool
				}{{1, true}, {3, false}} {
					lt := seed(t)
					field, dirty := "comments", "comment"
					if kind == "hasMany" {
						orm.AddHasMany(lt.articles, "Comments", lt.comments, orm.HasManyConfig{})
					} else {
						orm.AddHasOne(lt.articles, "Comments", lt.comments, orm.HasOneConfig{})
						field, dirty = "comment", "title"
					}
					rules := lt.articles.Rules()
					rules.AddUpdate(linkRule(rules, "Comments", orm.LinkStatusLinked, "_isLinkedTo", field))
					article, err := lt.articles.Get(ctx, c.id)
					if err != nil {
						t.Fatal(err)
					}
					article.SetDirty(dirty, true)
					if saved, err := lt.articles.Save(ctx, article); err != nil || saved != c.saved {
						t.Fatalf("article %d: saved %v, %v", c.id, saved, err)
					}
					if c.saved {
						wantLinkError(t, article, "", "", "")
					} else {
						wantLinkError(t, article, field, "_isLinkedTo", "invalid")
					}
				}
			})
		}
	})
}

// Ports: ORM/Rule/LinkConstraintTest::testMustNotBeLinkedViaBelongsToIsNotLinked, ORM/Rule/LinkConstraintTest::testMustNotBeLinkedViaBelongsToIsLinked, ORM/Rule/LinkConstraintTest::testMustNotBeLinkedViaBelongsToManyIsNotLinked, ORM/Rule/LinkConstraintTest::testMustNotBeLinkedViaBelongsToManyIsLinked
// A prohibited link through a belongsTo or a belongsToMany keeps a row
// from being deleted while the link exists; once it is gone the delete
// goes through.
func TestLinkConstraintMustNotBeLinkedOwning(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		seed := seedLinks(t, kind, dsn)
		t.Run("BelongsTo", func(t *testing.T) {
			for _, c := range []struct {
				id      int
				deleted bool
			}{{7, true}, {1, false}} {
				lt := seed(t)
				orm.AddBelongsTo(lt.comments, "Articles", lt.articles, orm.BelongsToConfig{})
				lt.orphanComment(t)
				rules := lt.comments.Rules()
				rules.AddDelete(linkRule(rules, "Articles", orm.LinkStatusNotLinked, "_isNotLinkedTo", "article"))
				comment, err := lt.comments.Get(ctx, c.id)
				if err != nil {
					t.Fatal(err)
				}
				if deleted, err := lt.comments.Delete(ctx, comment); err != nil || deleted != c.deleted {
					t.Fatalf("comment %d: deleted %v, %v", c.id, deleted, err)
				}
				if c.deleted {
					wantLinkError(t, comment, "", "", "")
				} else {
					wantLinkError(t, comment, "article", "_isNotLinkedTo", "invalid")
				}
			}
		})
		t.Run("BelongsToMany", func(t *testing.T) {
			for _, c := range []struct {
				id      int
				deleted bool
			}{{4, true}, {1, false}} {
				lt := seed(t)
				lt.tagsToArticles()
				if saved, err := lt.tags.Save(ctx, &lcTag{Name: "Orphaned Tag"}); err != nil || !saved {
					t.Fatalf("orphan saved %v, %v", saved, err)
				}
				rules := lt.tags.Rules()
				rules.AddDelete(linkRule(rules, "Articles", orm.LinkStatusNotLinked, "_isNotLinkedTo", "articles"))
				tag, err := lt.tags.Get(ctx, c.id)
				if err != nil {
					t.Fatal(err)
				}
				if deleted, err := lt.tags.Delete(ctx, tag); err != nil || deleted != c.deleted {
					t.Fatalf("tag %d: deleted %v, %v", c.id, deleted, err)
				}
				if c.deleted {
					wantLinkError(t, tag, "", "", "")
				} else {
					wantLinkError(t, tag, "articles", "_isNotLinkedTo", "invalid")
				}
			}
		})
	})
}

// Ports: ORM/Rule/LinkConstraintTest::testMustNotBeLinkedViaHasManyIsNotLinked, ORM/Rule/LinkConstraintTest::testMustNotBeLinkedViaHasManyIsLinked, ORM/Rule/LinkConstraintTest::testMustNotBeLinkedViaHasOneIsNotLinked, ORM/Rule/LinkConstraintTest::testMustNotBeLinkedViaHasOneIsLinked
// The usual delete guard: an article with comments cannot be deleted,
// one without can.
func TestLinkConstraintMustNotBeLinkedOwned(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		seed := seedLinks(t, kind, dsn)
		for _, kind := range []string{"hasMany", "hasOne"} {
			t.Run(kind, func(t *testing.T) {
				for _, c := range []struct {
					id      int
					deleted bool
				}{{3, true}, {1, false}} {
					lt := seed(t)
					field := "comments"
					if kind == "hasMany" {
						orm.AddHasMany(lt.articles, "Comments", lt.comments, orm.HasManyConfig{})
					} else {
						orm.AddHasOne(lt.articles, "Comments", lt.comments, orm.HasOneConfig{})
						field = "comment"
					}
					rules := lt.articles.Rules()
					rules.AddDelete(linkRule(rules, "Comments", orm.LinkStatusNotLinked, "_isNotLinkedTo", field))
					article, err := lt.articles.Get(ctx, c.id)
					if err != nil {
						t.Fatal(err)
					}
					if deleted, err := lt.articles.Delete(ctx, article); err != nil || deleted != c.deleted {
						t.Fatalf("article %d: deleted %v, %v", c.id, deleted, err)
					}
					if c.deleted {
						wantLinkError(t, article, "", "", "")
					} else {
						wantLinkError(t, article, field, "_isNotLinkedTo", "invalid")
					}
				}
			})
		}
	})
}

// Ports: ORM/Rule/LinkConstraintTest::testDisabledForeignKeyAndSubQueryConditionsWithMustNotBeLinkedIsNotLinked, ORM/Rule/LinkConstraintTest::testDisabledForeignKeyAndSubQueryConditionsWithMustNotBeLinkedIsLinked, ORM/Rule/LinkConstraintTest::testConditionsWithMustNotBeLinkedIsNotLinked, ORM/Rule/LinkConstraintTest::testConditionsWithMustNotBeLinkedIsLinked, ORM/Rule/LinkConstraintTest::testConditionsReferencingParentColumnWithMustNotBeLinkedIsNotLinked, ORM/Rule/LinkConstraintTest::testConditionsReferencingParentColumnWithMustNotBeLinkedIsLinked
// The links counted are the association's: its conditions apply, whether
// a map, an expression comparing the target's columns to the source's,
// or a subquery standing in for a foreign key ("the article's latest
// comment").
func TestLinkConstraintAssociationConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		seed := seedLinks(t, kind, dsn)
		check := func(t *testing.T, lt lcTables, id int, deleted bool, field string) {
			t.Helper()
			rules := lt.articles.Rules()
			rules.AddDelete(linkRule(rules, "Comments", orm.LinkStatusNotLinked, "_isNotLinkedTo", field))
			article, err := lt.articles.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := lt.articles.Delete(ctx, article); err != nil || got != deleted {
				t.Fatalf("article %d: deleted %v, %v", id, got, err)
			}
			if deleted {
				wantLinkError(t, article, "", "", "")
			} else {
				wantLinkError(t, article, field, "_isNotLinkedTo", "invalid")
			}
		}
		t.Run("DisabledForeignKeyAndSubquery", func(t *testing.T) {
			for _, c := range []struct {
				id      int
				deleted bool
			}{{3, true}, {1, false}} {
				lt := seed(t)
				orm.AddHasOne(lt.articles, "Comments", lt.comments, orm.HasOneConfig{
					NoForeignKey: true,
					Conditions: func(exp, _ *database.QueryExpression) any {
						latest := lt.conn.SelectQuery().Select("RecentComments.id").FromAs("RecentComments", "comments").
							Where(func(exp, _ *database.QueryExpression) any {
								return exp.Eq(database.NewIdentifierExpression("Articles.id"), database.NewIdentifierExpression("RecentComments.article_id"))
							}).
							OrderByDesc("RecentComments.created").Limit(1)
						return exp.Add(map[string]any{"Comments.id": latest}, nil)
					},
				})
				check(t, lt, c.id, c.deleted, "comment")
			}
		})
		t.Run("Conditions", func(t *testing.T) {
			for _, c := range []struct {
				published string
				deleted   bool
			}{{"N", true}, {"Y", false}} {
				lt := seed(t)
				orm.AddHasMany(lt.articles, "Comments", lt.comments, orm.HasManyConfig{
					Conditions: map[string]any{"Comments.published": c.published},
				})
				check(t, lt, 2, c.deleted, "comments")
			}
		})
		t.Run("ConditionsReferencingParentColumn", func(t *testing.T) {
			lt := seed(t)
			orm.AddHasOne(lt.articles, "Comments", lt.comments, orm.HasOneConfig{
				Conditions: func(exp, _ *database.QueryExpression) any {
					return exp.NotEq(database.NewIdentifierExpression("Comments.published"), database.NewIdentifierExpression("Articles.published"))
				},
			})
			article := &lcArticle{Body: "Some Text", Published: "N", Comment: &lcComment{UserID: 1, Comment: "Some Comment", Published: "N"}}
			article.SetDirty("comment", true)
			if saved, err := lt.articles.Save(ctx, article); err != nil || !saved {
				t.Fatalf("saved %v, %v", saved, err)
			}
			check(t, lt, article.ID, true, "comment")

			lt = seed(t)
			orm.AddHasOne(lt.articles, "Comments", lt.comments, orm.HasOneConfig{
				Conditions: func(exp, _ *database.QueryExpression) any {
					return exp.Eq(database.NewIdentifierExpression("Comments.published"), database.NewIdentifierExpression("Articles.published"))
				},
			})
			check(t, lt, 1, false, "comment")
		})
	})
}

// Ports: ORM/Rule/LinkConstraintTest::testFinderWithMustNotBeLinkedIsNotLinked, ORM/Rule/LinkConstraintTest::testFinderWithMustNotBeLinkedIsLinked, ORM/Rule/LinkConstraintTest::testAssociationInstanceWithMustBeLinkedIsLinked, ORM/Rule/LinkConstraintTest::testAssociationInstanceWithMustBeLinkedIsNotLinked
// The association's finder narrows the links too (only a published
// article counts), and a rule may name an association the code holds as
// a value (gocake rules take its Name).
func TestLinkConstraintFinderAndAssociationValue(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		seed := seedLinks(t, kind, dsn)
		published := func(q *orm.Query[lcArticle], _ ...any) (*orm.Query[lcArticle], error) {
			return q.Where(map[string]any{"Articles.published": "Y"}), nil
		}
		t.Run("Finder", func(t *testing.T) {
			lt := seed(t)
			lt.articles.AddFinder("published", published)
			orm.AddBelongsTo(lt.comments, "Articles", lt.articles, orm.BelongsToConfig{Finder: "published"})
			comment := &lcComment{UserID: 1, Comment: "Some Comment", Published: "Y",
				Article: &lcArticle{Body: "Some Text", Published: "N"}}
			comment.SetDirty("article", true)
			if saved, err := lt.comments.Save(ctx, comment); err != nil || !saved {
				t.Fatalf("saved %v, %v", saved, err)
			}
			rules := lt.comments.Rules()
			rules.AddDelete(orm.RuleInvoker[lcComment]{Rule: rules.LinkConstraintRule("Articles", orm.LinkStatusNotLinked)})
			stored, err := lt.comments.Get(ctx, comment.ID)
			if err != nil {
				t.Fatal(err)
			}
			if deleted, err := lt.comments.Delete(ctx, stored); err != nil || !deleted {
				t.Fatalf("deleted %v, %v (%v)", deleted, err, stored.Errors())
			}
			wantLinkError(t, stored, "", "", "")

			lt = seed(t)
			lt.articles.AddFinder("published", published)
			orm.AddBelongsTo(lt.comments, "Articles", lt.articles, orm.BelongsToConfig{Finder: "published"})
			rules = lt.comments.Rules()
			rules.AddDelete(linkRule(rules, "Articles", orm.LinkStatusNotLinked, "_isLinkedTo", "article"))
			first, err := lt.comments.Get(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			if deleted, err := lt.comments.Delete(ctx, first); err != nil || deleted {
				t.Fatalf("deleted %v, %v", deleted, err)
			}
			wantLinkError(t, first, "article", "_isLinkedTo", "invalid")
		})
		t.Run("AssociationValue", func(t *testing.T) {
			for _, c := range []struct {
				id    int
				saved bool
			}{{1, true}, {7, false}} {
				lt := seed(t)
				articles := orm.AddBelongsTo(lt.comments, "Articles", lt.articles, orm.BelongsToConfig{})
				lt.orphanComment(t)
				rules := lt.comments.Rules()
				rules.AddUpdate(linkRule(rules, articles.Name(), orm.LinkStatusLinked, "_isLinkedTo", "article"))
				comment, err := lt.comments.Get(ctx, c.id)
				if err != nil {
					t.Fatal(err)
				}
				comment.SetDirty("comment", true)
				if saved, err := lt.comments.Save(ctx, comment); err != nil || saved != c.saved {
					t.Fatalf("comment %d: saved %v, %v", c.id, saved, err)
				}
				if c.saved {
					wantLinkError(t, comment, "", "", "")
				} else {
					wantLinkError(t, comment, "article", "_isLinkedTo", "invalid")
				}
			}
		})
	})
}

// Ports: ORM/Rule/LinkConstraintTest::testImplicitHasManyDeleteErrors, ORM/Rule/LinkConstraintTest::testImplicitBelongsToManyJunctionDeleteErrors
// Deletes the ORM makes on its own (a hasMany replacing its rows, a
// belongsToMany replacing its links) run the rules of the rows they
// delete: a refused one makes the save fail. As in CakePHP, the refused
// row's errors are not copied onto the saved entity.
func TestLinkConstraintImplicitDeletes(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		seed := seedLinks(t, kind, dsn)
		t.Run("HasManyReplace", func(t *testing.T) {
			lt := seed(t)
			orm.AddHasMany(lt.articles, "Comments", lt.comments, orm.HasManyConfig{
				Dependent: true, CascadeCallbacks: true, SaveStrategy: orm.SaveReplace,
			})
			orm.AddHasMany(lt.comments, "Attachments", lt.attachments, orm.HasManyConfig{})
			rules := lt.comments.Rules()
			rules.AddDelete(linkRule(rules, "Attachments", orm.LinkStatusNotLinked, "_isNotLinkedTo", "attachments"))
			article, err := lt.articles.Get(ctx, 2)
			if err != nil {
				t.Fatal(err)
			}
			article.Comments = []lcComment{{UserID: 1, Comment: "New Comment"}}
			article.SetDirty("comments", true)
			if saved, err := lt.articles.Save(ctx, article); err != nil || saved {
				t.Fatalf("saved %v, %v", saved, err)
			}
			wantLinkError(t, article, "", "", "")
		})
		t.Run("BelongsToManyJunction", func(t *testing.T) {
			lt := seed(t)
			orm.AddBelongsTo(lt.articlesTags, "Articles", lt.articles, orm.BelongsToConfig{})
			orm.AddBelongsToMany(lt.articles, "Tags", lt.tags, orm.BelongsToManyConfig{Through: lt.articlesTags})
			rules := lt.articlesTags.Rules()
			rules.AddDelete(linkRule(rules, "Articles", orm.LinkStatusNotLinked, "_isNotLinkedTo", "articles"))
			article, err := lt.articles.Get(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			description := "New Tag"
			article.Tags = []lcTag{{Name: "New Tag", Description: &description}}
			article.SetDirty("tags", true)
			if saved, err := lt.articles.Save(ctx, article); err != nil || saved {
				t.Fatalf("saved %v, %v", saved, err)
			}
			wantLinkError(t, article, "", "", "")
		})
	})
}

// linkCase is one isLinkedTo/isNotLinkedTo check of
// RulesCheckerIntegrationTest: a rule on comments (update, through
// belongsTo Articles) or on articles (delete, through hasMany Comments),
// run on one row.
type linkCase struct {
	name    string
	onSave  bool              // the comments' update rule, else the articles' delete rule
	rule    func(lt lcTables) // adds the rule
	id      int
	ok      bool
	field   string
	ruleKey string
	message string
}

// runLinkCases runs cases on fresh fixtures each.
func runLinkCases(t *testing.T, cases []linkCase) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		seed := seedLinks(t, kind, dsn)
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				lt := seed(t)
				var holder errorHolder
				var ok bool
				var err error
				if c.onSave {
					orm.AddBelongsTo(lt.comments, "Articles", lt.articles, orm.BelongsToConfig{})
					lt.orphanComment(t)
					c.rule(lt)
					comment, gerr := lt.comments.Get(ctx, c.id)
					if gerr != nil {
						t.Fatal(gerr)
					}
					comment.SetDirty("comment", true)
					ok, err = lt.comments.Save(ctx, comment)
					holder = comment
				} else {
					orm.AddHasMany(lt.articles, "Comments", lt.comments, orm.HasManyConfig{})
					c.rule(lt)
					article, gerr := lt.articles.Get(ctx, c.id)
					if gerr != nil {
						t.Fatal(gerr)
					}
					ok, err = lt.articles.Delete(ctx, article)
					holder = article
				}
				if err != nil || ok != c.ok {
					t.Fatalf("row %d: %v, %v", c.id, ok, err)
				}
				wantLinkError(t, holder, c.field, c.ruleKey, c.message)
			})
		}
	})
}

const (
	articlesLinkMessage = "Cannot modify row: a constraint for the `Articles` association fails."
	commentsLinkMessage = "Cannot modify row: a constraint for the `Comments` association fails."
)

// Ports: ORM/RulesCheckerIntegrationTest::testIsLinkedToIsLinked, ORM/RulesCheckerIntegrationTest::testIsNotLinkedToIsNotLinked, ORM/RulesCheckerIntegrationTest::testIsLinkedToInferFieldFromAssociationName, ORM/RulesCheckerIntegrationTest::testIsNotLinkedToInferFieldFromAssociationName, ORM/RulesCheckerIntegrationTest::testIsLinkedToInferFieldFromAssociationNameWithNoRepositoryAvailable, ORM/RulesCheckerIntegrationTest::testIsNotLinkedToInferFieldFromAssociationNameWithNoRepositoryAvailable
// IsLinkedTo and IsNotLinkedTo pass a linked (or unlinked) row, and
// without an error field put the error on the association's property, so
// that a form shows it beside the association's input; a rule given the
// table in its own options counts in that table.
func TestIsLinkedToRules(t *testing.T) {
	runLinkCases(t, []linkCase{
		{name: "IsLinked", onSave: true, id: 1, ok: true, rule: func(lt lcTables) {
			lt.comments.Rules().AddUpdate(lt.comments.Rules().IsLinkedTo("Articles", "articles", ""))
		}},
		{name: "IsNotLinked", id: 3, ok: true, rule: func(lt lcTables) {
			lt.articles.Rules().AddDelete(lt.articles.Rules().IsNotLinkedTo("Comments", "comments", ""))
		}},
		{name: "IsLinkedToInferField", onSave: true, id: 7, field: "article", ruleKey: "_isLinkedTo", message: articlesLinkMessage, rule: func(lt lcTables) {
			lt.comments.Rules().AddUpdate(lt.comments.Rules().IsLinkedTo("Articles", "", ""))
		}},
		{name: "IsNotLinkedToInferField", id: 1, field: "comments", ruleKey: "_isNotLinkedTo", message: commentsLinkMessage, rule: func(lt lcTables) {
			lt.articles.Rules().AddDelete(lt.articles.Rules().IsNotLinkedTo("Comments", "", ""))
		}},
		{name: "IsLinkedToOwnRepository", onSave: true, id: 7, field: "article", ruleKey: "_isLinkedTo", message: articlesLinkMessage, rule: func(lt lcTables) {
			rule := lt.comments.Rules().IsLinkedTo("Articles", "", "")
			rule.Options = orm.Options{"repository": orm.AnyTable(lt.comments)}
			lt.comments.Rules().AddUpdate(rule)
		}},
		{name: "IsNotLinkedToOwnRepository", id: 1, field: "comments", ruleKey: "_isNotLinkedTo", message: commentsLinkMessage, rule: func(lt lcTables) {
			rule := lt.articles.Rules().IsNotLinkedTo("Comments", "", "")
			rule.Options = orm.Options{"repository": orm.AnyTable(lt.articles)}
			lt.articles.Rules().AddDelete(rule)
		}},
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testIsLinkedToInferFieldFromAssociationObject, ORM/RulesCheckerIntegrationTest::testIsNotLinkedToInferFieldFromAssociationObject, ORM/RulesCheckerIntegrationTest::testIsLinkedToWithCustomField, ORM/RulesCheckerIntegrationTest::testIsNotLinkedToWithCustomField, ORM/RulesCheckerIntegrationTest::testIsLinkedToWithCustomMessage, ORM/RulesCheckerIntegrationTest::testIsNotLinkedToWithCustomMessage
// The error field and message can be the application's own, and an
// association held as a value is named by its Name, its property still
// inferred.
func TestIsLinkedToRuleOptions(t *testing.T) {
	assoc := func(t associationGetter, name string) string {
		a, err := t.GetAssociation(name)
		if err != nil {
			panic(err)
		}
		return a.Name()
	}
	runLinkCases(t, []linkCase{
		{name: "IsLinkedToAssociationValue", onSave: true, id: 7, field: "article", ruleKey: "_isLinkedTo", message: articlesLinkMessage, rule: func(lt lcTables) {
			lt.comments.Rules().AddUpdate(lt.comments.Rules().IsLinkedTo(assoc(lt.comments, "Articles"), "", ""))
		}},
		{name: "IsNotLinkedToAssociationValue", id: 1, field: "comments", ruleKey: "_isNotLinkedTo", message: commentsLinkMessage, rule: func(lt lcTables) {
			lt.articles.Rules().AddDelete(lt.articles.Rules().IsNotLinkedTo(assoc(lt.articles, "Comments"), "", ""))
		}},
		{name: "IsLinkedToCustomField", onSave: true, id: 7, field: "custom", ruleKey: "_isLinkedTo", message: articlesLinkMessage, rule: func(lt lcTables) {
			lt.comments.Rules().AddUpdate(lt.comments.Rules().IsLinkedTo("Articles", "custom", ""))
		}},
		{name: "IsNotLinkedToCustomField", id: 1, field: "custom", ruleKey: "_isNotLinkedTo", message: commentsLinkMessage, rule: func(lt lcTables) {
			lt.articles.Rules().AddDelete(lt.articles.Rules().IsNotLinkedTo("Comments", "custom", ""))
		}},
		{name: "IsLinkedToCustomMessage", onSave: true, id: 7, field: "article", ruleKey: "_isLinkedTo", message: "custom", rule: func(lt lcTables) {
			lt.comments.Rules().AddUpdate(lt.comments.Rules().IsLinkedTo("Articles", "article", "custom"))
		}},
		{name: "IsNotLinkedToCustomMessage", id: 1, field: "comments", ruleKey: "_isNotLinkedTo", message: "custom", rule: func(lt lcTables) {
			lt.articles.Rules().AddDelete(lt.articles.Rules().IsNotLinkedTo("Comments", "comments", "custom"))
		}},
	})
}

// associationGetter is a table that looks up its associations.
type associationGetter interface {
	GetAssociation(name string) (orm.Association, error)
}

// Ports: ORM/RulesCheckerIntegrationTest::testIsLinkedToMessageWithoutI18n, ORM/RulesCheckerIntegrationTest::testIsNotLinkedToMessageWithoutI18n
// Without translation the default message is the English one, naming the
// association, on the field given.
func TestIsLinkedToDefaultMessage(t *testing.T) {
	runLinkCases(t, []linkCase{
		{name: "IsLinkedTo", onSave: true, id: 7, field: "article", ruleKey: "_isLinkedTo", message: articlesLinkMessage, rule: func(lt lcTables) {
			lt.comments.Rules().AddUpdate(lt.comments.Rules().IsLinkedTo("Articles", "article", ""))
		}},
		{name: "IsNotLinkedTo", onSave: true, id: 1, field: "articles", ruleKey: "_isNotLinkedTo", message: articlesLinkMessage, rule: func(lt lcTables) {
			lt.comments.Rules().AddUpdate(lt.comments.Rules().IsNotLinkedTo("Articles", "articles", ""))
		}},
	})
}

// A new entity (ID 0, never saved) has no row to count links for: the
// rule fails with the missing-key error, as LinkConstraint.php does when
// the entity has no primary key, rather than counting the rows WHERE
// id = 0 and letting an IsNotLinkedTo rule pass silently (REV-157).
func TestLinkConstraintNewEntityHasNoKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		lt := seedLinks(t, kind, dsn)(t)
		orm.AddHasMany(lt.articles, "Comments", lt.comments, orm.HasManyConfig{})
		for _, status := range []orm.LinkStatus{orm.LinkStatusNotLinked, orm.LinkStatusLinked} {
			rules := orm.NewTable[lcArticle](orm.TableConfig{Alias: "Articles", Connection: lt.name}).Rules()
			rules.AddDelete(orm.RuleInvoker[lcArticle]{Rule: rules.LinkConstraintRule("Comments", status)})
			_, err := rules.Check(ctx, &lcArticle{Title: "Not saved"}, orm.RulesDelete, orm.Options{"repository": lt.articles})
			want := "LinkConstraint rule on `Articles` requires all primary key values for building the counting " +
				"conditions, expected values for `(id)`, got `()`."
			if !errors.Is(err, orm.ErrLinkConstraint) || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: err = %v", status, err)
			}
		}
	})
}
