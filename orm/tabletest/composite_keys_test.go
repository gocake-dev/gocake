package tabletest

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Increment is a row of the composite_increments fixture: its key is
// (id, account_id), id auto-incrementing.
type Increment struct {
	orm.Entity
	ID        int
	AccountID int
	Name      *string
}

// Ports: ORM/TableTest::testSetPrimaryKey
// A table's primary key is one column by default ("id"), or the columns
// it is configured with, several for a composite key; the list returned
// is the caller's copy.
func TestTablePrimaryKeyConfig(t *testing.T) {
	if got := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Users"}).PrimaryKey(); !slices.Equal(got, []string{"id"}) {
		t.Errorf("default PrimaryKey() = %q", got)
	}
	if got := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Users", PrimaryKey: []string{"thingID"}}).PrimaryKey(); !slices.Equal(got, []string{"thingID"}) {
		t.Errorf("PrimaryKey() = %q", got)
	}
	table := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Users", PrimaryKey: []string{"thingID", "user_id"}})
	got := table.PrimaryKey()
	if !slices.Equal(got, []string{"thingID", "user_id"}) {
		t.Fatalf("PrimaryKey() = %q", got)
	}
	got[0] = "changed"
	if again := table.PrimaryKey(); again[0] != "thingID" {
		t.Errorf("PrimaryKey() shares its slice: %q", again)
	}
}

// Ports: ORM/Query/CompositeKeysTest::testSaveNewEntity
// An entity carrying each column of a composite key is inserted with
// that key, and the row reads back as the entity that was saved.
func TestCompositeKeySaveNewEntity(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		articles, _, _ := ormtest.SeedCompositeKeys(t, kind, dsn)
		author, title, body := 3, "Fifth Article", "Fifth Article Body"
		entity := &ormtest.SiteArticle{ID: 5, SiteID: 1, Title: &title, Body: &body, AuthorID: &author}
		if ok, err := articles.Save(ctx, entity); !ok || err != nil {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		if entity.ID != 5 || entity.SiteID != 1 {
			t.Errorf("key after save = (%d, %d)", entity.ID, entity.SiteID)
		}
		row, err := articles.Find().Where(map[string]any{"id": 5, "site_id": 1}).First(ctx)
		if err != nil || row == nil {
			t.Fatalf("First = %v, %v", row, err)
		}
		if *row.Title != title || *row.Body != body || *row.AuthorID != author {
			t.Errorf("row = %q %q %d", *row.Title, *row.Body, *row.AuthorID)
		}
	})
}

// Ports: ORM/Query/CompositeKeysTest::testSaveNewEntityMissingKey, ORM/Query/CompositeKeysTest::testSaveNewErrorCompositeKeyNoIncrement
// A composite key with a column that has no value and that the database
// does not number cannot be inserted: the error names the values given
// and the columns expected, and no row is written.
func TestCompositeKeySaveMissingKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		articles, _, _ := ormtest.SeedCompositeKeys(t, kind, dsn)
		title, body, author := "Fifth Article", "Fifth Article Body", 3
		_, err := articles.Save(ctx, &ormtest.SiteArticle{ID: 5, Title: &title, Body: &body, AuthorID: &author})
		want := "cannot insert row, some of the primary key values are missing. Got (5, ), expecting (id, site_id)"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Save without site_id = %v, want %q", err, want)
		}
		testTitle := "testing"
		_, err = articles.Save(ctx, &ormtest.SiteArticle{SiteID: 1, AuthorID: &author, Title: &testTitle})
		want = "cannot insert row, some of the primary key values are missing. Got (1, ), expecting (id, site_id)"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Save without id = %v, want %q", err, want)
		}
		if n, err := articles.Find().Count(ctx); err != nil || n != 4 {
			t.Errorf("Count = %d, %v; want the 4 fixture rows", n, err)
		}
	})
}

