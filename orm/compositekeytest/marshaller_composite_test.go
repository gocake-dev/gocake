package compositekeytest

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormdb"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/MarshallerTest::testMergeManyCompositeKey
// PatchEntities matches existing entities by composite primary key, retaining
// the original entity pointers in their existing order.
func TestMergeManyCompositeKey(t *testing.T) {
	type link struct {
		orm.Entity
		ArticleID int
		TagID     int
	}
	table := orm.NewTable[link](orm.TableConfig{
		Alias:      "ArticlesTags",
		PrimaryKey: []string{"article_id", "tag_id"},
	})
	e0 := &link{ArticleID: 1, TagID: 2}
	e0.Clean()
	e1 := &link{ArticleID: 1, TagID: 1}
	e1.Clean()

	result, err := table.PatchEntities(context.Background(), []*link{e0, e1}, []any{
		map[string]any{"article_id": 1, "tag_id": 1},
		map[string]any{"article_id": 1, "tag_id": 2},
	})
	if err != nil {
		t.Fatalf("PatchEntities: %v", err)
	}
	if len(result) != 2 {
		t.Fatalf("len(result) = %d, want 2", len(result))
	}
	if result[0] != e0 || result[1] != e1 {
		t.Errorf("expected original entity pointers retained in order")
	}
}

// Ports: ORM/MarshallerTest::testInvalidTypesWhenLoadingAssociatedByCompositeIds
// Loading associated entities by composite _ids with non-convertible values
// reports the IDConversionError message ("Cannot convert value `foo` of type
// `string` to int").
func TestInvalidTypesWhenLoadingAssociatedByCompositeIds(t *testing.T) {
	type compComment struct {
		orm.Entity
		ID        int
		ArticleID int
		Comment   string
	}
	type compArticle struct {
		orm.Entity
		ID       int
		Title    string
		Body     string
		Comments []compComment `orm:"comments"`
	}
	articles := orm.NewTable[compArticle](orm.TableConfig{Alias: "Articles"})
	comments := orm.NewTable[compComment](orm.TableConfig{
		Alias:      "Comments",
		PrimaryKey: []string{"id", "article_id"},
	})
	orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{ForeignKey: []string{"article_id"}})

	e, err := articles.NewEntity(context.Background(), map[string]any{
		"title": "article",
		"body":  "some content",
		"comments": map[string]any{
			"_ids": []any{[]any{"foo", "bar"}},
		},
	}, orm.Associated("Comments"))
	if err != nil {
		t.Fatalf("NewEntity error: %v", err)
	}
	errs := e.FieldErrors("comments")
	if len(errs) == 0 || !strings.Contains(errs[0].Message, "Cannot convert value `foo` of type `string` to int") {
		t.Errorf("comments errors = %#v, want conversion error for `foo`", errs)
	}
}

