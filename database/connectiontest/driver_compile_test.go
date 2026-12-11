package connectiontest

import (
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
)

// offlineConn is a connection to driver that never connects: compiling a
// query needs only the driver's dialect.
func offlineConn(t *testing.T, driver string) *database.Connection {
	t.Helper()
	c, err := database.NewConnection(map[string]any{"driver": driver, "name": "test", "database": "test"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A query is compiled for its connection's driver from a prepared copy:
// names are quoted and the dialect's rewrites applied first (here SQLite
// turns DISTINCT ON into GROUP BY), and the query itself keeps its parts,
// so compiling it again, or for another driver, starts from the original.
// A driver that compiled the query it was given in place would quote the
// names twice on the second run.
//
// Ports: Database/DriverTest::testCompileQuery
func TestCompileQueryTransformsACopy(t *testing.T) {
	cases := map[string]string{
		"Sqlite":   `SELECT "author_id" FROM "articles" GROUP BY "author_id"`,
		"Postgres": `SELECT DISTINCT ON ("author_id") "author_id" FROM "articles"`,
		"Mysql":    "SELECT `author_id` FROM `articles` GROUP BY `author_id`",
	}
	for driver, want := range cases {
		q := offlineConn(t, driver).SelectQuery().Select("author_id").DistinctOn("author_id").From("articles")
		for run := 1; run <= 2; run++ {
			if got, _ := dbtest.SQLOf(t, q); got != want {
				t.Errorf("%s run %d: %s\nwant %s", driver, run, got, want)
			}
		}
	}
}

// PostgreSQL refuses a select alias in HAVING, so the compiler writes the
// aliased function there instead; a condition on a column that is not an
// alias is left as it is. Names are quoted (gocake always quotes), the
// literal argument of COUNT is not.
//
// Ports: Database/Driver/PostgresTest::testHavingReplacesAlias, Database/Driver/PostgresTest::testHavingWhenNoAliasIsUsed
func TestPostgresHavingAlias(t *testing.T) {
	cases := map[string]string{
		"post_count":      `HAVING COUNT(posts.id) >= :c0`,
		"posts.author_id": `HAVING "posts"."author_id" >= :c0`,
	}
	for field, having := range cases {
		q := offlineConn(t, "Postgres").SelectQuery()
		q.Select("posts.author_id").SelectAs("post_count", q.Func().Count("posts.id")).
			GroupBy("posts.author_id").
			Having(database.NewQueryExpression(nil, nil, "").Gte(field, 2, "integer"))
		want := `SELECT "posts"."author_id", (COUNT(posts.id)) AS "post_count" GROUP BY "posts"."author_id" ` + having
		if got, _ := dbtest.SQLOf(t, q); got != want {
			t.Errorf("%s:\n got %s\nwant %s", field, got, want)
		}
	}
}
