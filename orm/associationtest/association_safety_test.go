package associationtest

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// A delete runs the cascades that delete with callbacks before the ones
// that delete with one statement (AssociationCollection::cascadeDelete),
// whatever order the associations were added in: otherwise a plain
// DELETE through another association removes rows before their own
// delete rules and cascades could run. Here "Things" (added first) and
// "Tales" (callbacks) reach the same rows; the rules of tales must see
// both of mariano's.
func TestCascadeDeleteRunsCallbacksFirst(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, name := ormtest.SeedTales(t, kind, dsn)
		things := orm.NewTable[ormtest.Tale](orm.TableConfig{Alias: "Things", Table: "tales", Connection: name})
		orm.AddHasMany(penmen, "Things", things, orm.HasManyConfig{Dependent: true})
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{Dependent: true, CascadeCallbacks: true})
		var seen []int
		tales.Rules().AddDelete(orm.RuleInvoker[ormtest.Tale]{Name: "record", Rule: func(_ context.Context, e *ormtest.Tale) (bool, error) {
			seen = append(seen, e.ID)
			return true, nil
		}})
		mariano, err := penmen.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := penmen.Delete(ctx, mariano); err != nil || !ok {
			t.Fatal(ok, err)
		}
		slices.Sort(seen)
		if !slices.Equal(seen, []int{1, 3}) {
			t.Errorf("the delete rules of tales saw %v, want [1 3]", seen)
		}
	})
}

// Rules may be added and removed while requests check them: Table says
// it is safe for concurrent use, and a RulesChecker is part of it. Run
// with -race.
func TestRulesCheckerConcurrentUse(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)
		allow := orm.RuleInvoker[ormtest.Author]{Name: "allow", Rule: func(context.Context, *ormtest.Author) (bool, error) { return true, nil }}
		authors.Rules().AddDelete(allow)
		var wg sync.WaitGroup
		wg.Go(func() {
			for range 50 {
				authors.Rules().RemoveDelete("allow")
				authors.Rules().AddDelete(allow)
			}
		})
		for id := 1; id <= 4; id++ {
			if _, err := authors.Delete(ctx, &ormtest.Author{ID: id}); err != nil {
				t.Error(err)
			}
		}
		wg.Wait()
	})
}

// An id given many times in _ids is asked for once: a form or client that
// repeats one id 40000 times must not build a statement with more bound
// values than the database takes (SQLite's limit is 32766), and links one
// row.
func TestBelongsToManyIDsAreDeduplicated(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ids := make([]any, 40000)
		for i := range ids {
			ids[i] = "2"
		}
		post := ormtest.MustNewEntity(t, posts, map[string]any{"title": "Many copies", "tags": map[string]any{"_ids": ids}})
		if got := ormtest.TagIDs(post.Tags); !slices.Equal(got, []int{2}) {
			t.Fatalf("tags %v, want only 2", got)
		}
	})
}

// Eager loading reads mariano once for both of his tales, but each tale
// gets its own copy down to the nested associations: changing what one
// tale holds must not change what another holds.
func TestEagerLoadedEntitiesShareNothing(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddBelongsTo(tales, "Author", penmen, orm.BelongsToConfig{ForeignKey: []string{"author_id"}})
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
		got, err := tales.Find().Contain("Author.Tales").Where(map[string]any{"Tales.author_id": 1}).OrderByAsc("Tales.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0].Author == nil || got[1].Author == nil || len(got[1].Author.Tales) != 2 {
			t.Fatalf("tales %+v", got)
		}
		if got[0].Author == got[1].Author {
			t.Fatal("both tales hold the same author")
		}
		got[0].Author.Name = "changed"
		for i := range got[0].Author.Tales {
			got[0].Author.Tales[i].Title = "changed"
		}
		if got[1].Author.Name != "mariano" {
			t.Errorf("the other tale's author is %q", got[1].Author.Name)
		}
		for _, tale := range got[1].Author.Tales {
			if tale.Title == "changed" {
				t.Errorf("the other tale's author's tale %d changed too", tale.ID)
			}
		}
	})
}
