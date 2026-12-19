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

type zeroStrictItem struct {
	orm.Entity
	ID       int    `orm:"id"`
	Label    string `orm:"label"`
	Note     string `orm:"note"`
	Position int    `orm:"position"`
}

func TestWriteZeroAndOriginalPlainAssignment(t *testing.T) {
	testdb.Run(t, func(t *testing.T, dialect, dsn string) {
		connName := "orm_zero_orig_" + dialect + "_" + strings.ReplaceAll(t.Name(), "/", "_")
		cfg, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		datasource.Drop(connName)
		if err := datasource.SetConfig(connName, cfg); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(connName) })

		tbl := orm.NewTable[zeroStrictItem](orm.TableConfig{
			Alias:      "ZeroStrictItems",
			Table:      "zero_strict_items",
			Connection: connName,
		})
		conn, err := tbl.Connection()
		if err != nil {
			t.Fatal(err)
		}
		var ddl string
		switch dialect {
		case "postgres":
			ddl = `CREATE TABLE zero_strict_items (id SERIAL PRIMARY KEY, label VARCHAR(80) NOT NULL, note VARCHAR(255) NOT NULL, position INT NOT NULL)`
		case "mysql":
			ddl = `CREATE TABLE zero_strict_items (id INT AUTO_INCREMENT PRIMARY KEY, label VARCHAR(80) NOT NULL, note VARCHAR(255) NOT NULL, position INT NOT NULL)`
		default:
			ddl = `CREATE TABLE zero_strict_items (id INTEGER PRIMARY KEY AUTOINCREMENT, label TEXT NOT NULL, note TEXT NOT NULL, position INTEGER NOT NULL)`
		}
		if _, err := conn.Execute(context.Background(), ddl); err != nil {
			t.Fatal(err)
		}

		ctx := context.Background()

		// GAP-19: hand-built entity with explicit zero values into NOT NULL columns without defaults.
		row := &zeroStrictItem{Label: "first", Note: "", Position: 0}
		if err := tbl.SaveOrFail(ctx, row, orm.WriteZero("note", "position")); err != nil {
			t.Fatalf("SaveOrFail with WriteZero: %v", err)
		}
		loaded, err := tbl.Get(ctx, row.ID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if loaded.Label != "first" || loaded.Note != "" || loaded.Position != 0 {
			t.Fatalf("loaded = %+v, want Label=first Note='' Position=0", loaded)
		}

		// GAP-21: plain struct field assignment is visible to orm.Original and
		// orm.ExtractOriginalChanged both before Save and inside OnAfterSave.
		var afterSaveOrig any
		tbl.OnAfterSave(func(_ context.Context, _ *event.Event, e *zeroStrictItem, isNew bool) error {
			if !isNew {
				afterSaveOrig, _ = orm.Original(e, "label")
			}
			return nil
		})

		loaded.Label = "second"
		if got, ok := orm.Original(loaded, "label"); !ok || got != "first" {
			t.Fatalf("Original before Save = (%v, %v), want (first, true)", got, ok)
		}
		changed := orm.ExtractOriginalChanged(loaded, []string{"label", "note"})
		if len(changed) != 1 || changed["label"] != "first" {
			t.Fatalf("ExtractOriginalChanged before Save = %+v, want {label: first}", changed)
		}

		if err := tbl.SaveOrFail(ctx, loaded); err != nil {
			t.Fatalf("SaveOrFail after plain assignment: %v", err)
		}
		if afterSaveOrig != "first" {
			t.Fatalf("Original in OnAfterSave = %v, want first", afterSaveOrig)
		}
		// After Save completes, the snapshot updates to the newly saved value.
		if got, ok := orm.Original(loaded, "label"); !ok || got != "second" {
			t.Fatalf("Original after Save = (%v, %v), want (second, true)", got, ok)
		}
		if len(orm.ExtractOriginalChanged(loaded, []string{"label"})) != 0 {
			t.Fatalf("expected no changed originals after Save")
		}
	})
}