// Ports: ORM/Query/CompositeKeysTest::testSaveNewCompositeKeyIncrement
// The auto-incrementing column of a composite key is numbered by the
// database and read back into the entity, next to the column given.
// SQLite numbers no column of a composite key, so there the save fails
// as for any column without a value (CakePHP skips the case on SQLite).
func TestCompositeKeySaveIncrement(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, _, name := ormtest.SeedCompositeKeys(t, kind, dsn)
		table := orm.NewTable[Increment](orm.TableConfig{Alias: "CompositeIncrements", Connection: name, PrimaryKey: []string{"id", "account_id"}})
		guy := "new guy"
		thing := &Increment{AccountID: 3, Name: &guy}
		ok, err := table.Save(ctx, thing)
		if kind == "sqlite" {
			if ok || err == nil || !strings.Contains(err.Error(), "Got (3, ), expecting (id, account_id)") {
				t.Errorf("Save on SQLite = %v, %v; want the missing key error", ok, err)
			}
			return
		}
		if !ok || err != nil {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		if thing.ID == 0 || thing.AccountID != 3 {
			t.Errorf("entity after save = %+v, want a numbered id and account 3", thing)
		}
		got, err := table.Get(ctx, []any{thing.ID, 3})
		if err != nil || *got.Name != guy {
			t.Errorf("Get(%d, 3) = %+v, %v", thing.ID, got, err)
		}
	})
}

// Ports: ORM/Query/CompositeKeysTest::testDelete
// Get takes a composite key as its values in the key's order, and Delete
// removes the one row with each key column matching: (1, 1) goes, the
// (1, 2) saved beside it stays.
func TestCompositeKeyDelete(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, authors, _ := ormtest.SeedCompositeKeys(t, kind, dsn)
		if ok, err := authors.Save(ctx, &ormtest.SiteAuthor{ID: 1, SiteID: 2}); !ok || err != nil {
			t.Fatalf("Save (1, 2) = %v, %v", ok, err)
		}
		entity, err := authors.Get(ctx, []any{1, 1})
		if err != nil {
			t.Fatal(err)
		}
		if entity.Name != "mark" {
			t.Errorf("Get(1, 1) = %+v", entity)
		}
		if ok, err := authors.Delete(ctx, entity); !ok || err != nil {
			t.Fatalf("Delete = %v, %v", ok, err)
		}
		if n, err := authors.Find().Count(ctx); err != nil || n != 4 {
			t.Errorf("Count = %d, %v; want 4", n, err)
		}
		if gone, err := authors.Find().Where(map[string]any{"id": 1, "site_id": 1}).First(ctx); gone != nil || err != nil {
			t.Errorf("(1, 1) after delete = %+v, %v", gone, err)
		}
		if kept, err := authors.Get(ctx, []any{1, 2}); err != nil || kept.SiteID != 2 {
			t.Errorf("(1, 2) after delete = %+v, %v", kept, err)
		}
	})
}

// A stored entity with a composite key is updated by all of its key
// columns: changing (3, 2) leaves (3, 1)'s namesake rows alone. A key
// with fewer values than the key has columns is refused before any query.
func TestCompositeKeyUpdateAndGet(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		articles, authors, _ := ormtest.SeedCompositeKeys(t, kind, dsn)
		if ok, err := authors.Save(ctx, &ormtest.SiteAuthor{ID: 3, SiteID: 1, Name: "other"}); !ok || err != nil {
			t.Fatalf("Save (3, 1) = %v, %v", ok, err)
		}
		jose, err := authors.Get(ctx, []any{3, 2})
		if err != nil {
			t.Fatal(err)
		}
		jose.Name = "josé"
		jose.SetDirty("name", true)
		if ok, err := authors.Save(ctx, jose); !ok || err != nil {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		other, err := authors.Get(ctx, []any{3, 1})
		if err != nil || other.Name != "other" {
			t.Errorf("(3, 1) = %+v, %v; the update reached it", other, err)
		}
		if again, err := authors.Get(ctx, []any{3, 2}); err != nil || again.Name != "josé" {
			t.Errorf("(3, 2) = %+v, %v", again, err)
		}
		_, err = articles.Get(ctx, 1)
		var invalid *datasource.InvalidPrimaryKeyError
		if !errors.As(err, &invalid) || err.Error() != "record not found in table `site_articles` with primary key `[1]`" {
			t.Errorf("Get(1) = %v, want an InvalidPrimaryKeyError", err)
		}
		_, err = articles.Get(ctx, []any{1, 9})
		var notFound *datasource.RecordNotFoundError
		if !errors.As(err, &notFound) {
			t.Errorf("Get(1, 9) = %v, want a RecordNotFoundError", err)
		}
	})
}

// A belongsToMany whose foreignKey column count does not match its source's
// composite primary key panics with Association::_joinCondition's message.
func TestCompositeKeyBelongsToManyRefused(t *testing.T) {
	articles := orm.NewTable[ormtest.SiteArticle](orm.TableConfig{Alias: "SiteArticles", PrimaryKey: []string{"id", "site_id"}})
	authors := orm.NewTable[ormtest.SiteAuthor](orm.TableConfig{Alias: "SiteAuthors", PrimaryKey: []string{"id", "site_id"}})
	defer func() {
		r := recover()
		if s, _ := r.(string); !strings.Contains(s, "Cannot match provided foreignKey") {
			t.Errorf("panic = %v, want mismatched foreignKey panic", r)
		}
	}()
	orm.AddBelongsToMany(articles, "SiteAuthors", authors, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "author_id"})
}

