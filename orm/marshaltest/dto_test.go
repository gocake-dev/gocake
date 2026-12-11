package marshaltest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// simpleArticleDTO is CakePHP's SimpleArticleDto: a nullable body.
type simpleArticleDTO struct {
	ID    int
	Title string
	Body  *string
}

// authorDTO is CakePHP's AuthorDto.
type authorDTO struct {
	ID   int
	Name string
}

// commentDTO is CakePHP's CommentDto.
type commentDTO struct {
	ID        int
	Comment   string
	ArticleID int
	UserID    int
}

// articleDTO is CakePHP's ArticleDto: a nested author and a list of
// comments.
type articleDTO struct {
	ID       int
	Title    string
	Body     *string
	Author   *authorDTO
	Comments []commentDTO
}

// articleWithDatesDTO is CakePHP's ArticleWithDatesDto.
type articleWithDatesDTO struct {
	ID       int
	Title    string
	Created  *time.Time
	Modified *time.Time
}

// articleArrayDTO is CakePHP's ArticleArrayDto, which builds itself from
// a row (createFromArray) instead of being filled by name.
type articleArrayDTO struct {
	id     int
	title  string
	body   string
	author *authorArrayDTO
}

func (a *articleArrayDTO) DecodeRow(row map[string]any) error {
	a.id, a.title = dtoInt(row["id"]), row["title"].(string)
	a.body, _ = row["body"].(string)
	if author, ok := row["author"].(map[string]any); ok {
		a.author = &authorArrayDTO{}
		return a.author.DecodeRow(author)
	}
	return nil
}

// authorArrayDTO is CakePHP's AuthorArrayDto.
type authorArrayDTO struct {
	id   int
	name string
}

func (a *authorArrayDTO) DecodeRow(row map[string]any) error {
	a.id, a.name = dtoInt(row["id"]), row["name"].(string)
	return nil
}

// dtoInt reads an id a row holds as int64, or a test gives as int.
func dtoInt(v any) int {
	if n, ok := v.(int64); ok {
		return int(n)
	}
	n, _ := v.(int)
	return n
}

// A row maps into a DTO by field name: a missing nullable field stays nil,
// keys no field names are ignored, and mapping the same type again gives
// the same result from the cached plan.
//
// Ports: ORM/DtoMapperTest::testMapSimpleDto, ORM/DtoMapperTest::testMapWithNullableField, ORM/DtoMapperTest::testMapWithExtraFields, ORM/DtoMapperTest::testCacheIsUsed
func TestMapDTOByFieldName(t *testing.T) {
	for range 2 {
		dto, err := orm.MapDTO[simpleArticleDTO](map[string]any{
			"id": int64(1), "title": "Test Article", "body": "Test Body",
			"extra_field": "ignored", "another_field": 123,
		})
		if err != nil {
			t.Fatal(err)
		}
		if dto.ID != 1 || dto.Title != "Test Article" || dto.Body == nil || *dto.Body != "Test Body" {
			t.Errorf("dto = %+v", dto)
		}
	}
	dto, err := orm.MapDTO[simpleArticleDTO](map[string]any{"id": 1, "title": "Test Article"})
	if err != nil {
		t.Fatal(err)
	}
	if dto.ID != 1 || dto.Title != "Test Article" || dto.Body != nil {
		t.Errorf("dto without body = %+v", dto)
	}
}

