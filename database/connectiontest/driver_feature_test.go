package connectiontest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Ports: Database/Driver/SqliteTest::testSupports, Database/Driver/MysqlTest::testSupports, Database/Driver/PostgresTest::testSupports
//
// Query builders and schema code choose their SQL by asking the driver
// what the server has; an answer that is wrong for the server's version
// writes SQL it refuses. Each answer is checked against the features
// version table, and the statements of the version-dependent features run
// exactly when the driver says they are there.
func TestDriverSupports(t *testing.T) {
	ctx := context.Background()
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		version, err := c.ServerVersion(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if version == "" {
			t.Fatal("ServerVersion is empty")
		}
		supports := func(f database.DriverFeature) bool {
			t.Helper()
			ok, err := c.Supports(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			if ok != c.Driver().Supports(f, version) {
				t.Fatalf("Connection.Supports(%s) and Driver.Supports disagree", f)
			}
			return ok
		}
		var versions map[database.DriverFeature]string
		var yes, no []database.DriverFeature
		switch kind {
		case "sqlite":
			versions = map[database.DriverFeature]string{
				database.FeatureCTE: "3.8.3", database.FeatureStringAgg: "3.44.0", database.FeatureWindow: "3.28.0",
			}
			yes = []database.DriverFeature{
				database.FeatureDisableConstraintWithoutTransaction, database.FeatureSavePoint,
				database.FeatureTruncateWithConstraints, database.FeatureGroupConcat,
				database.FeatureIntersect, database.FeatureExcept,
			}
			no = []database.DriverFeature{
				database.FeatureIntersectAll, database.FeatureExceptAll, database.FeatureJSON,
				database.FeatureSetOperationsOrderBy,
			}
		case "mysql":
			versions = map[database.DriverFeature]string{
				database.FeatureJSON: "5.7.0", database.FeatureCTE: "8.0.0", database.FeatureWindow: "8.0.0",
				database.FeatureStringAgg: "99.0.0", database.FeatureIntersect: "8.0.31",
				database.FeatureIntersectAll: "8.0.31", database.FeatureExcept: "8.0.31",
				database.FeatureExceptAll: "8.0.31",
			}
			if dbtest.IsMariaDB(t, c) {
				versions = map[database.DriverFeature]string{
					database.FeatureJSON: "10.2.7", database.FeatureCTE: "10.2.1", database.FeatureWindow: "10.2.0",
					database.FeatureStringAgg: "99.0.0", database.FeatureIntersect: "10.3.0",
					database.FeatureIntersectAll: "10.5.0", database.FeatureExcept: "10.3.0",
					database.FeatureExceptAll: "10.5.0",
				}
			}
			yes = []database.DriverFeature{
				database.FeatureDisableConstraintWithoutTransaction, database.FeatureSavePoint,
				database.FeatureGroupConcat,
			}
			no = []database.DriverFeature{database.FeatureTruncateWithConstraints}
		case "postgres":
			yes = []database.DriverFeature{
				database.FeatureCTE, database.FeatureJSON, database.FeatureSavePoint,
				database.FeatureTruncateWithConstraints, database.FeatureWindow, database.FeatureStringAgg,
				database.FeatureIntersect, database.FeatureIntersectAll, database.FeatureExcept,
				database.FeatureExceptAll, database.FeatureSetOperationsOrderBy,
			}
			no = []database.DriverFeature{
				database.FeatureGroupConcat, database.FeatureDisableConstraintWithoutTransaction,
			}
		}
		for f, minimum := range versions {
			if got, want := supports(f), database.CompareVersions(version, minimum) >= 0; got != want {
				t.Errorf("Supports(%s) on %s = %v, want %v (from %s)", f, version, got, want, minimum)
			}
		}
		for _, f := range yes {
			if !supports(f) {
				t.Errorf("Supports(%s) = false, want true", f)
			}
		}
		for _, f := range no {
			if supports(f) {
				t.Errorf("Supports(%s) = true, want false", f)
			}
		}

		// The server agrees with the answers.
		probes := map[database.DriverFeature]string{
			database.FeatureCTE:          "WITH x AS (SELECT 1 AS n) SELECT n FROM x",
			database.FeatureWindow:       "SELECT ROW_NUMBER() OVER (ORDER BY n) FROM (SELECT 1 AS n) t",
			database.FeatureIntersect:    "SELECT 1 INTERSECT SELECT 1",
			database.FeatureIntersectAll: "SELECT 1 INTERSECT ALL SELECT 1",
			database.FeatureExcept:       "SELECT 1 EXCEPT SELECT 2",
			database.FeatureExceptAll:    "SELECT 1 EXCEPT ALL SELECT 2",
		}
		for f, query := range probes {
			err := dbtest.QueryFailure(c.Query(ctx, query))
			if ok := supports(f); ok != (err == nil) {
				t.Errorf("Supports(%s) = %v, but %q: %v", f, ok, query, err)
			}
		}
	})
}

