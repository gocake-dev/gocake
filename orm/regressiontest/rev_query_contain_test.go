package regressiontest

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// REV-121 #1: cyclic Union / Intersect queries return an error instead of
// recursing until a stack overflow.
func TestCyclicUnionReturnsError(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)

		q := authors.Find()
		q.Union(q)
		if _, err := q.All(ctx); err == nil || !strings.Contains(err.Error(), "cyclic") {
			t.Errorf("q.Union(q) err = %v; want cyclic error", err)
		}

		a := authors.Find()
		b := authors.Find()
		a.Union(b)
		b.Union(a)
		if _, err := a.All(ctx); err == nil || !strings.Contains(err.Error(), "cyclic") {
			t.Errorf("a.Union(b); b.Union(a) err = %v; want cyclic error", err)
		}
	})
}

// REV-121 #2 & REV-151 #1: Table.Get accepts typed slices ([]int, []string)
// as key lists: wrong length returns InvalidPrimaryKeyError, matching
// length finds the row on both single-key and composite-key tables.
func TestGetWithTypedSliceKeys(t *testing.T) {
	t.Run("single", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			authors := ormtest.SeedAuthors(t, kind, dsn)

			// Single-element typed slice finds the row on a single-key table.
			got, err := authors.Get(ctx, []string{"1"})
			if err != nil || got.ID != 1 {
				t.Fatalf("Get([]string{\"1\"}) = %+v, %v", got, err)
			}
			// Wrong-length typed slice gives InvalidPrimaryKeyError.
			var badKey *datasource.InvalidPrimaryKeyError
			if _, err := authors.Get(ctx, []int{1, 2}); !errors.As(err, &badKey) {
				t.Errorf("Get([]int{1,2}) on single-key table = %v; want InvalidPrimaryKeyError", err)
			}
		})
	})

	t.Run("composite", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			var badKey *datasource.InvalidPrimaryKeyError
			// Composite-key table accepts typed []int{1, 1}.
			_, siteAuthors, _ := ormtest.SeedCompositeKeys(t, kind, dsn)
			sa, err := siteAuthors.Get(ctx, []int{1, 1})
			if err != nil || sa.ID != 1 || sa.SiteID != 1 {
				t.Fatalf("composite Get([]int{1,1}) = %+v, %v", sa, err)
			}
			if _, err := siteAuthors.Get(ctx, []int{1}); !errors.As(err, &badKey) {
				t.Errorf("composite Get([]int{1}) = %v; want InvalidPrimaryKeyError", err)
			}
		})
	})
}

// REV-121 #4: SetResult followed by All returns the set result without
// reading the cache or firing Model.beforeFind.
func TestSetResultBeforeAllSkipsCacheAndBeforeFind(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)

		cacheName := "rev121_cache"
		if err := cache.SetConfig(cacheName, cache.Config{Engine: cache.NewArrayEngine(0)}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cache.Drop(cacheName) })
		_ = cache.Write(ctx, "k", []ormtest.Author{{ID: 99, Name: "FromCache"}}, cacheName)

		beforeFindCalls := 0
		authors.OnBeforeFind(func(context.Context, *event.Event, *orm.Query[ormtest.Author], bool) error {
			beforeFindCalls++
			return nil
		})

		q := authors.Find().
			Cache(&datasource.QueryCacher{Key: "k", Config: cacheName}).
			SetResult([]ormtest.Author{{ID: 7, Name: "Preset"}})
		rows, err := q.All(ctx)
		if err != nil || len(rows) != 1 || rows[0].ID != 7 {
			t.Fatalf("All = %+v, %v; want ID 7", rows, err)
		}
		if beforeFindCalls != 0 {
			t.Errorf("beforeFind called %d times, want 0", beforeFindCalls)
		}
	})
}