// Ports: ORM/MarshallerTest::testMergeBelongsToManyFromIdsWithConditions, ORM/MarshallerTest::testMergeBelongsToManyFromArrayWithConditions
// Marshalling BelongsToMany associations from _ids or object arrays queries the
// target table directly without applying junction-table conditions, while still
// firing the target's Model.beforeFind event.
func TestMergeBelongsToManyWithConditions(t *testing.T) {
	type mTag struct {
		orm.Entity
		ID   int
		Name string
	}
	type mArticle struct {
		orm.Entity
		ID    int
		Title string
		Body  string
		Tags  []mTag `orm:"tags"`
	}

	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, name := ormdb.OpenDB(t, kind, dsn,
			`CREATE TABLE articles (id INTEGER PRIMARY KEY, title VARCHAR(255), body TEXT)`,
			`CREATE TABLE tags (id INTEGER PRIMARY KEY, name VARCHAR(255))`,
			`INSERT INTO tags (id, name) VALUES (1, 'tag1'), (2, 'tag2'), (3, 'tag3')`,
			`CREATE TABLE articles_tags (article_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (article_id, tag_id))`,
		)
		articles := orm.NewTable[mArticle](orm.TableConfig{Alias: "Articles", Connection: name})
		tags := orm.NewTable[mTag](orm.TableConfig{Alias: "Tags", Connection: name})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{
			Conditions: map[string]any{"ArticlesTags.article_id": 1},
		})

		// From _ids
		e1 := &mArticle{Title: "No tags", Body: "Some content here", Tags: []mTag{}}
		e1.Clean()
		if err := articles.PatchEntity(ctx, e1, map[string]any{
			"title": "Haz moar tags",
			"tags":  map[string]any{"_ids": []any{1, 2, 3}},
		}, orm.Associated("Tags")); err != nil {
			t.Fatalf("PatchEntity(_ids): %v", err)
		}
		if len(e1.Tags) != 3 || !e1.IsDirty("tags") {
			t.Errorf("e1.Tags = %+v, dirty = %v", e1.Tags, e1.IsDirty("tags"))
		}

		// From array with Model.beforeFind listener on Tags
		var beforeFindCalled bool
		tags.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[mTag], _ bool) error {
			beforeFindCalled = true
			q.Where(map[string]any{"Tags.id >=": 1})
			return nil
		})
		e2 := &mArticle{Title: "No tags", Body: "Some content here", Tags: []mTag{}}
		e2.Clean()
		if err := articles.PatchEntity(ctx, e2, map[string]any{
			"title": "Haz moar tags",
			"tags":  []any{map[string]any{"id": 1}, map[string]any{"id": 2}},
		}, orm.Associated("Tags")); err != nil {
			t.Fatalf("PatchEntity(array): %v", err)
		}
		if len(e2.Tags) != 2 || !beforeFindCalled {
			t.Errorf("len(e2.Tags) = %d, beforeFindCalled = %v", len(e2.Tags), beforeFindCalled)
		}
	})
}

// Ports: ORM/MarshallerTest::testOneWithGeospatialFields
// Marshalling geospatial column types (linestring, geometry, point, polygon)
// preserves their WKT string values.
func TestOneWithGeospatialFields(t *testing.T) {
	type geoArticle struct {
		orm.Entity
		ID          int
		GeoLine     string `orm:"geo_line"`
		GeoGeometry string `orm:"geo_geometry"`
		GeoPoint    string `orm:"geo_point"`
		GeoPolygon  string `orm:"geo_polygon"`
	}
	_, name := ormdb.OpenDB(t, "sqlite", "sqlite:///:memory:")
	articles := orm.NewTable[geoArticle](orm.TableConfig{Alias: "Articles", Connection: name})
	ts := schema.NewTableSchema("articles",
		schema.Column{Name: "id", Type: schema.TypeInteger},
		schema.Column{Name: "geo_line", Type: schema.TypeLinestring},
		schema.Column{Name: "geo_geometry", Type: schema.TypeGeometry},
		schema.Column{Name: "geo_point", Type: schema.TypePoint},
		schema.Column{Name: "geo_polygon", Type: schema.TypePolygon},
	)
	if err := articles.SetSchema(ts); err != nil {
		t.Fatalf("SetSchema: %v", err)
	}

	data := map[string]any{
		"geo_line":     "LINESTRING(0 0,1 1)",
		"geo_geometry": "GEOMETRY(15, 25)",
		"geo_point":    "POINT(10, 15)",
		"geo_polygon":  "POLYGON(0 0,6 6,6 12,12 0)",
	}
	e, err := articles.NewEntity(context.Background(), data)
	if err != nil {
		t.Fatalf("NewEntity: %v", err)
	}
	if e.GeoLine != data["geo_line"] || e.GeoGeometry != data["geo_geometry"] ||
		e.GeoPoint != data["geo_point"] || e.GeoPolygon != data["geo_polygon"] {
		t.Errorf("got %+v, want %+v", e, data)
	}
}
