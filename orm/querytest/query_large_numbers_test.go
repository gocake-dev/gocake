package querytest

import (
	"context"
	"regexp"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// datatype is a row of the datatypes table: decimals kept as text.
type datatype struct {
	orm.Entity
	ID       int64
	Cost     *string
	Fraction *string
	Tiny     int
	Small    int
}

// Ports: ORM/Query/SelectQueryTest::testSelectLargeNumbers
// A decimal column keeps every digit of a value given as text, and a
// float given for it is written and matched as CakePHP writes a float
// (14 significant digits), so that money and measurements round-trip
// exactly and a float in a condition finds the row a float saved.
// CakePHP skips SQLite (its decimals hold 16 digits); so does this test.
func TestSelectLargeNumbers(t *testing.T) {
	for _, kind := range []string{"mysql", "postgres"} {
		t.Run(kind, func(t *testing.T) {
			dsn := testdb.New(t, kind)
			name := ormtest.Connect(t, kind, dsn)
			c, _ := datasource.Get(name)
			conn := c.(*database.Connection)
			ctx := context.Background()
			pk := map[string]string{"mysql": "BIGINT AUTO_INCREMENT PRIMARY KEY", "postgres": "BIGSERIAL PRIMARY KEY"}[kind]
			if _, err := conn.Execute(ctx, "CREATE TABLE datatypes (id "+pk+", cost DECIMAL(20,1) NULL, "+
				"fraction DECIMAL(20,19) NULL, floaty FLOAT NULL, small SMALLINT NULL, tiny SMALLINT NULL)"); err != nil {
				t.Fatal(err)
			}
			table := orm.NewTable[datatype](orm.TableConfig{Alias: "Datatypes", Connection: name})

			big := "1234567890123456789.2"
			entity, err := table.NewEntity(ctx, map[string]any{})
			if err != nil {
				t.Fatal(err)
			}
			entity.Cost = &big
			entity.Tiny = 1
			entity.Small = 10
			if ok, err := table.Save(ctx, entity); err != nil || !ok {
				t.Fatalf("save: %v %v", ok, err)
			}
			out, err := table.Find().Where(map[string]any{"cost": big}).First(ctx)
			if err != nil {
				t.Fatalf("a record with cost %s: %v", big, err)
			}
			if out.Cost == nil || *out.Cost != big {
				t.Errorf("cost %v, want %s", out.Cost, big)
			}

			for _, c := range []struct {
				value any
				want  *regexp.Regexp
			}{
				{"0.1234567890123456789", regexp.MustCompile(`^0?\.1234567890123456789$`)},
				// There will be loss of precision when a float is given.
				{0.1234567890123456789, regexp.MustCompile(`^0?\.123456789012350+$`)},
			} {
				entity, err := table.NewEntity(ctx, map[string]any{"fraction": c.value})
				if err != nil {
					t.Fatal(err)
				}
				if ok, err := table.Save(ctx, entity); err != nil || !ok {
					t.Fatalf("save %v: %v %v", c.value, ok, err)
				}
				out, err := table.Find().Where(map[string]any{"fraction": c.value}).First(ctx)
				if err != nil {
					t.Fatalf("a record with fraction %v: %v", c.value, err)
				}
				if out.Fraction == nil || !c.want.MatchString(*out.Fraction) {
					t.Errorf("fraction %v for %v, want %s", out.Fraction, c.value, c.want)
				}
			}
		})
	}
}