// Nested rows map into nested DTOs: a belongsTo row into a struct pointer
// (nil when the row is nil), a hasMany list into a slice of DTOs (empty,
// not nil, when the list is empty, and left at its zero value when the
// row has no list), so an API response built from a projection needs no
// entity.
//
// Ports: ORM/DtoMapperTest::testMapNestedDto, ORM/DtoMapperTest::testMapNestedDtoNull, ORM/DtoMapperTest::testMapCollectionOfDtos, ORM/DtoMapperTest::testMapCollectionEmpty, ORM/DtoMapperTest::testMapComplexNestedStructure, ORM/DtoMapperTest::testMapWithDefaultValue
func TestMapDTONested(t *testing.T) {
	dto, err := orm.MapDTO[articleDTO](map[string]any{
		"id": 1, "title": "Test Article", "body": "Test Body",
		"author": map[string]any{"id": 10, "name": "Jane Doe"},
		"comments": []map[string]any{
			{"id": 1, "comment": "Great article!", "article_id": 1, "user_id": 5},
			{"id": 2, "comment": "Thanks for sharing", "article_id": 1, "user_id": 6},
			{"id": 3, "comment": "Very helpful", "article_id": 1, "user_id": 7},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if dto.ID != 1 || dto.Title != "Test Article" || *dto.Body != "Test Body" {
		t.Errorf("dto = %+v", dto)
	}
	if dto.Author == nil || *dto.Author != (authorDTO{ID: 10, Name: "Jane Doe"}) {
		t.Errorf("author = %+v", dto.Author)
	}
	if len(dto.Comments) != 3 || dto.Comments[0] != (commentDTO{ID: 1, Comment: "Great article!", ArticleID: 1, UserID: 5}) ||
		dto.Comments[1].Comment != "Thanks for sharing" {
		t.Errorf("comments = %+v", dto.Comments)
	}

	// A list of rows typed []any maps the same way.
	dto, err = orm.MapDTO[articleDTO](map[string]any{"id": 1, "title": "T", "comments": []any{
		map[string]any{"id": 1, "comment": "First comment", "article_id": 1, "user_id": 1},
		map[string]any{"id": 2, "comment": "Second comment", "article_id": 1, "user_id": 2},
	}})
	if err != nil || len(dto.Comments) != 2 || dto.Comments[1].Comment != "Second comment" {
		t.Errorf("comments from []any = %+v, %v", dto.Comments, err)
	}

	dto, err = orm.MapDTO[articleDTO](map[string]any{"id": 1, "title": "T", "author": nil, "comments": []map[string]any{}})
	if err != nil || dto.Author != nil || dto.Comments == nil || len(dto.Comments) != 0 {
		t.Errorf("dto with no author and no comments = %+v, %v", dto, err)
	}
	dto, err = orm.MapDTO[articleDTO](map[string]any{"id": 1, "title": "T"})
	if err != nil || dto.Author != nil || len(dto.Comments) != 0 {
		t.Errorf("dto without the keys = %+v, %v", dto, err)
	}
}

// Dates are values, not nested DTOs: a time.Time goes into its field as
// it is, and a NULL date leaves the field nil.
//
// Ports: ORM/DtoMapperTest::testMapWithDateTimeObjects, ORM/DtoMapperTest::testMapWithNullDateTime
func TestMapDTODates(t *testing.T) {
	created := time.Date(2024, 1, 15, 10, 30, 0, 0, time.UTC)
	modified := time.Date(2024, 6, 20, 14, 45, 0, 0, time.UTC)
	dto, err := orm.MapDTO[articleWithDatesDTO](map[string]any{"id": 1, "title": "Test Article", "created": created, "modified": modified})
	if err != nil {
		t.Fatal(err)
	}
	if dto.ID != 1 || dto.Created == nil || !dto.Created.Equal(created) || dto.Modified == nil || !dto.Modified.Equal(modified) {
		t.Errorf("dto = %+v", dto)
	}
	dto, err = orm.MapDTO[articleWithDatesDTO](map[string]any{"id": 1, "title": "Test Article", "created": nil, "modified": nil})
	if err != nil || dto.Created != nil || dto.Modified != nil {
		t.Errorf("dto with NULL dates = %+v, %v", dto, err)
	}
}

// A type that decodes itself (createFromArray) is built by its DecodeRow,
// a plain one by field name, both through the same MapDTO.
//
// Ports: ORM/ResultSetFactoryTest::testGetDtoHydratorPlainDto, ORM/ResultSetFactoryTest::testGetDtoHydratorCreateFromArray, ORM/ResultSetFactoryTest::testHydrateDto
func TestMapDTOHydrators(t *testing.T) {
	plain, err := orm.MapDTO[simpleArticleDTO](map[string]any{"id": 3, "title": "Hydrate Test", "body": "Body"})
	if err != nil || plain.ID != 3 || plain.Title != "Hydrate Test" {
		t.Errorf("plain = %+v, %v", plain, err)
	}
	decoded, err := orm.MapDTO[articleArrayDTO](map[string]any{"id": 2, "title": "Test 2", "body": "Body 2"})
	if err != nil || decoded.id != 2 || decoded.title != "Test 2" || decoded.body != "Body 2" || decoded.author != nil {
		t.Errorf("decoded = %+v, %v", decoded, err)
	}
}

// A value that cannot go into its field is an error naming the field, as
// PHP's TypeError, not a silently zero field.
func TestMapDTOTypeErrors(t *testing.T) {
	for _, row := range []map[string]any{
		{"id": "one", "title": "T"},
		{"id": 1, "title": 5},
		{"id": 1, "title": "T", "author": "nobody"},
		{"id": 1, "title": "T", "comments": "none"},
		{"id": 1, "title": "T", "comments": []any{"x"}},
		{"id": 1.5, "title": "T"},
	} {
		if _, err := orm.MapDTO[articleDTO](row); err == nil || !strings.Contains(err.Error(), "articleDTO") {
			t.Errorf("MapDTO(%v) error = %v, want one naming the DTO", row, err)
		}
	}
	type small struct{ N int8 }
	if _, err := orm.MapDTO[small](map[string]any{"n": int64(300)}); err == nil || !strings.Contains(err.Error(), "overflows") {
		t.Errorf("an int64 too large for int8: error = %v", err)
	}
	if _, err := orm.MapDTO[int](map[string]any{"n": 1}); err == nil {
		t.Error("a DTO that is not a struct mapped without error")
	}
}

// dtoArticle is an article entity with its author and comments.
type dtoArticle struct {
	orm.Entity
	ID        int
	AuthorID  *int
	Title     string
	Body      string
	Published string
	Author    *ormtest.JoinAuthor
	Comments  []ormtest.JoinComment
}

// dtoTables returns the fixture's articles with Authors and Comments.
func dtoTables(t *testing.T, kind, dsn string) (*orm.Table[dtoArticle], ormtest.JoinTables) {
	t.Helper()
	jt := ormtest.SeedJoins(t, kind, dsn)
	articles := orm.NewTable[dtoArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: jt.Name})
	orm.AddBelongsTo(articles, "Authors", jt.Authors, orm.BelongsToConfig{})
	orm.AddHasMany(articles, "Comments", jt.Comments, orm.HasManyConfig{})
	return articles, jt
}

// A query projected into a DTO returns DTOs instead of entities, from a
// plain DTO or one that decodes itself: a read-only listing gets exactly
// the fields it shows.
//
// Ports: ORM/ResultSetFactoryTest::testProjectAsSimpleDto, ORM/ResultSetFactoryTest::testProjectAsMultipleResults, ORM/ResultSetFactoryTest::testProjectAsWithCreateFromArray
func TestProjectAs(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles, _ := dtoTables(t, kind, dsn)
		ctx := context.Background()
		first, err := orm.ProjectAs[simpleArticleDTO](articles.Find().Where(map[string]any{"id": 1})).First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if first == nil || first.ID != 1 || first.Title != "First Article" || first.Body == nil || *first.Body != "First Article Body" {
			t.Errorf("first = %+v", first)
		}

		all, err := orm.ProjectAs[simpleArticleDTO](articles.Find().OrderByAsc("id")).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(all) != 3 || all[2].Title != "Third Article" {
			t.Errorf("all = %+v", all)
		}

		decoded, err := orm.ProjectAs[articleArrayDTO](articles.Find().Where(map[string]any{"id": 1})).First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if decoded == nil || decoded.id != 1 || decoded.title != "First Article" || decoded.body != "First Article Body" {
			t.Errorf("decoded = %+v", decoded)
		}

		none, err := orm.ProjectAs[simpleArticleDTO](articles.Find().Where(map[string]any{"id": 99})).First(ctx)
		if err != nil || none != nil {
			t.Errorf("First with no row = %+v, %v", none, err)
		}
	})
}