// REV-121 #5 & REV-95 #9: Exists selects 1 with LIMIT 1 unhydrated and
// accepts conditions in any form Where takes (map, string, Expression, func).
func TestExistsSelectsOneUnhydratedAndTakesWhereConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors, name := ormtest.SeedAuthorsOn(t, kind, dsn)
		_, _ = authors.Schema(ctx)

		lines := logAllQueries(t, name)
		ok, err := authors.Exists(ctx, func(exp, _ *database.QueryExpression) any {
			return exp.Eq("Authors.name", "mariano")
		})
		if err != nil || !ok {
			t.Fatalf("Exists(ConditionsFunc) = %v, %v; want true", ok, err)
		}
		gotLines := lines()
		if len(gotLines) == 0 {
			t.Fatal("expected SQL query")
		}
		sqlText := strings.ToUpper(gotLines[len(gotLines)-1])
		if !strings.Contains(sqlText, "1") || !strings.Contains(sqlText, "LIMIT 1") {
			t.Errorf("Exists SQL = %s; want SELECT 1 ... LIMIT 1", sqlText)
		}
		if strings.Contains(sqlText, "AUTHORS__NAME") {
			t.Errorf("Exists should not select entity columns: %s", sqlText)
		}

		// String condition and nil (matches any row).
		if ok, err := authors.Exists(ctx, "id = 9999"); err != nil || ok {
			t.Errorf("Exists(string false) = %v, %v; want false", ok, err)
		}
		if ok, err := authors.Exists(ctx, nil); err != nil || !ok {
			t.Errorf("Exists(nil) = %v, %v; want true", ok, err)
		}
	})
}

// REV-121 #6: results casting mode (DisableResultsCasting /
// EnableResultsCasting / ResultsCastingEnabled) is exposed on Query and
// AnyQuery and inherited by contained queries.
func TestSelectLoaderAssociationsInheritResultsCastingMode(t *testing.T) {
	t.Run("inheritance", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			_, connName := seedRegressionDB(t, kind, dsn)
			articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
			comments := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
			tags := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
			orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{Property: "comments"})
			orm.AddBelongsTo(comments, "Articles", articles, orm.BelongsToConfig{
				Property: "article", ForeignKey: []string{"article_id"}, Strategy: orm.StrategySelect,
			})
			orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{
				Property: "tags", JoinTable: "articles_tags", ForeignKey: "article_id", TargetForeignKey: "tag_id",
			})
			orm.AddBelongsToMany(tags, "Articles", articles, orm.BelongsToManyConfig{
				Property: "articles", JoinTable: "articles_tags", ForeignKey: "tag_id", TargetForeignKey: "article_id",
			})

			var seen [4]bool
			var ran [4]bool
			row, err := articles.Find().
				ContainWith("Comments", func(q orm.AnyQuery) orm.AnyQuery {
					ran[0], seen[0] = true, q.ResultsCastingEnabled()
					return q
				}).
				ContainWith("Comments.Articles", func(q orm.AnyQuery) orm.AnyQuery {
					ran[1], seen[1] = true, q.ResultsCastingEnabled()
					return q
				}).
				ContainWith("Comments.Articles.Tags", func(q orm.AnyQuery) orm.AnyQuery {
					ran[2], seen[2] = true, q.ResultsCastingEnabled()
					return q.EnableResultsCasting()
				}).
				ContainWith("Comments.Articles.Tags.Articles", func(q orm.AnyQuery) orm.AnyQuery {
					ran[3], seen[3] = true, q.ResultsCastingEnabled()
					return q
				}).
				DisableResultsCasting().
				FirstRowOrFail(ctx)
			if err != nil {
				t.Fatalf("FirstRowOrFail = %v", err)
			}
			if row == nil {
				t.Fatal("expected row")
			}
			if !ran[0] || !ran[1] || !ran[2] || !ran[3] {
				t.Fatalf("not all builders ran: %v", ran)
			}
			if seen[0] || seen[1] || seen[2] || !seen[3] {
				t.Errorf("ResultsCastingEnabled inheritance = %v; want [false false false true]", seen)
			}
		})
	})

	t.Run("raw_rows", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			// Verify DisableResultsCasting skips column type conversion on AllRows.
			name := ormtest.CreateTable(t, kind, dsn, "payload TEXT", "raw_cast_items")
			type rawItem struct {
				orm.Entity
				ID      int
				Payload map[string]any
			}
			tbl := orm.NewTable[rawItem](orm.TableConfig{Alias: "RawCastItems", Table: "raw_cast_items", Connection: name})
			s, err := tbl.Schema(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetColumnType("payload", "json"); err != nil {
				t.Fatal(err)
			}
			if err := tbl.SetSchema(s); err != nil {
				t.Fatal(err)
			}
			if ok, err := tbl.Save(ctx, &rawItem{Payload: map[string]any{"k": "v"}}); err != nil || !ok {
				t.Fatalf("Save = %v, %v", ok, err)
			}
			castRows, err := tbl.Find().AllRows(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := castRows[0]["payload"].(map[string]any); !ok {
				t.Errorf("with casting enabled, payload = %T, want map[string]any", castRows[0]["payload"])
			}
			rawRows, err := tbl.Find().DisableResultsCasting().AllRows(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := rawRows[0]["payload"].(string); !ok {
				t.Errorf("with DisableResultsCasting, payload = %T, want raw string", rawRows[0]["payload"])
			}
		})
	})
}

