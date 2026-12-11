package savetest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Piece is CakePHP's Article fixture with its body and published flag.
type Piece struct {
	orm.Entity
	ID        int
	AuthorID  int
	Title     string
	Body      string
	Published *string
}

// GuardedPiece is a Piece whose title is closed to request data,
// CakePHP's ProtectedEntity.
type GuardedPiece struct {
	orm.Entity
	ID        int
	AuthorID  int
	Title     string
	Body      string
	Published *string
}

// Accessible opens id and closes title, as ProtectedEntity does.
func (GuardedPiece) Accessible() map[string]bool {
	return map[string]bool{"id": true, "title": false}
}

// seedPieces makes the articles fixture (three articles, by authors 1, 3
// and 1, published) as the table pieces and returns its connection.
func seedPieces(t *testing.T, kind, dsn string) (*orm.Table[Piece], string, *database.Connection) {
	t.Helper()
	name := ormtest.CreateTable(t, kind, dsn, "author_id INTEGER NULL, title VARCHAR(255), body TEXT, published CHAR(1) NULL", "pieces")
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	if _, err := conn.Execute(context.Background(), "INSERT INTO pieces (author_id, title, body, published) VALUES "+
		"(1, 'First Article', 'First Article Body', 'Y'), (3, 'Second Article', 'Second Article Body', 'Y'), (1, 'Third Article', 'Third Article Body', 'Y')"); err != nil {
		t.Fatal(err)
	}
	return orm.NewTable[Piece](orm.TableConfig{Alias: "Articles", Table: "pieces", Connection: name}), name, conn
}

// Ports: ORM/TableTest::testFindOrCreateNewEntity, ORM/TableTest::testFindOrCreateExistingEntity, ORM/TableTest::testFindOrCreateNoCallable
// FindOrCreate is how an application gets "the row with these values"
// without racing its own check: a missing row is created from the
// search and the fill callback, and the next call finds that row
// instead of creating a second one, never calling fill.
func TestFindOrCreateNewEntity(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		articles, _, _ := seedPieces(t, kind, dsn)

		called := false
		first, err := articles.FindOrCreate(ctx, map[string]any{"title": "Not there"}, func(_ context.Context, a *Piece) error {
			a.Body = "New body"
			called = true
			return nil
		})
		if err != nil || !called {
			t.Fatalf("FindOrCreate = %v, fill called %v", err, called)
		}
		if articles.IsNew(first) || first.ID == 0 || first.Title != "Not there" || first.Body != "New body" {
			t.Errorf("created %+v", first)
		}

		noFill := func(context.Context, *Piece) error {
			t.Error("fill called for an existing entity")
			return nil
		}
		second, err := articles.FindOrCreate(ctx, map[string]any{"title": "Not there"}, noFill)
		if err != nil || articles.IsNew(second) || second.ID != first.ID || second.Title != "Not there" {
			t.Errorf("second = %+v, %v; want id %d", second, err, first.ID)
		}

		existing, err := articles.FindOrCreate(ctx, map[string]any{"title": "First Article"}, noFill)
		if err != nil || articles.IsNew(existing) || existing.ID != 1 || existing.Title != "First Article" {
			t.Errorf("existing = %+v, %v", existing, err)
		}

		plain, err := articles.FindOrCreate(ctx, map[string]any{"title": "Just Something New"}, nil)
		if err != nil || articles.IsNew(plain) || plain.ID == 0 || plain.Title != "Just Something New" {
			t.Errorf("without fill = %+v, %v", plain, err)
		}
		if n, err := articles.Find().Count(ctx); err != nil || n != 5 {
			t.Errorf("%d rows (%v), want 5", n, err)
		}
	})
}