// Ports: Database/Driver/MysqlTest::testVersion
//
// Older MariaDB servers report "5.5.5-" before their version for MySQL
// clients, and some a package suffix after a colon; compared as it is,
// such a version would make every MariaDB 10 look like MySQL 5.5.
func TestMysqlNormalizeVersion(t *testing.T) {
	d, err := database.NewDriver("Mysql", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	m := d.(*database.Mysql)
	cases := []struct {
		raw, want string
		mariadb   bool
	}{
		{"10.2.23-MariaDB", "10.2.23-MariaDB", true},
		{"5.5.5-10.2.23-MariaDB", "10.2.23-MariaDB", true},
		{"5.5.5-10.4.13-MariaDB-1:10.4.13+maria~focal", "10.4.13-MariaDB-1", true},
		{"8.0.0", "8.0.0", false},
	}
	for _, c := range cases {
		got := m.NormalizeVersion(c.raw)
		if got != c.want {
			t.Errorf("NormalizeVersion(%q) = %q, want %q", c.raw, got, c.want)
		}
		if m.IsMariadb(got) != c.mariadb {
			t.Errorf("IsMariadb(%q) = %v, want %v", got, !c.mariadb, c.mariadb)
		}
	}
	// The MariaDB table applies to MariaDB's version even when it arrives
	// with the prefix: 10.4 has INTERSECT, which MySQL has from 8.0.31.
	if !m.Supports(database.FeatureIntersect, "5.5.5-10.4.13-MariaDB-1:10.4.13+maria~focal") {
		t.Error("MariaDB 10.4 with the 5.5.5- prefix: no INTERSECT")
	}
	if m.Supports(database.FeatureIntersect, "8.0.30") {
		t.Error("MySQL 8.0.30: INTERSECT")
	}
}

// CompareVersions is PHP's version_compare, which CakePHP's feature checks
// use; the expectations are PHP's results.
func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"3.45.1", "3.44.0", 1},
		{"3.8.3", "3.28.0", -1},
		{"5.2", "5.2.0", -1},
		{"1.0", "1.0.0", -1},
		{"1.0rc1", "1.0", -1},
		{"1.0-dev", "1.0", -1},
		{"1.0pl1", "1.0", 1},
		{"1.0a", "1.0b", -1},
		{"1.0RC1", "1.0beta", 1},
		{"10.2.23-MariaDB", "10.2.7", 1},
		{"10.4.13-MariaDB-1", "10.5.0", -1},
		{"8.0.0", "8.0.0-MariaDB", 1},
		{"16.4 (Debian 16.4-1)", "10.0", 1},
		{"", "1", -1},
		{"1", "", 1},
		{"", "", 0},
	}
	for _, c := range cases {
		if got := database.CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
		if got := database.CompareVersions(c.b, c.a); got != -c.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", c.b, c.a, got, -c.want)
		}
	}
}
