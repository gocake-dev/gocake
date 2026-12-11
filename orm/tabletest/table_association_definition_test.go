package tabletest

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// adDate, adUser, adProfile, adAuthor, adArticle and adTag are tables
// without a connection, holding the properties TableTest's association
// definitions name.
type adDate struct {
	orm.Entity
	ID     int
	FakeID int
	User   *adUser
}

type adUser struct {
	orm.Entity
	ID      int
	Profile *adProfile
}

type adProfile struct {
	orm.Entity
	ID     int
	UserID int
}

type adAuthor struct {
	orm.Entity
	ID      int
	Article []adArticle
	Tag     []adTag
}

type adArticle struct {
	orm.Entity
	ID       int
	AuthorID int
}

type adTag struct {
	orm.Entity
	ID   int
	Name string
}

// Ports: ORM/TableTest::testBelongsTo, ORM/TableTest::testHasOne
// The to-one definitions keep the name, foreign key and conditions they
// are given (a hasOne's key defaulting to the source's alias
// singularized), are found again by name on the source, and know their
// source: joins and saves are built from exactly these values.
func TestTableDefinesToOneAssociations(t *testing.T) {
	dates := orm.NewTable[adDate](orm.TableConfig{Table: "dates"})
	users := orm.NewTable[adUser](orm.TableConfig{Table: "users"})
	belongs := orm.AddBelongsTo(dates, "user", users, orm.BelongsToConfig{
		ForeignKey: []string{"fake_id"}, Conditions: map[string]any{"a": "b"},
	})
	if got, err := dates.GetAssociation("user"); err != nil || got != orm.Association(belongs) {
		t.Errorf("GetAssociation(user) = %v, %v; want the belongsTo", got, err)
	}
	if belongs.Name() != "user" || !slices.Equal(belongs.ForeignKey(), []string{"fake_id"}) || belongs.Source() != dates || belongs.Type() != orm.ManyToOne {
		t.Errorf("belongsTo = %q %q %v %v", belongs.Name(), belongs.ForeignKey(), belongs.Source() == dates, belongs.Type())
	}
	if !reflect.DeepEqual(belongs.Config().Conditions, map[string]any{"a": "b"}) {
		t.Errorf("belongsTo conditions = %v", belongs.Config().Conditions)
	}

	profiles := orm.NewTable[adProfile](orm.TableConfig{Table: "profiles"})
	one := orm.AddHasOne(users, "profile", profiles, orm.HasOneConfig{Conditions: map[string]any{"b": "c"}})
	if got, err := users.GetAssociation("profile"); err != nil || got != orm.Association(one) {
		t.Errorf("GetAssociation(profile) = %v, %v; want the hasOne", got, err)
	}
	if one.Name() != "profile" || !slices.Equal(one.ForeignKey(), []string{"user_id"}) || one.Source() != users || one.Type() != orm.OneToOne {
		t.Errorf("hasOne = %q %q %v %v", one.Name(), one.ForeignKey(), one.Source() == users, one.Type())
	}
	if !reflect.DeepEqual(one.Config().Conditions, map[string]any{"b": "c"}) {
		t.Errorf("hasOne conditions = %v", one.Config().Conditions)
	}
}

// Ports: ORM/TableTest::testHasMany, ORM/TableTest::testBelongsToMany
// The to-many definitions keep their conditions and sort, the foreign key
// defaults to the source table singularized, and a belongsToMany keeps
// the junction table it is given: Contain and the link saves read them.
func TestTableDefinesToManyAssociations(t *testing.T) {
	authors := orm.NewTable[adAuthor](orm.TableConfig{Table: "authors"})
	articles := orm.NewTable[adArticle](orm.TableConfig{Table: "articles"})
	many := orm.AddHasMany(authors, "article", articles, orm.HasManyConfig{
		Conditions: map[string]any{"b": "c"}, Sort: map[string]string{"foo": "asc"},
	})
	if got, err := authors.GetAssociation("article"); err != nil || got != orm.Association(many) {
		t.Errorf("GetAssociation(article) = %v, %v; want the hasMany", got, err)
	}
	if many.Name() != "article" || !slices.Equal(many.ForeignKey(), []string{"author_id"}) || many.Source() != authors || many.Type() != orm.OneToMany {
		t.Errorf("hasMany = %q %q %v %v", many.Name(), many.ForeignKey(), many.Source() == authors, many.Type())
	}
	if c := many.Config(); !reflect.DeepEqual(c.Conditions, map[string]any{"b": "c"}) || !reflect.DeepEqual(c.Sort, map[string]string{"foo": "asc"}) {
		t.Errorf("hasMany conditions %v sort %v", c.Conditions, c.Sort)
	}

	tags := orm.NewTable[adTag](orm.TableConfig{Table: "tags"})
	btm := orm.AddBelongsToMany(authors, "tag", tags, orm.BelongsToManyConfig{
		ForeignKey: "thing_id", JoinTable: "things_tags",
		Conditions: map[string]any{"b": "c"}, Sort: map[string]string{"foo": "asc"},
	})
	if got, err := authors.GetAssociation("tag"); err != nil || got != orm.Association(btm) {
		t.Errorf("GetAssociation(tag) = %v, %v; want the belongsToMany", got, err)
	}
	if btm.Name() != "tag" || !slices.Equal(btm.ForeignKey(), []string{"thing_id"}) || btm.Source() != authors || btm.JunctionTable() != "things_tags" {
		t.Errorf("belongsToMany = %q %q %v %q", btm.Name(), btm.ForeignKey(), btm.Source() == authors, btm.JunctionTable())
	}
	if c := btm.Config(); !reflect.DeepEqual(c.Conditions, map[string]any{"b": "c"}) || !reflect.DeepEqual(c.Sort, map[string]string{"foo": "asc"}) {
		t.Errorf("belongsToMany conditions %v sort %v", c.Conditions, c.Sort)
	}
}

