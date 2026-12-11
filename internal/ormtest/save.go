package ormtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// User is an entity of a users table with an auto-increment key.
type User struct {
	ID       int
	Username string
	Password string
	Created  time.Time
	Updated  *time.Time
}

// ProtectedArticle opens only title and body to request data.
type ProtectedArticle struct {
	ID       int
	Title    string
	Body     string
	AuthorID int
}

func (ProtectedArticle) Accessible() map[string]bool {
	return map[string]bool{"title": true, "body": true}
}

// SqliteSchema registers a fresh SQLite database under a connection named
// after the test, runs ddl in it and returns the connection name: request
// data for a time.Time field is marshalled by its column's type, so the
// table needs a schema.
func SqliteSchema(t *testing.T, ddl ...string) string {
	t.Helper()
	name := "orm_schema_" + strings.ReplaceAll(t.Name(), "/", "_")
	config, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig(name, config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range ddl {
		if _, err := c.(*database.Connection).Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return name
}

func Ptr[T any](v T) *T { return &v }

func Deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}
