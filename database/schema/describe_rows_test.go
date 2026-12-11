package schema

import (
	"context"
	"database/sql"
	"reflect"
	"slices"
	"testing"
)

// The cases in this file describe tables the test servers cannot create:
// MySQL 8's expression key parts and SRID attributes (the MySQL test server
// is MariaDB) and PostGIS columns (the PostgreSQL test server has no PostGIS).
// They feed the dialect the rows those servers report for CakePHP's test
// tables, through the same functions DescribeColumns and DescribeIndexes run
// on the rows they read. TestMysqlDescribeExpressionIndexes runs the same
// tables on a real MySQL 8 when the test server is one.

// row builds a result row; a key that is absent reads as SQL NULL.
func row(kv ...string) map[string]sql.NullString {
	r := map[string]sql.NullString{}
	for i := 0; i+1 < len(kv); i += 2 {
		r[kv[i]] = sql.NullString{String: kv[i+1], Valid: true}
	}
	return r
}

// Ports: Database/Schema/MysqlSchemaDialectTest::testDescribeTableConditionalConstraint
//
// MySQL 8 lists an expression key part of a unique constraint in SHOW
// INDEXES with no column name. Describing the table must keep the constraint
// with its real columns, not fail on the missing name or drop the constraint,
// so that a schema read back still knows config_id is (partly) unique.
func TestMysqlIndexesConditionalConstraint(t *testing.T) {
	d := offlineMysqlDialect(t)
	columns, err := d.columnsFromRows([]map[string]sql.NullString{
		row("Field", "id", "Type", "int", "Null", "NO", "Key", "PRI", "Extra", "auto_increment"),
		row("Field", "config_id", "Type", "int unsigned", "Null", "NO", "Key", "MUL"),
		row("Field", "status", "Type", "enum('new','processing','completed','failed')", "Null", "NO", "Default", "new"),
	})
	if err != nil {
		t.Fatal(err)
	}
	table := NewTableSchema("conditional_constraint", columns...)
	err = addDescribedIndexes(table, mysqlIndexes([]map[string]sql.NullString{
		row("Key_name", "PRIMARY", "Non_unique", "0", "Seq_in_index", "1", "Column_name", "id", "Index_type", "BTREE"),
		row("Key_name", "unique_index", "Non_unique", "0", "Seq_in_index", "1", "Column_name", "config_id", "Index_type", "BTREE"),
		row("Key_name", "unique_index", "Non_unique", "0", "Seq_in_index", "2", "Index_type", "BTREE",
			"Expression", "(case when ((`status` = _utf8mb4'new') or (`status` = _utf8mb4'processing')) then `status` end)"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	c, err := table.Constraint("unique_index")
	if ix, ok := c.(*Index); err != nil || !ok || ix.Type != ConstraintUnique || !slices.Equal(ix.Columns, []string{"config_id"}) {
		t.Errorf("unique_index = %+v, %v", c, err)
	}
}

// Ports: Database/Schema/MysqlSchemaDialectTest::testDescribeTableFunctionalIndex
//
// An index made only of an expression has no column at all; it is still an
// index of the table (with no columns), and the generated column it is built
// on reads as an ordinary string column.
func TestMysqlIndexesFunctionalIndex(t *testing.T) {
	d := offlineMysqlDialect(t)
	columns, err := d.columnsFromRows([]map[string]sql.NullString{
		row("Field", "id", "Type", "int", "Null", "NO", "Key", "PRI", "Extra", "auto_increment"),
		row("Field", "properties", "Type", "json", "Null", "YES"),
		row("Field", "child_ids", "Type", "varchar(400)", "Collation", "utf8mb4_0900_ai_ci", "Null", "YES", "Extra", "VIRTUAL GENERATED"),
	})
	if err != nil {
		t.Fatal(err)
	}
	table := NewTableSchema("functional_index", columns...)
	err = addDescribedIndexes(table, mysqlIndexes([]map[string]sql.NullString{
		row("Key_name", "PRIMARY", "Non_unique", "0", "Seq_in_index", "1", "Column_name", "id", "Index_type", "BTREE"),
		row("Key_name", "child_ids_idx", "Non_unique", "1", "Seq_in_index", "1", "Index_type", "BTREE",
			"Expression", "cast(`child_ids` as unsigned array)"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if col, err := table.Column("child_ids"); err != nil || col.Type != TypeString {
		t.Errorf("child_ids = %+v, %v", col, err)
	}
	if ix, err := table.Index("child_ids_idx"); err != nil || ix.Type != IndexIndex || len(ix.Columns) != 0 {
		t.Errorf("child_ids_idx = %+v, %v", ix, err)
	}
}

// Ports: Database/Schema/MysqlSchemaDialectTest::testDescribeTableGeometry
//
// MySQL 8 restricts a spatial column to one spatial reference system with
// SRID n, and ST_GEOMETRY_COLUMNS reports it (NULL when none was declared).
// A described column must carry that SRID so that the schema written back
// declares it again; a function default loses its charset marker as other
// spatial defaults do. (CakePHP's expectation swaps the null SRID of geo_line
// and the 0 of geo_geometry, which its loose comparison cannot tell apart;
// here geo_geometry, declared SRID 0, is 0 and geo_line has none.)
func TestMysqlDescribeGeometrySrid(t *testing.T) {
	d := offlineMysqlDialect(t)
	columns, err := d.columnsFromRows([]map[string]sql.NullString{
		row("Field", "id", "Type", "int", "Null", "YES"),
		row("Field", "geo_line", "Type", "linestring", "Null", "YES"),
		row("Field", "geo_geometry", "Type", "geometry", "Null", "YES"),
		row("Field", "geo_point", "Type", "point", "Null", "YES",
			"Default", `st_geometryfromtext(_utf8mb4\'POINT(10 10)\')`, "Extra", "DEFAULT_GENERATED"),
		row("Field", "geo_polygon", "Type", "polygon", "Null", "YES"),
	})
	if err != nil {
		t.Fatal(err)
	}
	columns = withSrids(columns, map[string]int{"geo_geometry": 0, "geo_point": 4236, "geo_polygon": 4236})
	table := NewTableSchema("schema_geometry", columns...)
	for _, want := range []Column{
		{Name: "id", Type: TypeInteger, Null: new(true)},
		{Name: "geo_line", Type: TypeLinestring, Null: new(true)},
		{Name: "geo_geometry", Type: TypeGeometry, Null: new(true), Srid: new(0)},
		{Name: "geo_point", Type: TypePoint, Null: new(true), Default: "st_geometryfromtext('POINT(10 10)')", Srid: new(4236)},
		{Name: "geo_polygon", Type: TypePolygon, Null: new(true), Srid: new(4236)},
	} {
		got, err := table.Column(want.Name)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("column %s = %+v, %v; want %+v", want.Name, got, err, want)
		}
	}
}

// MariaDB and MySQL before 8.0.1 have no ST_GEOMETRY_COLUMNS: describing a
// spatial column there must not query it (the query would fail the whole
// describe) and reports no SRID.
func TestMysqlGeometryColumnsNeedMysql8(t *testing.T) {
	d := offlineMysqlDialect(t)
	for _, version := range []string{"5.5.5-10.11.6-MariaDB", "11.4.2-MariaDB", "5.7.44", "8.0.0"} {
		d.serverVersion = func(context.Context) (string, error) { return version, nil }
		srids, err := d.describeGeometryColumns(context.Background(), "schema_geometry")
		if err != nil || srids != nil {
			t.Errorf("%s: srids = %v, %v; want none and no query", version, srids, err)
		}
	}
}

// Ports: Database/Schema/PostgresSchemaDialectTest::testDescribeTableGeospatialTypes
//
// PostGIS records the shape and SRID of each geometry and geography column
// in its geometry_columns and geography_columns views (an unconstrained
// geography reads as SRID 0, a typed one as 4326 even when declared 0). A
// described column carries both, the shape spelt "Point" whatever case the
// view uses, so that migrations and bake can declare the column again.
func TestPostgresDescribePostgis(t *testing.T) {
	d := offlinePostgresDialect(t)
	for _, tt := range []struct {
		name, kind, shape string
		srid              int
		want              string
	}{
		{"geometry_geometry", "geometry", "GEOMETRY", 0, "Geometry"},
		{"geometry_point", "geometry", "POINT", 0, "Point"},
		{"geometry_point_4236", "geometry", "POINT", 4236, "Point"},
		{"geography_geometry", "geography", "Geometry", 0, "Geometry"},
		{"geography_point", "geography", "Point", 4326, "Point"},
		{"geography_point_0", "geography", "Point", 4326, "Point"},
	} {
		c, err := d.describe(postgresColumnRow{Name: tt.name, Type: tt.kind, Null: "YES", Postgis: &postgisColumn{Type: tt.shape, Srid: tt.srid}})
		if err != nil {
			t.Fatal(err)
		}
		table := NewTableSchema("ref_table", c)
		got, err := table.Column(tt.name)
		want := Column{Name: tt.name, Type: tt.kind, Null: new(true), GeometryType: tt.want, Srid: new(tt.srid)}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %+v, %v; want %+v", tt.name, got, err, want)
		}
	}
}
