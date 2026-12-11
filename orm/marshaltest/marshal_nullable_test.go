package marshaltest

import (
	"context"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Memo has a nullable column of each kind a form posts as text.
type Memo struct {
	orm.Entity
	ID       int
	Body     *string
	Priority *int
	Done     *bool
	DueAt    *time.Time
	Comment  string
}

// An empty form field for a nullable text column is the empty string, as
// StringType::marshal keeps "": storing NULL instead would silently change
// the data. Every other type reads "" as null (IntegerType, BoolType,
// DateTimeType::marshal), pointer or not.
func TestMarshalEmptyStringIntoNullableFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "body VARCHAR(50) NULL, priority INTEGER NULL, done BOOLEAN NULL, due_at TIMESTAMP NULL, comment VARCHAR(50) NULL", "memos")
		memos := orm.NewTable[Memo](orm.TableConfig{Alias: "Memos", Connection: name})
		data := map[string]any{"body": "", "priority": "", "done": "", "due_at": "", "comment": ""}
		n := ormtest.MustNewEntity(t, memos, data)
		if n.Body == nil || *n.Body != "" {
			t.Fatalf("Body = %v; want a pointer to \"\"", n.Body)
		}
		if n.Priority != nil || n.Done != nil || n.DueAt != nil {
			t.Errorf("Priority %v, Done %v, DueAt %v; want nil", n.Priority, n.Done, n.DueAt)
		}
		if ok, err := memos.Save(ctx, n); err != nil || !ok {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		stored, err := memos.Get(ctx, n.ID)
		if err != nil {
			t.Fatal(err)
		}
		if stored.Body == nil || *stored.Body != "" {
			t.Errorf("stored Body = %v; want \"\"", stored.Body)
		}
		if stored.Priority != nil || stored.Done != nil || stored.DueAt != nil {
			t.Errorf("stored Priority %v, Done %v, DueAt %v; want NULL", stored.Priority, stored.Done, stored.DueAt)
		}

		body := "text"
		stored.Body = &body
		ormtest.MustPatchEntity(t, memos, stored, map[string]any{"body": ""})
		if stored.Body == nil || *stored.Body != "" || !stored.IsDirty("body") {
			t.Errorf("patched Body = %v (dirty %v); want \"\" and dirty", stored.Body, stored.IsDirty("body"))
		}
	})
}