// optionalSiteAuthor is a site_authors row whose site_id may be nil, as a
// CakePHP entity's key property may be null.
type optionalSiteAuthor struct {
	orm.Entity
	ID     int
	Name   string
	SiteID *int
}

// A zero in one column of a stored entity's composite key is a value, not
// a missing key: a row (5, 0) that was read is updated by Save, not inserted again (a
// duplicate key), and Delete removes it. Only clearing every key column
// makes a stored entity new again. A stored entity missing a key column
// (nil, or left out by a partial select) cannot be deleted or updated,
// the errors of Table::_processDelete and Table::_update.
func TestCompositeKeyZeroColumnIsStored(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, authors, name := ormtest.SeedCompositeKeys(t, kind, dsn)
		c, _ := datasource.Get(name)
		if _, err := c.(*database.Connection).Execute(ctx, "INSERT INTO site_authors (id, name, site_id) VALUES (5, 'zero', 0)"); err != nil {
			t.Fatal(err)
		}
		zero, err := authors.Get(ctx, []any{5, 0})
		if err != nil {
			t.Fatal(err)
		}
		if authors.IsNew(zero) {
			t.Error("IsNew of the stored (5, 0) = true")
		}
		zero.Name = "renamed"
		zero.SetDirty("name", true)
		if ok, err := authors.Save(ctx, zero); !ok || err != nil {
			t.Fatalf("Save of the stored (5, 0) = %v, %v; want an update", ok, err)
		}
		if n, err := authors.Find().Count(ctx); err != nil || n != 5 {
			t.Errorf("Count = %d, %v; want 5 (no second row)", n, err)
		}
		if again, err := authors.Get(ctx, []any{5, 0}); err != nil || again.Name != "renamed" {
			t.Errorf("(5, 0) = %+v, %v", again, err)
		}
		if ok, err := authors.Delete(ctx, zero); !ok || err != nil {
			t.Fatalf("Delete of (5, 0) = %v, %v", ok, err)
		}
		if gone, err := authors.Find().Where(map[string]any{"id": 5, "site_id": 0}).First(ctx); gone != nil || err != nil {
			t.Errorf("(5, 0) after delete = %+v, %v", gone, err)
		}

		cleared, err := authors.Get(ctx, []any{1, 1})
		if err != nil {
			t.Fatal(err)
		}
		cleared.ID, cleared.SiteID = 0, 0
		if !authors.IsNew(cleared) {
			t.Error("IsNew of a stored entity with every key column cleared = false")
		}

		optional := orm.NewTable[optionalSiteAuthor](orm.TableConfig{Alias: "SiteAuthors", Table: "site_authors", Connection: name, PrimaryKey: []string{"id", "site_id"}})
		jose, err := optional.Get(ctx, []any{3, 2})
		if err != nil {
			t.Fatal(err)
		}
		jose.SiteID = nil
		if optional.IsNew(jose) {
			t.Error("IsNew of a stored entity with a nil key column = true")
		}
		if ok, err := optional.Delete(ctx, jose); ok || err == nil || !strings.Contains(err.Error(), "deleting requires all primary key values") {
			t.Errorf("Delete with a nil key column = %v, %v", ok, err)
		}
		jose.Name = "josé"
		jose.SetDirty("name", true)
		if ok, err := optional.Save(ctx, jose); ok || err == nil || !strings.Contains(err.Error(), "all primary key values are needed for updating") {
			t.Errorf("Save with a nil key column = %v, %v", ok, err)
		}
		partial, err := authors.Find().Select("SiteAuthors.name", "SiteAuthors.site_id").Where(map[string]any{"id": 4}).First(ctx)
		if err != nil || partial == nil {
			t.Fatalf("partial First = %+v, %v", partial, err)
		}
		if ok, err := authors.Delete(ctx, partial); ok || err == nil || !strings.Contains(err.Error(), "deleting requires all primary key values") {
			t.Errorf("Delete of an entity read without its id = %v, %v", ok, err)
		}
		if n, err := authors.Find().Count(ctx); err != nil || n != 4 {
			t.Errorf("Count = %d, %v; want the 4 fixture rows", n, err)
		}
	})
}