// adMember, adCategory and adComment hold a hasMany named Comments each.
type adMember struct {
	orm.Entity
	ID       int
	Comments []adComment
}

type adComment struct {
	orm.Entity
	ID        int
	UserID    int
	ArticleID int
}

type adPluginComment struct {
	orm.Entity
	ID         int
	CategoryID int
	Comment    string
}

type adCategoryRef struct {
	orm.Entity
	ID       int
	Comments []adPluginComment
}

// Ports: ORM/TableTest::testNoneUniqueAssociationsSameClass
// One association name on several tables is several associations: each
// source's Comments reaches the target it was given, so that one table's
// definition never leaks into another's.
func TestSameAssociationNameOnSeveralTables(t *testing.T) {
	users := orm.NewTable[adMember](orm.TableConfig{Table: "users"})
	articles := orm.NewTable[adMember](orm.TableConfig{Table: "articles"})
	categories := orm.NewTable[adCategoryRef](orm.TableConfig{Table: "categories"})
	comments := orm.NewTable[adComment](orm.TableConfig{Table: "comments"})
	pluginComments := orm.NewTable[adPluginComment](orm.TableConfig{Alias: "Comments", Table: "comments", RegistryAlias: "TestPlugin.Comments"})
	orm.AddHasMany(users, "Comments", comments, orm.HasManyConfig{})
	orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{})
	orm.AddHasMany(categories, "Comments", pluginComments, orm.HasManyConfig{})
	for _, c := range []struct {
		source orm.AnyTable
		want   orm.AnyTable
	}{{users, comments}, {articles, comments}, {categories, pluginComments}} {
		a, err := c.source.GetAssociation("Comments")
		if err != nil || a.TargetTable() != c.want {
			t.Errorf("%s.Comments target = %v, want %s", c.source.TableName(), a, c.want.Alias())
		}
	}
}

// adCategory is CakePHP's Categories fixture with its parent and children.
type adCategory struct {
	orm.Entity
	ID       int
	ParentID int
	Name     string
	Parent   *adCategory
	Children []adCategory
}

// adArticleComments is the Articles fixture with two hasMany of Comments.
type adArticleComments struct {
	orm.Entity
	ID                int
	Title             string
	Comments          []ormtest.LiComment
	UnaprovedComments []ormtest.LiComment
}