// Ports: ORM/TableTest::testFindOrCreateDefaults, ORM/TableTest::testFindOrCreateSearchCallable
// The search conditions become the new row's values before fill adds
// its own, so the row created is one the same search finds next time;
// a query (FindOrCreateQuery) searches as the caller shaped it and puts
// nothing of it into a new entity.
func TestFindOrCreateDefaults(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		articles, _, _ := seedPieces(t, kind, dsn)

		search := map[string]any{"author_id": 2, "title": "First Article"}
		called := false
		a, err := articles.FindOrCreate(ctx, search, func(ctx context.Context, a *Piece) error {
			called = true
			return articles.PatchEntity(ctx, a, map[string]any{"published": "N", "body": "New body"})
		})
		if err != nil || !called {
			t.Fatalf("FindOrCreate = %v, fill called %v", err, called)
		}
		if articles.IsNew(a) || a.ID == 0 || a.Title != "First Article" || a.Body != "New body" ||
			a.Published == nil || *a.Published != "N" || a.AuthorID != 2 {
			t.Errorf("created %+v", a)
		}

		found, err := articles.FindOrCreateQuery(ctx, articles.Find().Where(search), nil)
		if err != nil || found.ID != a.ID || found.Title != "First Article" || found.AuthorID != 2 || articles.IsNew(found) {
			t.Errorf("by query = %+v, %v; want id %d", found, err, a.ID)
		}

		calledFill := false
		other, err := articles.FindOrCreateQuery(ctx, articles.Find().Where(map[string]any{"title": "Something Else"}), func(_ context.Context, a *Piece) error {
			if a.Title != "" {
				t.Errorf("the query's condition reached the entity: %q", a.Title)
			}
			a.Title = "Set Defaults Here"
			calledFill = true
			return nil
		})
		if err != nil || !calledFill || articles.IsNew(other) || other.ID == 0 || other.Title != "Set Defaults Here" {
			t.Errorf("query search created %+v, %v (fill %v)", other, err, calledFill)
		}
	})
}

// Ports: ORM/TableTest::testFindOrCreateNoDefaults, ORM/TableTest::testFindOrCreateArrayData
// NoDefaults keeps the search out of the new row (only fill sets it),
// and NewData gives a new row values that are not part of the search,
// so a second call finds the row whatever data it brings.
func TestFindOrCreateData(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		articles, _, _ := seedPieces(t, kind, dsn)

		a, err := articles.FindOrCreate(ctx, map[string]any{"title": "A New Article", "published": "Y"}, func(_ context.Context, a *Piece) error {
			a.Title = "A Different Title"
			return nil
		}, orm.NoDefaults())
		if err != nil || articles.IsNew(a) || a.ID == 0 || a.Title != "A Different Title" {
			t.Fatalf("NoDefaults = %+v, %v", a, err)
		}
		if a.Published != nil {
			t.Errorf("published = %q, want NULL: defaults are off", *a.Published)
		}

		first, err := articles.FindOrCreate(ctx, map[string]any{"title": "Some title"}, nil, orm.NewData(map[string]any{"body": "Some body"}))
		if err != nil || articles.IsNew(first) || first.ID == 0 || first.Title != "Some title" || first.Body != "Some body" {
			t.Fatalf("NewData = %+v, %v", first, err)
		}
		second, err := articles.FindOrCreate(ctx, map[string]any{"title": "Some title"}, nil, orm.NewData(map[string]any{"body": "Different body"}))
		if err != nil || articles.IsNew(second) || second.ID != first.ID || second.Body != "Some body" {
			t.Errorf("second = %+v, %v; want the first row", second, err)
		}

		// NewData wins over a search condition for the same field, as
		// PHP's $callback + $search keeps the left operand's keys (review
		// 425: gocake had it the other way round).
		both, err := articles.FindOrCreate(ctx, map[string]any{"title": "Searched"}, nil, orm.NewData(map[string]any{"title": "Data", "body": "b"}))
		if err != nil || both.Title != "Data" || both.Body != "b" {
			t.Errorf("merged = %+v, %v", both, err)
		}
	})
}