// REV-122 #1: HasOne read with StrategySelect keeps the last target per
// key as SelectLoader's resultMap does.
func TestHasOneSelectStrategyLastRowWins(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors, bios, _ := ormtest.SeedWriters(t, kind, dsn)
		orm.AddHasOne(authors, "Bios", bios, orm.HasOneConfig{
			Property: "bio", ForeignKey: []string{"author_id"}, Strategy: orm.StrategySelect,
		})
		// Author 2 already has a bio; insert a second bio for author 2.
		a2ID := 2
		if ok, err := bios.Save(ctx, &ormtest.Bio{AuthorID: &a2ID, Body: "second-bio"}); err != nil || !ok {
			t.Fatalf("Save second bio = %v, %v", ok, err)
		}
		got, err := authors.Find().
			Where(map[string]any{"Authors.id": 2}).
			ContainWith("Bios", func(q orm.AnyQuery) orm.AnyQuery {
				return q.OrderByAsc("Bios.id")
			}).
			FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got.Bio == nil || got.Bio.Body != "second-bio" {
			t.Errorf("HasOne select bio = %+v; want last row 'second-bio'", got.Bio)
		}
	})
}

// REV-122 #2: Formatters added by a Matching builder or by the target's
// beforeFind run on the _matchingData entities.
func TestMatchingFormattersRunOnMatchingData(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, connName := seedRegressionDB(t, kind, dsn)
		articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		authors := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{Property: "author", ForeignKey: []string{"author_id"}})

		authors.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[Author], _ bool) error {
			q.FormatResults(func(rows []Author, _ orm.AnyQuery) []Author {
				for i := range rows {
					if rows[i].Name != nil {
						s := *rows[i].Name + "[bf]"
						rows[i].Name = &s
					}
				}
				return rows
			}, orm.FormatAppend)
			return nil
		})

		rows, err := articles.Find().Matching("Authors", func(q orm.AnyQuery) orm.AnyQuery {
			if aq, ok := orm.QueryOf[Author](q); ok {
				aq.FormatResults(func(list []Author, _ orm.AnyQuery) []Author {
					for i := range list {
						if list[i].Name != nil {
							s := *list[i].Name + "[builder]"
							list[i].Name = &s
						}
					}
					return list
				}, orm.FormatAppend)
			}
			return q
		}).OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatalf("Matching = %v", err)
		}
		if len(rows) == 0 || rows[0].Matching.Authors == nil || rows[0].Matching.Authors.Name == nil {
			t.Fatalf("missing _matchingData.Authors: %+v", rows)
		}
		got := *rows[0].Matching.Authors.Name
		if !strings.HasSuffix(got, "[builder][bf]") {
			t.Errorf("_matchingData.Authors.Name = %q, want suffix [builder][bf]", got)
		}
	})
}

// REV-122 #5: The subquery strategy does not re-run join builders and
// dummy beforeFind listeners once more per subquery-loaded contain.
func TestSubqueryStrategyDoesNotRerunJoinBuildersOrBeforeFind(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, connName := seedRegressionDB(t, kind, dsn)
		articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		authors := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		comments := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
		tags := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{Property: "author", ForeignKey: []string{"author_id"}})
		orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{Property: "comments", Strategy: orm.StrategySubquery})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{
			Property: "tags", JoinTable: "articles_tags", ForeignKey: "article_id", TargetForeignKey: "tag_id", Strategy: orm.StrategySubquery,
		})

		joinBuilderCalls := 0
		authorBeforeFindCalls := 0
		authors.OnBeforeFind(func(context.Context, *event.Event, *orm.Query[Author], bool) error {
			authorBeforeFindCalls++
			return nil
		})

		_, err := articles.Find().
			InnerJoinWith("Authors", func(q orm.AnyQuery) orm.AnyQuery {
				joinBuilderCalls++
				return q
			}).
			Contain("Comments", "Tags").
			All(ctx)
		if err != nil {
			t.Fatalf("All = %v", err)
		}
		if joinBuilderCalls != 1 {
			t.Errorf("join builder called %d times, want 1", joinBuilderCalls)
		}
		if authorBeforeFindCalls != 1 {
			t.Errorf("dummy beforeFind called %d times, want 1", authorBeforeFindCalls)
		}
	})
}

