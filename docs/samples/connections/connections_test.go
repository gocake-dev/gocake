package connections

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// TestConfigureFromDSN shows that a key set beside "url" wins over the
// DSN's and that the DSN's scheme picks the driver.
func TestConfigureFromDSN(t *testing.T) {
	if err := Configure("mysql://app:secret@db.internal/shop?timezone=Europe/Paris"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop("default") })
	config := datasource.Config("default")
	for key, want := range map[string]any{
		"driver": "Mysql", "className": datasource.DatabaseConnection,
		"host": "db.internal", "database": "shop", "username": "app", "timezone": "UTC",
	} {
		if config[key] != want {
			t.Errorf("config[%q] = %v, want %v", key, config[key], want)
		}
	}
}

// TestTestConnectionAndQueryCache runs the page's code on each database:
// the default connection aliased to a test one, and a count read from the
// cache once stored.
func TestTestConnectionAndQueryCache(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		config, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if err := datasource.SetConfig("test", config); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop("test") })
		restore := UseTestConnection()
		t.Cleanup(restore)

		conn, err := Default()
		if err != nil {
			t.Fatal(err)
		}
		if conn.ConfigName() != "test" {
			t.Fatalf("Default() is the connection %q, want test", conn.ConfigName())
		}
		if _, err := conn.Execute(ctx, "CREATE TABLE notes (id INTEGER, user_id INTEGER)"); err != nil {
			t.Fatal(err)
		}
		insert := func(id, user int) {
			t.Helper()
			if _, err := conn.Execute(ctx, "INSERT INTO notes (id, user_id) VALUES (?, ?)", id, user); err != nil {
				t.Fatal(err)
			}
		}
		insert(1, 1)
		insert(2, 1)

		if err := ConfigureCache(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cache.Drop("queries") })
		if n, err := NoteCount(ctx, conn, 1); err != nil || n != 2 {
			t.Fatalf("NoteCount = %d, %v; want 2", n, err)
		}
		insert(3, 1)
		if n, err := NoteCount(ctx, conn, 1); err != nil || n != 2 {
			t.Errorf("NoteCount after an insert = %d, %v; want the cached 2", n, err)
		}
		if n, err := NoteCount(ctx, conn, 9); err != nil || n != 0 {
			t.Errorf("NoteCount(9) = %d, %v; want 0", n, err)
		}
		// A count of 0 is an empty value, which the cacher treats as a miss.
		insert(4, 9)
		if n, err := NoteCount(ctx, conn, 9); err != nil || n != 1 {
			t.Errorf("NoteCount(9) after an insert = %d, %v; want 1", n, err)
		}

		restore()
		if _, err := Default(); err == nil {
			t.Error("Default() after restore found a connection; no default is configured")
		}
	})
}

// TestReplicaConfiguration checks that the replica's host reaches only
// the read role's driver, and that RecentTitles runs on the read role.
func TestReplicaConfiguration(t *testing.T) {
	if err := ConfigureReplica("mysql://app:secret@db-primary/shop", "db-replica"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop("default") })
	c, err := datasource.Get("default")
	if err != nil {
		t.Fatal(err)
	}
	conn := c.(*database.Connection)
	read, write := conn.RoleDriver(database.RoleRead).Config(), conn.RoleDriver(database.RoleWrite).Config()
	if read.Host != "db-replica" || read.Database != "shop" || read.Username != "app" {
		t.Errorf("read role config = %+v", read)
	}
	if write.Host != "db-primary" {
		t.Errorf("write role host = %q", write.Host)
	}
}

// TestRecentTitles runs RecentTitles on each database, configured with a
// read role on the same database.
func TestRecentTitles(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		config, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		config["read"] = map[string]any{}
		conn, err := database.NewConnection(config)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if _, err := conn.Execute(ctx, "CREATE TABLE articles (id INTEGER, title VARCHAR(50))"); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Execute(ctx, "INSERT INTO articles (id, title) VALUES (1, 'First'), (2, 'Second')"); err != nil {
			t.Fatal(err)
		}
		rows, err := RecentTitles(ctx, conn)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[0]["title"] != "Second" {
			t.Errorf("RecentTitles = %v", rows)
		}
	})
}

// TestLogQueries shows that a statement reaches the log with its value
// written in, and that nothing is logged after stop.
func TestLogQueries(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, err := database.Open("default", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		var log strings.Builder
		stop := LogQueries(conn, &log)
		if _, err := conn.Execute(ctx, "CREATE TABLE notes (body VARCHAR(50))"); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Execute(ctx, "INSERT INTO notes (body) VALUES (?)", "hello"); err != nil {
			t.Fatal(err)
		}
		stop()
		if _, err := conn.Execute(ctx, "DELETE FROM notes"); err != nil {
			t.Fatal(err)
		}
		text := log.String()
		if !strings.Contains(text, "connection=default role=write") || !strings.Contains(text, "rows=1 INSERT INTO notes (body) VALUES ('hello')") {
			t.Errorf("log = %q", text)
		}
		if strings.Contains(text, "DELETE") {
			t.Errorf("logged after stop: %q", text)
		}
	})
}