// Contained associations project into nested DTOs: the belongsTo author
// into a struct, the hasMany comments into a slice of DTOs.
//
// Ports: ORM/ResultSetFactoryTest::testProjectAsWithBelongsTo, ORM/ResultSetFactoryTest::testProjectAsWithHasMany, ORM/ResultSetFactoryTest::testProjectAsCreateFromArrayWithBelongsTo
func TestProjectAsContained(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles, _ := dtoTables(t, kind, dsn)
		ctx := context.Background()
		find := func() *orm.Query[dtoArticle] {
			return articles.Find().Contain("Authors", "Comments").Where(map[string]any{"Articles.id": 1})
		}
		dto, err := orm.ProjectAs[articleDTO](find()).First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if dto == nil || dto.ID != 1 || dto.Title != "First Article" || dto.Author == nil || dto.Author.Name != "mariano" {
			t.Fatalf("dto = %+v", dto)
		}
		if len(dto.Comments) != 1 || dto.Comments[0] != (commentDTO{ID: 1, Comment: "First Comment for First Article", ArticleID: 1, UserID: 2}) {
			t.Errorf("comments = %+v", dto.Comments)
		}

		decoded, err := orm.ProjectAs[articleArrayDTO](find()).First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if decoded == nil || decoded.id != 1 || decoded.author == nil || decoded.author.name != "mariano" {
			t.Errorf("decoded = %+v", decoded)
		}
	})
}

