package querytest

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

type lockSeat struct {
	orm.Entity
	ID        int    `orm:"id"`
	EventCode string `orm:"event_code"`
	Remaining int    `orm:"remaining"`
}

func TestQueryEpilogAndForUpdate(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := "orm_epilog_" + kind
		cfg, err := datasource.ParseDSN(dsn)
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
		ctx := context.Background()

		ddl := `CREATE TABLE lock_seats (id INTEGER PRIMARY KEY AUTOINCREMENT, event_code VARCHAR(40) NOT NULL, remaining INT NOT NULL)`
		switch kind {
		case "mysql":
			ddl = `CREATE TABLE lock_seats (id INT AUTO_INCREMENT PRIMARY KEY, event_code VARCHAR(40) NOT NULL, remaining INT NOT NULL)`
		case "postgres":
			ddl = `CREATE TABLE lock_seats (id SERIAL PRIMARY KEY, event_code VARCHAR(40) NOT NULL, remaining INT NOT NULL)`
		}
		if _, err := conn.Execute(ctx, ddl); err != nil {
			t.Fatal(err)
		}

		seats := orm.NewTable[lockSeat](orm.TableConfig{
			Alias: "LockSeats", Table: "lock_seats", Connection: name,
		})
		s := &lockSeat{EventCode: "GOCON", Remaining: 10}
		if _, err := seats.Save(ctx, s); err != nil {
			t.Fatal(err)
		}

		if kind == "sqlite" {
			// SQLite does not support FOR UPDATE syntax, so verify SQL compilation via SelectQuery
			// and verify Epilog(nil) clears it cleanly.
			q := seats.Find().Where(map[string]any{"LockSeats.id": s.ID}).ForUpdate()
			sqlText, err := q.SQL(ctx)
			if err != nil {
				t.Fatalf("SQL(ForUpdate): %v", err)
			}
			if !strings.HasSuffix(strings.TrimSpace(sqlText), "FOR UPDATE") {
				t.Fatalf("SQL = %q, want trailing FOR UPDATE", sqlText)
			}
			skipSQL, err := q.Epilog("FOR UPDATE SKIP LOCKED").SQL(ctx)
			if err != nil {
				t.Fatalf("SQL(Epilog): %v", err)
			}
			if !strings.HasSuffix(strings.TrimSpace(skipSQL), "FOR UPDATE SKIP LOCKED") {
				t.Fatalf("SQL = %q, want trailing FOR UPDATE SKIP LOCKED", skipSQL)
			}
			cleared, err := q.Epilog(nil).First(ctx)
			if err != nil || cleared == nil || cleared.Remaining != 10 {
				t.Fatalf("cleared query = %+v, err=%v", cleared, err)
			}
			return
		}

		// On MySQL and PostgreSQL, run a real SELECT ... FOR UPDATE inside Transactional.
		if err := conn.Transactional(ctx, func(txCtx context.Context) error {
			q := seats.Find().Where(map[string]any{"LockSeats.id": s.ID}).ForUpdate()
			sqlText, err := q.SQL(txCtx)
			if err != nil {
				return err
			}
			if !strings.HasSuffix(strings.TrimSpace(sqlText), "FOR UPDATE") {
				t.Fatalf("SQL = %q, want trailing FOR UPDATE", sqlText)
			}
			locked, err := q.FirstOrFail(txCtx)
			if err != nil {
				return err
			}
			locked.Remaining -= 3
			locked.SetDirty("remaining", true)
			_, err = seats.Save(txCtx, locked)
			return err
		}); err != nil {
			t.Fatalf("Transactional ForUpdate: %v", err)
		}

		got, err := seats.Get(ctx, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Remaining != 7 {
			t.Fatalf("Remaining = %d, want 7", got.Remaining)
		}
	})
}
