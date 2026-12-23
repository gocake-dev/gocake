package capabilitiessamples

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/cakehttp/client"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

func openItems(t *testing.T) (*database.Connection, *orm.Table[Item]) {
	t.Helper()
	name := "capabilities_" + t.Name()
	cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "capabilities.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(name)
	if err := datasource.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	raw, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := raw.(*database.Connection)
	// done has no default: an insert that leaves it out fails.
	ddl := `CREATE TABLE items (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(120) NOT NULL, done BOOLEAN NOT NULL, owner_id INTEGER NOT NULL DEFAULT 0, created DATETIME, modified DATETIME)`
	if _, err := conn.Execute(context.Background(), ddl); err != nil {
		t.Fatal(err)
	}
	return conn, orm.NewTable[Item](orm.TableConfig{Alias: "Items", Table: "items", Connection: name})
}

// The orm topic's claims: WriteZero inserts an explicit zero, and a loaded
// entity saves a field set back to its zero value.
func TestZeroValueExamples(t *testing.T) {
	ctx := context.Background()
	_, items := openItems(t)

	if err := items.SaveOrFail(ctx, &Item{Name: "no zero"}); err == nil {
		t.Fatal("an insert without WriteZero must leave out the zero-valued done column")
	}
	item, err := InsertNotDone(ctx, items, "Draft")
	if err != nil || item.ID == 0 {
		t.Fatalf("InsertNotDone: %v (id %d)", err, item.ID)
	}

	item.Done = true
	if err := items.SaveOrFail(ctx, item); err != nil {
		t.Fatal(err)
	}
	if err := ClearDone(ctx, items, item.ID); err != nil {
		t.Fatal(err)
	}
	stored, err := items.Get(ctx, item.ID)
	if err != nil || stored.Done {
		t.Fatalf("ClearDone left done=%v (err %v)", stored.Done, err)
	}
}

func TestScaffoldAndPolicyExamples(t *testing.T) {
	_, items := openItems(t)
	policy := authorization.NewRolePermissionPolicy(map[string]map[string]string{"user": {"items.index": "own"}})
	s := ItemsScaffold(items, policy)
	meta, ok := s.ScaffoldMetadata()
	if !ok || !meta.JSON || !meta.StrictJSON || !meta.DeleteNoContent || !meta.HasAuthorize || !meta.HasScopeQuery ||
		!meta.HasBeforeMarshal || len(meta.WritableActions) != 3 {
		t.Fatalf("unexpected scaffold: %+v", meta)
	}
	if got := Source().Migrations(); len(got) != 1 {
		t.Fatalf("Source registers %d migrations", len(got))
	}
}

func TestEgressExamples(t *testing.T) {
	if WebhookClient() == nil {
		t.Fatal("no client")
	}
	err := SendWebhook(context.Background(), "http://example.com/hook", nil)
	if err == nil || !IsEgressBlocked(err) || !errors.Is(err, client.ErrEgressBlocked) {
		t.Fatalf("an http URL must be refused by the https-only policy, got %v", err)
	}
}

// The orm topic's rule refuses a second row with the same owner and name.
func TestItemRules(t *testing.T) {
	ctx := context.Background()
	_, items := openItems(t)
	AddItemRules(items)
	first, err := InsertNotDone(ctx, items, "Draft")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := items.Get(ctx, first.ID)
	if err != nil || stored.Created.IsZero() || stored.Modified.IsZero() {
		t.Fatalf("timestamps were not stored: %+v, %v", stored, err)
	}
	again := &Item{Name: "Draft"}
	saved, err := items.Save(ctx, again, orm.WriteZero("done"))
	if err != nil || saved || len(again.Errors()) == 0 {
		t.Fatalf("a duplicate: saved %v, errors %v, %v", saved, again.Errors(), err)
	}
}

// The errors topic's validator refuses a value of the wrong JSON type.
func TestNameValidator(t *testing.T) {
	v := NameValidator()
	for value, ok := range map[any]bool{"Draft": true, int64(12): false, true: false, "  ": false, nil: false} {
		if errs := v.Validate(map[string]any{"name": value}, true); (len(errs) == 0) != ok {
			t.Errorf("%#v: %v", value, errs)
		}
	}
	if len(v.Validate(map[string]any{}, true)) == 0 || len(v.Validate(map[string]any{}, false)) != 0 {
		t.Error("name must be required on create only")
	}
}