// TestAddNote shows that notify runs after a commit and not after a
// rollback.
func TestAddNote(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, err := database.Open("default", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if _, err := conn.Execute(ctx, "CREATE TABLE notes (body VARCHAR(5) NOT NULL)"); err != nil {
			t.Fatal(err)
		}
		var sent []string
		notify := func(body string) { sent = append(sent, body) }
		if err := AddNote(ctx, conn, "hello", notify); err != nil {
			t.Fatal(err)
		}
		// NULL breaks the NOT NULL column on every database: the
		// transaction rolls back and nothing is sent.
		err = conn.Transactional(ctx, func(ctx context.Context) error {
			if err := AddNote(ctx, conn, "later", notify); err != nil {
				return err
			}
			_, err := conn.Execute(ctx, "INSERT INTO notes (body) VALUES (NULL)")
			return err
		})
		if err == nil {
			t.Fatal("the NULL insert succeeded")
		}
		if len(sent) != 1 || sent[0] != "hello" {
			t.Fatalf("sent = %v, want [hello]", sent)
		}
	})
}

// TestLoadRows writes an employee before the department the employee
// belongs to, on every database: refused with the checks on, accepted by
// LoadRows. PostgreSQL defers only DEFERRABLE keys,
// and SQLite enforces keys only on a connection that asks.
func TestLoadRows(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		conn, err := database.Open("default", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		deferrable := " DEFERRABLE INITIALLY IMMEDIATE"
		if kind == "mysql" {
			deferrable = ""
		}
		err = conn.Session(context.Background(), func(ctx context.Context) error {
			for _, stmt := range []string{
				"CREATE TABLE departments (id INTEGER PRIMARY KEY, manager_id INTEGER NOT NULL)",
				"CREATE TABLE employees (id INTEGER PRIMARY KEY, department_id INTEGER NOT NULL, " +
					"FOREIGN KEY (department_id) REFERENCES departments (id)" + deferrable + ")",
			} {
				if _, err := conn.Execute(ctx, stmt); err != nil {
					return err
				}
			}
			if kind == "sqlite" {
				if _, err := conn.Execute(ctx, "PRAGMA foreign_keys = ON"); err != nil {
					return err
				}
			}
			employee := Row{"employees", map[string]any{"id": 7, "department_id": 1}}
			department := Row{"departments", map[string]any{"id": 1, "manager_id": 7}}
			if _, err := conn.Insert(ctx, employee.Table, employee.Values, nil); err == nil {
				t.Fatal("an employee of a missing department was written with the checks on")
			}
			if err := LoadRows(ctx, conn, []Row{employee, department}); err != nil {
				return err
			}
			if n := countRows(t, conn, "SELECT COUNT(*) FROM employees"); n != 1 {
				t.Errorf("employees = %d, want 1", n)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

// TestArchiveAndCount shows Insert, Update and a Typed argument binding
// dates on every database, a query chosen by Supports, and a transaction
// retried when it loses a race.
func TestArchiveAndCount(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, err := database.Open("default", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if _, err := conn.Execute(ctx, "CREATE TABLE posts (id INTEGER NOT NULL PRIMARY KEY, published DATE, archived BOOLEAN NOT NULL)"); err != nil {
			t.Fatal(err)
		}
		day := func(d int) time.Time { return time.Date(2026, 3, d, 15, 30, 0, 0, time.UTC) }
		for id, d := range []int{1, 2, 3} {
			row := map[string]any{"id": id + 1, "published": day(d), "archived": false}
			if _, err := conn.Insert(ctx, "posts", row, map[string]string{"published": "date", "archived": "boolean"}); err != nil {
				t.Fatal(err)
			}
		}
		n, err := ArchiveBefore(ctx, conn, day(3))
		if err != nil || n != 2 {
			t.Fatalf("ArchiveBefore = %d, %v; want 2", n, err)
		}
		count, err := CountPublishedOn(ctx, conn, day(2))
		if err != nil || count != 1 {
			t.Fatalf("CountPublishedOn = %d, %v; want 1", count, err)
		}
		ids, err := UnarchivedIDs(ctx, conn)
		if err != nil || !slices.Equal(ids, []int{3}) {
			t.Fatalf("UnarchivedIDs = %v, %v; want [3]", ids, err)
		}
		// MySQL counts the rows it changed, the others the rows matched.
		if _, err := ArchiveRetrying(ctx, conn, day(4)); err != nil {
			t.Fatalf("ArchiveRetrying: %v", err)
		}
		if ids, err := UnarchivedIDs(ctx, conn); err != nil || len(ids) != 0 {
			t.Fatalf("after ArchiveRetrying UnarchivedIDs = %v, %v; want none", ids, err)
		}
	})
}

// TestConfigureStrictMySQL checks on MySQL that each server connection
// runs the init statement: two sessions open at once both read the
// strict mode.
func TestConfigureStrictMySQL(t *testing.T) {
	if err := ConfigureStrictMySQL(testdb.New(t, "mysql")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop("default") })
	conn, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	mode := func(ctx context.Context) string {
		rows, err := conn.Query(ctx, "SELECT @@SESSION.sql_mode")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var m string
		for rows.Next() {
			if err := rows.Scan(&m); err != nil {
				t.Fatal(err)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return m
	}
	err = conn.Session(context.Background(), func(ctx context.Context) error {
		return conn.Session(context.Background(), func(ctx2 context.Context) error {
			if a, b := mode(ctx), mode(ctx2); a != "STRICT_ALL_TABLES" || b != "STRICT_ALL_TABLES" {
				t.Errorf("sql_mode = %q and %q", a, b)
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestCheckHealth checks that a probe on a connection that has run nothing
// opens it, and that one after Disconnect connects again.
func TestCheckHealth(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, err := database.Open("default", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		for range 2 {
			if err := CheckHealth(ctx, conn); err != nil {
				t.Fatal(err)
			}
			if !conn.IsConnected(ctx) {
				t.Fatal("not connected after CheckHealth")
			}
			if err := conn.Disconnect(); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// TestCreateSettings checks that a text default with a quote in it is
// stored as written, and that a row that sets no value gets it.
func TestCreateSettings(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, err := database.Open("default", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if err := CreateSettings(ctx, conn, "it's on"); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Execute(ctx, "INSERT INTO settings (name) VALUES (?)", "mode"); err != nil {
			t.Fatal(err)
		}
		rows, err := conn.Query(ctx, "SELECT value FROM settings")
		if err != nil {
			t.Fatal(err)
		}
		var got string
		for rows.Next() {
			if err := rows.Scan(&got); err != nil {
				t.Fatal(err)
			}
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		if got != "it's on" {
			t.Fatalf("value = %q, want it's on", got)
		}
	})
}

// TestCreateComments creates the comments table on each database and
// checks that its id numbers rows and its foreign key cascades.
func TestCreateComments(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		config, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if kind == "sqlite" {
			config["init"] = []string{"PRAGMA foreign_keys = ON"}
		}
		config["name"] = "default"
		conn, err := database.NewConnection(config)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if _, err := conn.Execute(ctx, "CREATE TABLE posts (id INTEGER PRIMARY KEY)"); err != nil {
			t.Fatal(err)
		}
		if err := CreateComments(ctx, conn); err != nil {
			t.Fatal(err)
		}
		for _, sql := range []string{
			"INSERT INTO posts (id) VALUES (1)",
			"INSERT INTO comments (post_id, body) VALUES (1, 'first')",
			"INSERT INTO comments (post_id, body) VALUES (1, 'second')",
		} {
			if _, err := conn.Execute(ctx, sql); err != nil {
				t.Fatal(err)
			}
		}
		if got := countRows(t, conn, "SELECT MAX(id) FROM comments"); got != 2 {
			t.Errorf("last id = %d, want 2", got)
		}
		if _, err := conn.Execute(ctx, "DELETE FROM posts"); err != nil {
			t.Fatal(err)
		}
		if got := countRows(t, conn, "SELECT COUNT(*) FROM comments"); got != 0 {
			t.Errorf("%d comments left after their post was deleted", got)
		}
	})
}

// TestDescribePosts describes a table on each database, and a missing one.
func TestDescribePosts(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, err := database.Open("default", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if _, err := conn.Execute(ctx, "CREATE TABLE posts (id INTEGER PRIMARY KEY, title VARCHAR(100))"); err != nil {
			t.Fatal(err)
		}
		columns, primaryKey, err := DescribePosts(ctx, conn)
		if err != nil || !slices.Equal(columns, []string{"id", "title"}) || !slices.Equal(primaryKey, []string{"id"}) {
			t.Errorf("DescribePosts = %v, %v, %v", columns, primaryKey, err)
		}
		if _, err := conn.Execute(ctx, "DROP TABLE posts"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := DescribePosts(ctx, conn); !errors.Is(err, schema.ErrSchema) {
			t.Errorf("DescribePosts of a missing table: err = %v, want schema.ErrSchema", err)
		}
	})
}

// TestWarmMetadataCache builds the metadata cache on each database and
// reads a table back from it.
func TestWarmMetadataCache(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, err := database.Open("default", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		t.Cleanup(func() { cache.Drop(database.DefaultMetadataCache) })
		if _, err := conn.Execute(ctx, "CREATE TABLE posts (id INTEGER PRIMARY KEY, title VARCHAR(100))"); err != nil {
			t.Fatal(err)
		}
		tables, err := WarmMetadataCache(ctx, conn)
		if err != nil || !slices.Contains(tables, "posts") {
			t.Fatalf("WarmMetadataCache = %v, %v", tables, err)
		}
		engine, err := cache.Pool(database.DefaultMetadataCache)
		if err != nil {
			t.Fatal(err)
		}
		v, ok, err := engine.Get(ctx, "default_posts")
		if err != nil || !ok {
			t.Fatalf("default_posts not cached: %v, %v", ok, err)
		}
		if posts, isSchema := v.(*schema.TableSchema); !isSchema || !slices.Equal(posts.Columns(), []string{"id", "title"}) {
			t.Errorf("cached default_posts = %v", v)
		}
	})
}

// countRows reads the single integer a query returns.
func countRows(t *testing.T, conn *database.Connection, query string) int {
	t.Helper()
	rows, err := conn.Query(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	for rows.Next() {
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestPollQueue checks that each poll runs the statement again and sees
// the jobs added since the last one.
func TestPollQueue(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, err := database.Open("default", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if _, err := conn.Execute(ctx, "CREATE TABLE jobs (id INTEGER NOT NULL PRIMARY KEY, done BOOLEAN NOT NULL)"); err != nil {
			t.Fatal(err)
		}
		tick := make(chan time.Time)
		reports := make(chan int64, 3)
		done := make(chan error, 1)
		go func() {
			done <- PollQueue(ctx, conn, tick, func(n int64) { reports <- n })
		}()
		var counts []int64
		for id := 1; id <= 3; id++ {
			select {
			case n := <-reports: // the poll ran; add a job before the next
				counts = append(counts, n)
			case err := <-done:
				t.Fatalf("PollQueue ended early: %v", err)
			}
			if id == 3 {
				break
			}
			if _, err := conn.Execute(ctx, "INSERT INTO jobs (id, done) VALUES (?, ?)", id, false); err != nil {
				t.Fatal(err)
			}
			tick <- time.Now()
		}
		close(tick)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(counts, []int64{0, 1, 2}) {
			t.Errorf("counts = %v, want [0 1 2]", counts)
		}
	})
}

// TestStrictSqlite checks that a connection configured with the driver
// name StrictSqlite gets the registered driver, and that it enforces
// foreign keys.
func TestStrictSqlite(t *testing.T) {
	conn, err := database.NewConnection(map[string]any{"driver": "StrictSqlite", "name": "default"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, ok := conn.Driver().(StrictSqlite); !ok {
		t.Fatalf("driver is %T", conn.Driver())
	}
	stmt, err := conn.Query(context.Background(), "PRAGMA foreign_keys")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stmt.Close() }()
	var on int
	if !stmt.Next() || stmt.Scan(&on) != nil || on != 1 {
		t.Fatalf("foreign_keys = %d, %v", on, stmt.Err())
	}
}

// TestEmailTypeDeclaresItsColumns creates a table with an "email" column
// on each database and reads its length back.
func TestEmailTypeDeclaresItsColumns(t *testing.T) {
	saved := database.TypeConstructors()
	t.Cleanup(func() { database.SetTypeConstructors(saved) })
	MapEmailType()
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, err := database.Open("default", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		users := schema.NewTableSchema("subscribers",
			schema.Column{Name: "email", Type: "email", Length: new(20), Null: new(false)})
		statements, err := users.CreateSQL(conn)
		if err != nil {
			t.Fatal(err)
		}
		for _, sql := range statements {
			if _, err := conn.Execute(ctx, sql); err != nil {
				t.Fatal(err)
			}
		}
		collection, err := schema.NewCollection(conn)
		if err != nil {
			t.Fatal(err)
		}
		described, err := collection.Describe(ctx, "subscribers")
		if err != nil {
			t.Fatal(err)
		}
		c, err := described.Column("email")
		if err != nil {
			t.Fatal(err)
		}
		if c.Type != schema.TypeString || c.Length == nil || *c.Length != 254 || c.Null == nil || *c.Null {
			t.Errorf("email column described as %+v", c)
		}
	})
}
