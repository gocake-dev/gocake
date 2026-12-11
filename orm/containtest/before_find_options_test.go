package containtest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// authorScope is a behavior that keeps a find to author 1 unless the
// query was given the custom option "allAuthors": a behavior sees the
// query only as any, so it reads the options from the event, or from the
// query through AnyQuery's Options.
type authorScope struct {
	// fromQuery reads the options through the query instead of the
	// event's "options".
	fromQuery bool
	seen      map[string]any
}

func (s *authorScope) BeforeFind(_ context.Context, ev *event.Event, query any, primary bool) error {
	options, _ := ev.Data("options").(map[string]any)
	if s.fromQuery {
		options = query.(interface{ Any() orm.AnyQuery }).Any().Options()
	}
	s.seen = options
	if primary && options["allAuthors"] != true {
		query.(interface{ Any() orm.AnyQuery }).Any().Where(map[string]any{"Tales.author_id": 1})
	}
	// A listener's change to the options is not seen by the query.
	options["allAuthors"] = "changed"
	return nil
}

// A behavior that honours a flag given with the find (a soft-delete
// behavior's withDeleted, a tenant scope's override) must be able to read
// the query's custom options in Model.beforeFind, as PHP passes them as
// the event's ArrayObject. The options the event carries are a copy:
// changing them does not change the query's, as PHP's new ArrayObject
// copies the array.
func TestBeforeFindReadsQueryOptions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, _, name := ormtest.SeedTales(t, kind, dsn)
		for _, fromQuery := range []bool{false, true} {
			tales := orm.NewTable[ormtest.Tale](orm.TableConfig{Alias: "Tales", Connection: name})
			scope := &authorScope{fromQuery: fromQuery}
			tales.AddBehavior("AuthorScope", scope)

			if n, err := tales.Find().Count(ctx); err != nil || n != 2 {
				t.Errorf("fromQuery %v: no options: %d tales, %v; want 2", fromQuery, n, err)
			}
			q := tales.Find().ApplyOptions(orm.FindOptions{Custom: map[string]any{"allAuthors": true}})
			if n, err := q.Count(ctx); err != nil || n != 4 {
				t.Errorf("fromQuery %v: allAuthors: %d tales, %v; want 4", fromQuery, n, err)
			}
			if got := q.Options()["allAuthors"]; got != true {
				t.Errorf("fromQuery %v: the listener's change reached the query: allAuthors = %v", fromQuery, got)
			}
			if _, err := tales.Get(ctx, 2, orm.GetOptions{Options: orm.FindOptions{Custom: map[string]any{"allAuthors": true}}}); err != nil {
				t.Errorf("fromQuery %v: Get with allAuthors: %v", fromQuery, err)
			}
			if _, err := tales.Get(ctx, 2); !errors.As(err, new(*datasource.RecordNotFoundError)) {
				t.Errorf("fromQuery %v: Get without allAuthors = %v, want not found", fromQuery, err)
			}
		}
	})
}

// A table's typed beforeFind callback reads the options from the query.
func TestOnBeforeFindReadsQueryOptions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, tales, _ := ormtest.SeedTales(t, kind, dsn)
		var seen, data any
		tales.OnBeforeFind(func(_ context.Context, ev *event.Event, q *orm.Query[ormtest.Tale], _ bool) error {
			seen = q.Options()["withNotes"]
			data = ev.Data("options").(map[string]any)["withNotes"]
			return nil
		})
		if _, err := tales.Find().ApplyOptions(orm.FindOptions{Custom: map[string]any{"withNotes": 3}}).All(ctx); err != nil {
			t.Fatal(err)
		}
		if seen != 3 || data != 3 {
			t.Errorf("options seen by the callback: query %v, event %v; want 3", seen, data)
		}
	})
}
