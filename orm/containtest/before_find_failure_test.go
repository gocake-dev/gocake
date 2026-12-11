package containtest

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// A Model.beforeFind listener that fails (a tenant scope whose lookup
// was cancelled, a soft-delete filter) must never be skipped by running
// the query again: the query keeps the listener's error and returns it
// from every later All, First, Count and AllRows, instead of reading the
// rows the listener would have hidden. PHP sets _beforeFindFired before
// dispatching too, but there the exception ends the request.
func TestFailedBeforeFindIsNotSkippedOnRetry(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, tales, _ := ormtest.SeedTales(t, kind, dsn)
		failure := errors.New("scope unavailable")
		calls := 0
		tales.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.Tale], _ bool) error {
			calls++
			q.Where(map[string]any{"Tales.author_id": 1})
			return failure
		})
		q := tales.Find()
		if _, err := q.All(ctx); !errors.Is(err, failure) {
			t.Fatalf("first All = %v, want the listener's error", err)
		}
		if rows, err := q.All(ctx); !errors.Is(err, failure) {
			t.Fatalf("second All = %d rows, %v; want the listener's error", len(rows), err)
		}
		if _, err := q.First(ctx); !errors.Is(err, failure) {
			t.Errorf("First = %v, want the listener's error", err)
		}
		if _, err := q.Count(ctx); !errors.Is(err, failure) {
			t.Errorf("Count = %v, want the listener's error", err)
		}
		if _, err := q.AllRows(ctx); !errors.Is(err, failure) {
			t.Errorf("AllRows = %v, want the listener's error", err)
		}
		if calls != 1 {
			t.Errorf("listener called %d times, want once", calls)
		}

		// A query that failed this way, used as a subquery, fails too
		// instead of being copied with the event marked as dispatched.
		sub := tales.Find().SelectAs("n", database.FunctionsBuilder{}.Count("*"))
		if _, err := sub.All(ctx); !errors.Is(err, failure) {
			t.Fatalf("sub All = %v", err)
		}
		other := ormtest.SeedTalesTable(t, tales)
		if _, err := other.Find().SelectAs("n", sub).AllRows(ctx); !errors.Is(err, failure) {
			t.Errorf("outer query with the failed subquery = %v, want the listener's error", err)
		}
	})
}

// The dummy queries of contain and of join strategies dispatch
// Model.beforeFind on the target each time the outer query runs; a
// failing listener fails every run, never only the first.
func TestFailedBeforeFindOnAssociationEveryRun(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
		failure := errors.New("scope unavailable")
		tales.OnBeforeFind(func(context.Context, *event.Event, *orm.Query[ormtest.Tale], bool) error {
			return failure
		})
		for name, q := range map[string]*orm.Query[ormtest.Penman]{
			"contain":       penmen.Find().Contain("Tales"),
			"innerJoinWith": penmen.Find().InnerJoinWith("Tales"),
		} {
			for run := 1; run <= 2; run++ {
				if rows, err := q.All(ctx); !errors.Is(err, failure) {
					t.Errorf("%s run %d = %d rows, %v; want the listener's error", name, run, len(rows), err)
				}
			}
		}
	})
}

// A beforeFind listener that scopes the find with a named finder (a
// tenant or soft-delete scope) and returns nil must not let the query run
// without that finder's conditions when the finder fails or does not
// exist: the error the query recorded during the dispatch is returned by
// the first All, First and Count, and no SQL runs. In PHP the finder's
// exception ends the request inside the dispatch.
func TestFinderErrorDuringBeforeFindStopsQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, tales, _ := ormtest.SeedTales(t, kind, dsn)
		failure := errors.New("scope lookup failed")
		tales.AddFinder("scoped", func(q *orm.Query[ormtest.Tale], _ ...any) (*orm.Query[ormtest.Tale], error) {
			return nil, failure
		})
		var finder string
		tales.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.Tale], _ bool) error {
			q.Find(finder)
			return nil
		})
		conn, err := tales.Connection()
		if err != nil {
			t.Fatal(err)
		}
		var log bytes.Buffer
		conn.SetLogger(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
		conn.EnableQueryLogging()
		defer conn.DisableQueryLogging()
		for _, c := range []struct {
			finder string
			want   error
		}{{"scoped", failure}, {"nope", orm.ErrUnknownFinder}} {
			finder = c.finder
			if rows, err := tales.Find().All(ctx); !errors.Is(err, c.want) {
				t.Errorf("%s: All = %d rows, %v; want %v", c.finder, len(rows), err, c.want)
			}
			if _, err := tales.Find().First(ctx); !errors.Is(err, c.want) {
				t.Errorf("%s: First = %v; want %v", c.finder, err, c.want)
			}
			if n, err := tales.Find().Count(ctx); !errors.Is(err, c.want) {
				t.Errorf("%s: Count = %d, %v; want %v", c.finder, n, err, c.want)
			}
		}
		// Reflecting the table's schema may run; reading tales may not.
		if l := log.String(); strings.Contains(l, "Tales__id") || strings.Contains(l, "COUNT(*)") {
			t.Errorf("SQL ran although the finder failed:\n%s", log.String())
		}
	})
}