// REV-122 #6: eagerQuery and joinDummy apply ContainOptions.Conditions in
// the same order relative to QueryBuilder (options before builder, so a
// builder can Reset(ClauseWhere) them consistently on both strategies).
func TestContainConditionsOrderMatchesAcrossStrategies(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, connName := seedRegressionDB(t, kind, dsn)
		for _, strategy := range []orm.Strategy{orm.StrategyJoin, orm.StrategySelect} {
			articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
			authors := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
			orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{
				Property: "author", ForeignKey: []string{"author_id"}, Strategy: strategy,
			})
			rows, err := articles.Find().
				Where(map[string]any{"Articles.id": 1}).
				ContainWithOptions("Authors", orm.ContainOptions{
					Conditions: map[string]any{"Authors.name": "nobody"},
					QueryBuilder: func(q orm.AnyQuery) orm.AnyQuery {
						if aq, ok := orm.QueryOf[Author](q); ok {
							aq.Reset(database.ClauseWhere)
						}
						return q
					},
				}).All(ctx)
			if err != nil {
				t.Fatalf("strategy %s: %v", strategy, err)
			}
			if len(rows) != 1 || rows[0].Author == nil {
				t.Errorf("strategy %s: builder Reset(ClauseWhere) did not clear ContainOptions.Conditions; got %+v", strategy, rows)
			}
		}
	})
}

