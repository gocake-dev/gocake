package schema

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// A column's comment, collation and ON UPDATE value reach CREATE and ALTER
// statements as text, and they can come from a migration or a baked file
// someone else wrote. CakePHP writes them raw, so "*/" in a SQLite comment,
// or a comma in a collation, added a column of its own. gocake keeps
// CakePHP's SQL for the values those clauses take (a bare collation name,
// CURRENT_TIMESTAMP) and quotes anything else, so the server either reads
// it as one value or refuses the statement, and never runs the rest.
func TestColumnValuesCannotCarrySQL(t *testing.T) {
	type check struct {
		c Column
		// sql is what ColumnDefinitionSQL must write.
		sql string
		// valid says the server must accept the column.
		valid bool
	}
	checks := map[string][]check{
		"sqlite": {
			{Column{Name: "body", Type: TypeText, Comment: "a comment"}, `"body" TEXT /* a comment */`, true},
			{Column{Name: "body", Type: TypeText, Comment: "x */, evil INTEGER /* y"}, `"body" TEXT /* x * /, evil INTEGER /* y */`, true},
		},
		"mysql": {
			{Column{Name: "body", Type: TypeString, Length: new(10), Collate: "utf8mb4_bin"}, "`body` VARCHAR(10) COLLATE utf8mb4_bin", true},
			{Column{Name: "body", Type: TypeString, Length: new(10), Collate: "utf8mb4_bin, evil INT"}, "`body` VARCHAR(10) COLLATE `utf8mb4_bin, evil INT`", false},
			{Column{Name: "body", Type: TypeString, Length: new(10), Collate: "x` , evil INT, y VARCHAR(1) COLLATE `utf8mb4_bin"}, "`body` VARCHAR(10) COLLATE `x`` , evil INT, y VARCHAR(1) COLLATE ``utf8mb4_bin`", false},
			{Column{Name: "body", Type: TypeString, Length: new(10), Comment: "it's \\ fine"}, "`body` VARCHAR(10) COMMENT 'it''s \\\\ fine'", true},
			{Column{Name: "at", Type: TypeDatetime, OnUpdate: "CURRENT_TIMESTAMP"}, "`at` DATETIME ON UPDATE CURRENT_TIMESTAMP", true},
			{Column{Name: "at", Type: TypeDatetime, OnUpdate: "current_timestamp()"}, "`at` DATETIME ON UPDATE current_timestamp()", true},
			{Column{Name: "at", Type: TypeDatetime, OnUpdate: "CURRENT_TIMESTAMP, evil INT"}, "`at` DATETIME ON UPDATE 'CURRENT_TIMESTAMP, evil INT'", false},
		},
		"postgres": {
			{Column{Name: "body", Type: TypeString, Length: new(10), Collate: "C"}, `"body" VARCHAR(10) COLLATE "C"`, true},
			{Column{Name: "body", Type: TypeString, Length: new(10), Collate: `C", evil INTEGER, x TEXT COLLATE "C`}, `"body" VARCHAR(10) COLLATE "C"", evil INTEGER, x TEXT COLLATE ""C"`, false},
		},
	}
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, err := database.Open("test", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		d, err := NewDialect(conn)
		if err != nil {
			t.Fatal(err)
		}
		for i, ch := range checks[kind] {
			got := columnSQL(t, d, ch.c)
			if got != ch.sql {
				t.Errorf("ColumnDefinitionSQL(%+v) =\n%s\nwant\n%s", ch.c, got, ch.sql)
			}
			table := "things" + strings.Repeat("x", i)
			_, err := conn.Execute(ctx, "CREATE TABLE "+conn.Driver().QuoteIdentifier(table)+" ("+got+")")
			if ch.valid && err != nil {
				t.Errorf("CREATE TABLE with %s: %v", got, err)
				continue
			}
			if err != nil {
				continue // refused: nothing ran
			}
			if !ch.valid {
				t.Errorf("CREATE TABLE with %s was accepted; want it refused", got)
			}
			cols, err := d.DescribeColumns(ctx, table)
			if err != nil {
				t.Fatal(err)
			}
			if len(cols) != 1 || cols[0].Name != ch.c.Name {
				t.Errorf("CREATE TABLE with %s made columns %v, want only %s", got, cols, ch.c.Name)
			}
			if kind == "sqlite" && ch.c.Comment != "" {
				continue
			}
			if ch.c.Collate != "" && cols[0].Collate != ch.c.Collate {
				t.Errorf("collation read back %q, want %q", cols[0].Collate, ch.c.Collate)
			}
		}
	})
}