// Ports: ORM/TableTest::testSelfJoinAssociations
// A table associated with itself twice (a tree's parent and children)
// reads each side under its own alias, so that the joined parent and the
// children found by a second query do not mix with the row itself.
func TestSelfJoinAssociations(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.Connect(t, kind, dsn)
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		for _, stmt := range []string{
			"CREATE TABLE categories (id " + pk + ", parent_id INTEGER NOT NULL, name VARCHAR(255) NOT NULL)",
			"INSERT INTO categories (parent_id, name) VALUES (0, 'Category 1'), (1, 'Category 1.1'), (1, 'Category 1.2'), " +
				"(0, 'Category 2'), (0, 'Category 3'), (5, 'Category 3.1'), (2, 'Category 1.1.1'), (2, 'Category 1.1.2')",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		categories := orm.NewTable[adCategory](orm.TableConfig{Alias: "Categories", Connection: name})
		children := orm.NewTable[adCategory](orm.TableConfig{Alias: "Children", Table: "categories", Connection: name})
		parent := orm.NewTable[adCategory](orm.TableConfig{Alias: "Parent", Table: "categories", Connection: name})
		kids := orm.AddHasMany(categories, "Children", children, orm.HasManyConfig{ForeignKey: []string{"parent_id"}, Sort: "Children.id"})
		up := orm.AddBelongsTo(categories, "Parent", parent, orm.BelongsToConfig{})
		if kids.Target().TableName() != "categories" || up.Target().TableName() != "categories" || kids.Target().Alias() != "Children" || up.Target().Alias() != "Parent" {
			t.Errorf("targets %s/%s and %s/%s", kids.Target().TableName(), kids.Target().Alias(), up.Target().TableName(), up.Target().Alias())
		}
		fields := []string{"id", "parent_id", "name"}
		got, err := categories.Find().
			Select("Categories.id", "Categories.parent_id", "Categories.name").
			ContainWithOptions("Children", orm.ContainOptions{Fields: fields}).
			ContainWithOptions("Parent", orm.ContainOptions{Fields: fields}).
			Where(map[string]any{"Categories.id": 2}).
			FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got.ID != 2 || got.ParentID != 1 || got.Name != "Category 1.1" {
			t.Errorf("category = %d %d %q", got.ID, got.ParentID, got.Name)
		}
		if p := got.Parent; p == nil || p.ID != 1 || p.ParentID != 0 || p.Name != "Category 1" {
			t.Errorf("parent = %+v, want Category 1", p)
		}
		var kidNames []string
		for _, k := range got.Children {
			if k.ParentID != 2 {
				t.Errorf("child %d has parent %d", k.ID, k.ParentID)
			}
			kidNames = append(kidNames, k.Name)
		}
		if !slices.Equal(kidNames, []string{"Category 1.1.1", "Category 1.1.2"}) || got.Children[0].ID != 7 || got.Children[1].ID != 8 {
			t.Errorf("children = %v", kidNames)
		}
	})
}

// Ports: ORM/TableTest::testHasManyWithClassName
// Two hasMany of one target table, told apart by their conditions and
// properties, each fill only their own property: an article's approved
// and unapproved comments are read side by side.
func TestHasManySameTargetTwice(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedLoadInto(t, kind, dsn)
		name := tables.Conn
		articles := orm.NewTable[adArticleComments](orm.TableConfig{Alias: "Articles", Connection: name})
		comments := orm.NewTable[ormtest.LiComment](orm.TableConfig{Alias: "Comments", Connection: name})
		unapproved := orm.NewTable[ormtest.LiComment](orm.TableConfig{Alias: "UnapprovedComments", Table: "comments", Connection: name})
		orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{Conditions: map[string]any{"published": "Y"}, Sort: "Comments.id"})
		orm.AddHasMany(articles, "UnapprovedComments", unapproved, orm.HasManyConfig{
			Conditions: map[string]any{"published": "N"}, Property: "unaproved_comments", Sort: "UnapprovedComments.id",
		})
		fields := []string{"id", "article_id", "comment"}
		got, err := articles.Find().Select("id", "title").
			ContainWithOptions("Comments", orm.ContainOptions{Fields: fields}).
			ContainWithOptions("UnapprovedComments", orm.ContainOptions{Fields: fields}).
			Where(map[string]any{"id": 1}).
			FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		texts := func(cs []ormtest.LiComment) []string {
			var out []string
			for _, c := range cs {
				if c.ArticleID != 1 {
					t.Errorf("comment %d of article %d", c.ID, c.ArticleID)
				}
				out = append(out, c.Comment)
			}
			return out
		}
		if got.ID != 1 || got.Title != "First Article" {
			t.Errorf("article = %d %q", got.ID, got.Title)
		}
		if g := texts(got.UnaprovedComments); !slices.Equal(g, []string{"Fourth Comment for First Article"}) {
			t.Errorf("unapproved = %q", g)
		}
		want := []string{"First Comment for First Article", "Second Comment for First Article", "Third Comment for First Article"}
		if g := texts(got.Comments); !slices.Equal(g, want) {
			t.Errorf("comments = %q, want %q", g, want)
		}
	})
}

