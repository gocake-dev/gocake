package adaptertest

import (
	"bytes"
	"context"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

func newTestIO() (*console.ConsoleIo, *bytes.Buffer, *bytes.Buffer) {
	var out, errBuf bytes.Buffer
	io := console.NewConsoleIo(
		console.NewConsoleOutput(&out),
		console.NewConsoleOutput(&errBuf),
		nil,
	)
	return io, &out, &errBuf
}

func newSqliteAdapter(t *testing.T) *migrations.SqliteAdapter {
	t.Helper()
	conn, err := database.Open("test", testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	a, err := migrations.NewSqliteAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return a
}

func newMysqlAdapter(t *testing.T) *migrations.MysqlAdapter {
	t.Helper()
	conn, err := database.Open("test", testdb.New(t, "mysql"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	a, err := migrations.NewMysqlAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return a
}

func newPostgresAdapter(t *testing.T) *migrations.PostgresAdapter {
	t.Helper()
	conn, err := database.Open("test", testdb.New(t, "postgres"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	a, err := migrations.NewPostgresAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return a
}

func mustSave(t *testing.T, table *migrations.Table) {
	t.Helper()
	if err := table.Save(context.Background()); err != nil {
		t.Fatalf("save %s: %v", table.Name(), err)
	}
}

func mustCreate(t *testing.T, table *migrations.Table) {
	t.Helper()
	if err := table.Create(context.Background()); err != nil {
		t.Fatalf("create %s: %v", table.Name(), err)
	}
}

func mustUpdate(t *testing.T, table *migrations.Table) {
	t.Helper()
	if err := table.Update(context.Background()); err != nil {
		t.Fatalf("update %s: %v", table.Name(), err)
	}
}

func mustExec(t *testing.T, a migrations.Adapter, sql string, params ...any) {
	t.Helper()
	if _, err := a.Execute(context.Background(), sql, params...); err != nil {
		t.Fatalf("execute %q: %v", sql, err)
	}
}