// Ports: ORM/TableTest::testFindOrCreateTransactions, ORM/TableTest::testFindOrCreateNoTransaction
// The find and the create run in one transaction, so two requests cannot
// both see "missing" inside it and the row and the work fill does commit
// together; afterSaveCommit comes once that transaction committed.
// Atomic(false) runs both outside any transaction.
func TestFindOrCreateTransactions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		articles, _, conn := seedPieces(t, kind, dsn)
		wantTx := true
		finds := 0
		articles.OnBeforeFind(func(ctx context.Context, _ *event.Event, _ *orm.Query[Piece], _ bool) error {
			finds++
			if conn.InTransaction(ctx) != wantTx {
				t.Errorf("find in a transaction: %v, want %v", !wantTx, wantTx)
			}
			return nil
		})
		var committed []string
		articles.OnAfterSaveCommit(func(ctx context.Context, _ *event.Event, a *Piece, isNew bool) error {
			if conn.InTransaction(ctx) {
				t.Error("afterSaveCommit inside the transaction")
			}
			committed = append(committed, a.Title)
			return nil
		})

		a, err := articles.FindOrCreateQuery(ctx, articles.Find().Where(map[string]any{"title": "Find Something New"}), func(ctx context.Context, a *Piece) error {
			if !conn.InTransaction(ctx) {
				t.Error("fill outside the transaction")
			}
			a.Title = "Success"
			return nil
		})
		if err != nil || articles.IsNew(a) || a.ID == 0 || a.Title != "Success" {
			t.Fatalf("FindOrCreate = %+v, %v", a, err)
		}
		if finds != 1 || len(committed) != 1 || committed[0] != "Success" {
			t.Errorf("finds %d, afterSaveCommit for %v", finds, committed)
		}

		wantTx, finds, committed = false, 0, nil
		b, err := articles.FindOrCreateQuery(ctx, articles.Find().Where(map[string]any{"title": "Find Something Else"}), func(ctx context.Context, a *Piece) error {
			if conn.InTransaction(ctx) {
				t.Error("fill inside a transaction with Atomic(false)")
			}
			a.Title = "Success"
			return nil
		}, orm.Atomic(false))
		if err != nil || articles.IsNew(b) || b.ID == 0 || b.ID == a.ID || b.Title != "Success" {
			t.Fatalf("Atomic(false) = %+v, %v", b, err)
		}
		if finds != 1 || len(committed) != 1 {
			t.Errorf("finds %d, afterSaveCommit for %v; want once each", finds, committed)
		}
	})
}

// A fill callback that fails rolls back the transaction: no row is
// created, and the error is FindOrCreate's.
func TestFindOrCreateFillError(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		articles, _, _ := seedPieces(t, kind, dsn)
		boom := errors.New("boom")
		_, err := articles.FindOrCreate(ctx, map[string]any{"title": "Never"}, func(ctx context.Context, a *Piece) error {
			if ok, err := articles.Save(ctx, &Piece{Title: "Inside"}); !ok || err != nil {
				t.Errorf("save in fill = %v, %v", ok, err)
			}
			return boom
		})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want boom", err)
		}
		if n, err := articles.Find().Count(ctx); err != nil || n != 3 {
			t.Errorf("%d rows (%v), want the 3 of the fixture", n, err)
		}
	})
}

// Ports: ORM/TableTest::testFindOrCreateWithInvalidEntity, ORM/TableTest::testFindOrCreateAccessibleFields, ORM/TableTest::testFindOrCreatePartialValidation
// A new entity is validated as request data would be, but every search
// key is accessible (the search is the application's, not a form's), so
// a closed field is still set from it; an entity that does not validate
// is an error naming its errors, and no row is written.
func TestFindOrCreateValidation(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		articles, name, _ := seedPieces(t, kind, dsn)
		articles.SetValidator(orm.DefaultValidator, validation.NewValidator().NotEmptyString("title"))
		_, err := articles.FindOrCreate(ctx, map[string]any{"title": ""}, nil)
		var failed *orm.PersistenceFailedError
		want := `entity findOrCreate failure: found the following errors (title._empty: "This field cannot be left empty")`
		if !errors.As(err, &failed) || failed.Operation != "findOrCreate" || err.Error() != want {
			t.Errorf("invalid entity: %v, want %s", err, want)
		}

		guarded := orm.NewTable[GuardedPiece](orm.TableConfig{Alias: "Articles", Table: "pieces", Connection: name})
		guarded.SetValidator(orm.DefaultValidator, validation.NewValidator().NotBlank("title"))
		g, err := guarded.FindOrCreate(ctx, map[string]any{"title": "test"}, nil)
		if err != nil || g.Title != "test" || g.ID == 0 {
			t.Errorf("closed title = %+v, %v", g, err)
		}

		guarded.SetValidator(orm.DefaultValidator, validation.NewValidator().
			NotBlank("title").RequirePresence("title", validation.On(validation.OnCreate)).
			NotBlank("body").RequirePresence("body", validation.On(validation.OnCreate)))
		_, err = guarded.FindOrCreate(ctx, map[string]any{"body": "test"}, nil)
		want = `entity findOrCreate failure: found the following errors (title._required: "This field is required")`
		if !errors.As(err, &failed) || err.Error() != want {
			t.Errorf("partial: %v, want %s", err, want)
		}
		if n, err := articles.Find().Count(ctx); err != nil || n != 4 {
			t.Errorf("%d rows (%v), want 4", n, err)
		}
	})
}