// Ports: ORM/TableTest::testBelongsToManyIntegration
// Appending a new tag to an article's contained tags and saving the
// article inserts the tag and links it, and the saved tag carries its
// junction row: the way an application adds one link to a list.
func TestBelongsToManyAppendNewTag(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedLoadInto(t, kind, dsn)
		name := tables.Conn
		links := orm.NewTable[btLink](orm.TableConfig{Alias: "ArticlesTags", Connection: name, PrimaryKey: []string{"article_id", "tag_id"}})
		articles := orm.NewTable[btArticle](orm.TableConfig{Alias: "Articles", Connection: name})
		tags := orm.NewTable[btTag](orm.TableConfig{Alias: "Tags", Connection: name})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{Through: links, Sort: "Tags.id"})
		article, err := articles.Find().Where(map[string]any{"id": 1}).Contain("Tags").FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(article.Tags) == 0 {
			t.Fatal("article 1 has no tags")
		}
		article.Tags = append(article.Tags, btTag{Name: "Something New"})
		article.SetDirty("tags", true)
		if ok, err := articles.Save(ctx, article); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if len(article.Tags) != 3 {
			t.Fatalf("tags = %d, want 3", len(article.Tags))
		}
		added := article.Tags[2]
		if tags.IsNew(&added) || added.ID != 4 {
			t.Errorf("new tag id %d new %v, want stored as 4", added.ID, tags.IsNew(&added))
		}
		if j := added.JoinData; j == nil || j.ArticleID != 1 || j.TagID != 4 {
			t.Errorf("new tag's _joinData = %+v, want article 1, tag 4", j)
		}
	})
}

// btArticle, btTag and btLink are the Articles and Tags fixtures with
// the articles_tags junction row of each tag.
type btArticle struct {
	orm.Entity
	ID    int
	Title string
	Tags  []btTag
}

type btTag struct {
	orm.Entity
	ID       int
	Name     string
	JoinData *btLink `orm:"_joinData"`
}

type btLink struct {
	orm.Entity
	ArticleID int
	TagID     int
}

// ptArticle, ptTag and ptTagged are the Articles and Tags fixtures linked
// through polymorphic_tagged, a junction shared by several source models.
type ptArticle struct {
	orm.Entity
	ID    int
	Title string
	Tags  []ptTag
}

type ptTag struct {
	orm.Entity
	ID       int
	Name     string
	JoinData *ptTagged `orm:"_joinData"`
}

type ptTagged struct {
	orm.Entity
	ID           int
	TagID        int
	ForeignKey   int
	ForeignModel string
	Position     *int
}

// Ports: ORM/TableTest::testPolymorphicBelongsToManySave
// A junction shared by several models (foreign_model tells them apart)
// is read through the association's junction conditions when a save
// decides which links to keep: the Posts row with the same keys is left
// alone, the article's own row is updated and the new link inserted.
func TestPolymorphicBelongsToManySave(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedLoadInto(t, kind, dsn)
		name := tables.Conn
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		for _, stmt := range []string{
			"CREATE TABLE polymorphic_tagged (id " + pk + ", tag_id INTEGER NOT NULL, foreign_key INTEGER NOT NULL, foreign_model VARCHAR(255) NOT NULL, position INTEGER NULL)",
			"INSERT INTO polymorphic_tagged (tag_id, foreign_key, foreign_model, position) VALUES (1, 1, 'Posts', 1), (1, 1, 'Articles', 1)",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		tagged := orm.NewTable[ptTagged](orm.TableConfig{Alias: "PolymorphicTagged", Table: "polymorphic_tagged", Connection: name})
		articles := orm.NewTable[ptArticle](orm.TableConfig{Alias: "Articles", Connection: name})
		tags := orm.NewTable[ptTag](orm.TableConfig{Alias: "Tags", Connection: name})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{
			Through: tagged, ForeignKey: "foreign_key",
			Conditions: map[string]any{"PolymorphicTagged.foreign_model": "Articles"},
			Sort:       map[string]string{"PolymorphicTagged.position": "ASC"},
		})
		entity, err := articles.Get(ctx, 1, orm.GetOptions{Options: orm.FindOptions{Contain: []string{"Tags"}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := articles.PatchEntity(ctx, entity, map[string]any{
			"id": 1,
			"tags": []any{
				map[string]any{"id": 1, "_joinData": map[string]any{"id": 2, "foreign_model": "Articles", "position": 2}},
				map[string]any{"id": 2, "_joinData": map[string]any{"foreign_model": "Articles", "position": 1}},
			},
		}, orm.Associated("Tags._joinData")); err != nil {
			t.Fatal(err)
		}
		if ok, err := articles.Save(ctx, entity); err != nil || !ok {
			t.Fatal(ok, err)
		}
		rows, err := tagged.Find().OrderByAsc("id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		type row struct {
			id, tag, key int
			model        string
			position     int
		}
		var got []row
		for _, r := range rows {
			p := -1
			if r.Position != nil {
				p = *r.Position
			}
			got = append(got, row{r.ID, r.TagID, r.ForeignKey, r.ForeignModel, p})
		}
		want := []row{{1, 1, 1, "Posts", 1}, {2, 1, 1, "Articles", 2}, {3, 2, 1, "Articles", 1}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("polymorphic_tagged = %+v, want %+v", got, want)
		}
	})
}
