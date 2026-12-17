package orm_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

type primItem struct {
	orm.Entity
	ID     int    `orm:"id"`
	Code   string `orm:"code"`
	Status string `orm:"status"`
}

func TestTableTransactionalGetForUpdateIsNewAndPersistenceHelpers(t *testing.T) {
	connName := "orm_prim_" + strings.ReplaceAll(t.Name(), "/", "_")
	cfg, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(connName)
	if err := datasource.SetConfig(connName, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(connName) })

	tbl := orm.NewTable[primItem](orm.TableConfig{
		Alias:      "PrimItems",
		Table:      "prim_items",
		Connection: connName,
	})
	conn, err := tbl.Connection()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Execute(context.Background(), `CREATE TABLE prim_items (id INTEGER PRIMARY KEY AUTOINCREMENT, code TEXT NOT NULL UNIQUE, status TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}

	var seenIsNew []bool
	tbl.OnBeforeMarshal(func(_ context.Context, _ *event.Event, data map[string]any, opts *orm.MarshalEventOptions) error {
		seenIsNew = append(seenIsNew, opts.IsNew)
		if opts.IsNew {
			if _, present := data["status"]; !present {
				data["status"] = "new"
			}
		}
		return nil
	})
	tbl.OnBuildRules(func(_ context.Context, _ *event.Event, rules *orm.RulesChecker[primItem]) error {
		rules.Add(rules.IsUnique([]string{"code"}, "duplicate code"))
		return nil
	})

	ctx := context.Background()
	item, err := tbl.NewEntity(ctx, map[string]any{"code": "A1"})
	if err != nil {
		t.Fatal(err)
	}
	if item.Status != "new" {
		t.Fatalf("expected IsNew default status='new', got %q", item.Status)
	}
	if err := tbl.SaveOrFail(ctx, item); err != nil {
		t.Fatal(err)
	}

	// Patching an existing entity must see IsNew == false.
	if err := tbl.PatchEntity(ctx, item, map[string]any{"status": "active"}); err != nil {
		t.Fatal(err)
	}
	if len(seenIsNew) != 2 || !seenIsNew[0] || seenIsNew[1] {
		t.Fatalf("seenIsNew = %v, want [true false]", seenIsNew)
	}
	if err := tbl.SaveOrFail(ctx, item); err != nil {
		t.Fatal(err)
	}

	// GetForUpdate outside a transaction must fail.
	if _, err := tbl.GetForUpdate(ctx, item.ID); err == nil {
		t.Fatal("expected GetForUpdate outside transaction to fail")
	}

	// Transactional + GetForUpdate inside transaction succeeds and returns 404 on missing row.
	if err := tbl.Transactional(ctx, func(txCtx context.Context) error {
		locked, err := tbl.GetForUpdate(txCtx, item.ID)
		if err != nil {
			return err
		}
		if locked.Status != "active" {
			t.Fatalf("locked.Status = %q, want active", locked.Status)
		}
		_, missingErr := tbl.GetForUpdate(txCtx, 999999)
		var notFound *datasource.RecordNotFoundError
		if !errors.As(missingErr, &notFound) {
			t.Fatalf("expected RecordNotFoundError, got %v", missingErr)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// PersistenceFailedError.HasRule detects _isUnique rule failure.
	dup, err := tbl.NewEntity(ctx, map[string]any{"code": "A1"})
	if err != nil {
		t.Fatal(err)
	}
	saveErr := tbl.SaveOrFail(ctx, dup)
	var failed *orm.PersistenceFailedError
	if !errors.As(saveErr, &failed) {
		t.Fatalf("expected PersistenceFailedError, got %v", saveErr)
	}
	if !failed.HasRule("code", "_isUnique") {
		t.Fatalf("expected HasRule(code, _isUnique) = true; errors = %+v", failed.ValidationErrors())
	}
}