// With the authors and comments gone, the projected author is nil and the
// comments an empty list, as the entity's would be.
//
// Ports: ORM/ResultSetFactoryTest::testProjectAsWithNullBelongsTo, ORM/ResultSetFactoryTest::testProjectAsWithEmptyHasMany, ORM/ResultSetFactoryTest::testProjectAsCreateFromArrayWithNullBelongsTo
func TestProjectAsMissingContained(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles, jt := dtoTables(t, kind, dsn)
		ctx := context.Background()
		if _, err := jt.Authors.DeleteAll(ctx, map[string]any{}); err != nil {
			t.Fatal(err)
		}
		if _, err := jt.Comments.DeleteAll(ctx, map[string]any{}); err != nil {
			t.Fatal(err)
		}
		find := func() *orm.Query[dtoArticle] {
			return articles.Find().Contain("Authors", "Comments").Where(map[string]any{"Articles.id": 1})
		}
		dto, err := orm.ProjectAs[articleDTO](find()).First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if dto == nil || dto.Author != nil || dto.Comments == nil || len(dto.Comments) != 0 {
			t.Errorf("dto = %+v, want no author and an empty comment list", dto)
		}
		decoded, err := orm.ProjectAs[articleArrayDTO](find()).First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if decoded == nil || decoded.id != 1 || decoded.author != nil {
			t.Errorf("decoded = %+v", decoded)
		}
	})
}

// Integers cross between signed and unsigned fields when they fit, and a
// negative value for an unsigned field is an error.
func TestMapDTOIntegerWidths(t *testing.T) {
	type widths struct {
		U uint16
		I int32
		F float64
	}
	got, err := orm.MapDTO[widths](map[string]any{"u": int64(7), "i": uint64(9), "f": int64(3)})
	if err != nil || got != (widths{U: 7, I: 9, F: 3}) {
		t.Errorf("widths = %+v, %v", got, err)
	}
	for _, row := range []map[string]any{{"u": int64(-1)}, {"u": int64(70000)}, {"i": uint64(1 << 63)}, {"i": uint64(1 << 40)}} {
		if _, err := orm.MapDTO[widths](row); err == nil || !strings.Contains(err.Error(), "overflows") {
			t.Errorf("MapDTO(%v) error = %v, want an overflow", row, err)
		}
	}
}