// REV-140 #1, #2, #3, #6, #7, #8: List/GroupedList GroupField separator,
// nil key/group error, EmptyValueSeparator, preselected fields, bool
// implode ("1"/""), and FloatType round-trip.
func TestListOptionsAndFloatRoundTrip(t *testing.T) {
	type listRow struct {
		orm.Entity
		ID     int
		First  string
		Last   string
		Active bool
		GroupA *string
		GroupB string
		Score  float64
	}
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn,
			"first VARCHAR(30), last VARCHAR(30), active BOOLEAN, group_a VARCHAR(30) NULL, group_b VARCHAR(30), score DOUBLE PRECISION",
			"rev140_items")
		tbl := orm.NewTable[listRow](orm.TableConfig{Alias: "Items", Table: "rev140_items", Connection: name})
		ga := "G1"
		for _, row := range []*listRow{
			{First: "John", Last: "Doe", Active: true, GroupA: &ga, GroupB: "B1", Score: 1.5},
			{First: "Jane", Last: "Roe", Active: false, GroupA: nil, GroupB: "B2", Score: 0.1234567890123456},
		} {
			if ok, err := tbl.Save(ctx, row); err != nil || !ok {
				t.Fatalf("Save = %v, %v", ok, err)
			}
		}

		// EmptyValueSeparator gives "JohnDoe".
		entries, err := tbl.Find().Where(map[string]any{"first": "John"}).List(ctx, orm.ListOptions{
			KeyField:            []string{"id"},
			ValueField:          []string{"first", "last"},
			EmptyValueSeparator: true,
		})
		if err != nil || len(entries) != 1 || entries[0].Value != "JohnDoe" {
			t.Fatalf("EmptyValueSeparator = %+v, %v; want JohnDoe", entries, err)
		}

		// GroupField of several fields uses ValueSeparator (not ';').
		groups, err := tbl.Find().Where(map[string]any{"first": "John"}).GroupedList(ctx, orm.ListOptions{
			KeyField:       []string{"id"},
			ValueField:     []string{"first"},
			GroupField:     []string{"group_a", "group_b"},
			ValueSeparator: "-",
		})
		if err != nil || len(groups) != 1 || groups[0].Key != "G1-B1" {
			t.Fatalf("GroupedList multi-field group = %+v, %v; want G1-B1", groups, err)
		}

		// Multi-field keys/values join bools as PHP's implode ("1"/"").
		boolEntries, err := tbl.Find().OrderByAsc("Items.id").List(ctx, orm.ListOptions{
			KeyField:   []string{"first", "active"},
			ValueField: []string{"last", "active"},
		})
		if err != nil || len(boolEntries) != 2 {
			t.Fatalf("bool list = %+v, %v", boolEntries, err)
		}
		if boolEntries[0].Key != "John;1" || boolEntries[0].Value != "Doe 1" {
			t.Errorf("row 0 bool implode = %+v; want Key=John;1 Value='Doe 1'", boolEntries[0])
		}
		if boolEntries[1].Key != "Jane;" || boolEntries[1].Value != "Roe " {
			t.Errorf("row 1 bool implode = %+v; want Key=Jane; Value='Roe '", boolEntries[1])
		}

		// Nil key or nil group returns ErrListField.
		if _, err := tbl.Find().List(ctx, orm.ListOptions{KeyField: []string{"group_a"}, ValueField: []string{"first"}}); !errors.Is(err, orm.ErrListField) {
			t.Errorf("nil key List err = %v; want ErrListField", err)
		}
		if _, err := tbl.Find().GroupedList(ctx, orm.ListOptions{KeyField: []string{"id"}, ValueField: []string{"first"}, GroupField: []string{"group_a"}}); !errors.Is(err, orm.ErrListField) {
			t.Errorf("nil group GroupedList err = %v; want ErrListField", err)
		}

		// Preselected query keeps its selection (declared difference).
		pre, err := tbl.Find().Select("first").Where(map[string]any{"first": "John"}).List(ctx, orm.ListOptions{
			KeyField:   []string{"id"},
			ValueField: []string{"first"},
		})
		if err != nil || len(pre) != 1 || pre[0].Key != 0 || pre[0].Value != "John" {
			t.Errorf("preselected List = %+v, %v; want Key=0 (not auto-selected) Value=John", pre, err)
		}

		// FloatType binds as native float64 (declared in specs/database-types.md).
		found, err := tbl.Find().Where(map[string]any{"score": 1.5}).First(ctx)
		if err != nil || found == nil || found.First != "John" {
			t.Errorf("float query = %+v, %v", found, err)
		}
	})
}

// REV-151 #3: MapDTO promotes untagged embedded struct fields, fills
// sql.Scanner fields via Scan, and checks float64->float32 overflow.
func TestMapDTOEmbeddedScannerAndFloatOverflow(t *testing.T) {
	type baseDTO struct {
		ID   int
		Name string
	}
	type fullDTO struct {
		baseDTO
		Note  sql.NullString
		Small float32
	}

	got, err := orm.MapDTO[fullDTO](map[string]any{
		"id":    int64(42),
		"name":  "widget",
		"note":  "hello",
		"small": float64(1.5),
	})
	if err != nil {
		t.Fatalf("MapDTO = %v", err)
	}
	want := fullDTO{
		baseDTO: baseDTO{ID: 42, Name: "widget"},
		Note:    sql.NullString{String: "hello", Valid: true},
		Small:   1.5,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("MapDTO = %+v, want %+v", got, want)
	}

	// Overflow float64 -> float32 must return an error.
	if _, err := orm.MapDTO[fullDTO](map[string]any{"small": math.MaxFloat64}); err == nil || !strings.Contains(err.Error(), "overflows") {
		t.Errorf("float64->float32 overflow err = %v; want overflow error", err)
	}
}

// REV-159 #4: IsLinkedTo / IsNotLinkedTo fail late with ErrUnknownAssociation
// when the rule runs (declared in specs/orm.md).
func TestLinkConstraintLateUnknownAssociation(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)
		rules := authors.Rules()
		rules.AddDelete(rules.IsNotLinkedTo("NonExistentAssoc", "", ""))
		a1, err := authors.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := authors.Delete(ctx, a1); !errors.Is(err, orm.ErrUnknownAssociation) {
			t.Errorf("Delete with unknown LinkConstraint association = %v; want ErrUnknownAssociation", err)
		}
	})
}

var _ = time.UTC
