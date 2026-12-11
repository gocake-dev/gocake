// Package connections is the sample of the Datasource page: named
// connections configured from a DSN, a test connection standing in for
// the default one, and query results kept in a cache.
package connections

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"time"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
)

// Configure configures the connection "default" from a DSN such as
// DATABASE_URL. Keys set beside "url" win over the DSN's own: here the
// session time zone is UTC whatever the DSN's query string says. Nothing
// is opened until the first Get.
func Configure(dsn string) error {
	return datasource.SetConfig("default", map[string]any{
		"url":      dsn,
		"timezone": "UTC",
	})
}

// ConfigureReplica configures the connection "default" on a primary
// database, with reads that ask for it sent to a replica: the "read" key
// holds only what differs for the read role, and the rest is shared.
func ConfigureReplica(primaryDSN, replicaHost string) error {
	return datasource.SetConfig("default", map[string]any{
		"url":  primaryDSN,
		"read": map[string]any{"host": replicaHost},
	})
}

// ConfigureStrictMySQL configures the connection "default" so that every
// server connection its pool opens runs the init statements first: here
// MySQL's strict mode, which refuses a truncated value instead of storing
// it with a warning.
func ConfigureStrictMySQL(dsn string) error {
	return datasource.SetConfig("default", map[string]any{
		"url":  dsn,
		"init": []string{"SET SESSION sql_mode = 'STRICT_ALL_TABLES'"},
	})
}

// RecentTitles reads the latest article titles from the read role's
// database. Inside a transaction of the connection it reads the
// transaction's own server connection instead, so it sees its writes.
func RecentTitles(ctx context.Context, conn *database.Connection) ([]map[string]any, error) {
	return conn.SelectQuery().UseReadRole().
		Select("title").From("articles").OrderByDesc("id").Limit(10).
		All(ctx)
}

// UseTestConnection makes every Get("default") return the connection
// configured as "test", and returns the function that undoes it.
func UseTestConnection() (restore func()) {
	datasource.Alias("test", "default")
	return func() { datasource.DropAlias("default") }
}

// Default returns the SQL connection configured as "default", following
// aliases.
func Default() (*database.Connection, error) {
	c, err := datasource.Get("default")
	if err != nil {
		return nil, err
	}
	conn, ok := c.(*database.Connection)
	if !ok {
		return nil, fmt.Errorf("the default connection is a %T, not a database connection", c)
	}
	return conn, nil
}

// NoteCount counts the notes of a user. The count is kept in the cache
// configured as "queries" under a key built from the user's id, so the
// database is asked once per user until the cache forgets the key.
func NoteCount(ctx context.Context, conn *database.Connection, userID int) (int, error) {
	cacher := &datasource.QueryCacher{
		KeyFunc: func(query any) string { return fmt.Sprintf("note_count_%d", query) },
		Config:  "queries",
	}
	if cached, ok, err := cacher.Fetch(ctx, userID); err != nil {
		return 0, err
	} else if ok {
		return cached.(int), nil
	}
	var count int
	rows, err := conn.Query(ctx, "SELECT COUNT(*) FROM notes WHERE user_id = ?", userID)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }() // rows.Err reports a failed read
	for rows.Next() {
		if err := rows.Scan(&count); err != nil {
			return 0, err
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	return count, cacher.Store(ctx, userID, count)
}

// ConfigureCache configures the "queries" cache NoteCount reads.
func ConfigureCache() error {
	return cache.SetConfig("queries", cache.NewArrayEngine(1000))
}

// LogQueries writes every statement conn runs to w as text, at the debug
// level, with the values bound to it written in. It returns a function
// that stops the logging.
func LogQueries(conn *database.Connection, w io.Writer) (stop func()) {
	handler := slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug})
	conn.SetLogger(slog.New(handler))
	return conn.DisableQueryLogging
}

// AddNote inserts a note in a transaction and calls notify with its body
// once the transaction has committed: if the insert or anything after it
// in the transaction fails, notify is never called.
func AddNote(ctx context.Context, conn *database.Connection, body string, notify func(string)) error {
	return conn.Transactional(ctx, func(ctx context.Context) error {
		if _, err := conn.Execute(ctx, "INSERT INTO notes (body) VALUES (?)", body); err != nil {
			return err
		}
		return conn.AfterCommit(ctx, func(context.Context) error {
			notify(body)
			return nil
		})
	})
}

// Row is one row to write: the table and its values by column.
type Row struct {
	Table  string
	Values map[string]any
}

// LoadRows writes rows in the order given with foreign key checks off, so
// a row may come before the row it references and two tables may
// reference each other, as fixtures often do.
func LoadRows(ctx context.Context, conn *database.Connection, rows []Row) error {
	return conn.DisableConstraints(ctx, func(ctx context.Context) error {
		for _, r := range rows {
			if _, err := conn.Insert(ctx, r.Table, r.Values, nil); err != nil {
				return fmt.Errorf("load %s: %w", r.Table, err)
			}
		}
		return nil
	})
}

// ArchiveBefore marks the posts published before day as archived and
// returns how many it changed. The types bind true as a boolean and day
// as a date, so only its calendar day reaches the database.
func ArchiveBefore(ctx context.Context, conn *database.Connection, day time.Time) (int64, error) {
	res, err := conn.Update(ctx, "posts",
		map[string]any{"archived": true},
		map[string]any{"published <": day},
		map[string]string{"archived": "boolean", "published": "date"})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CountPublishedOn counts the posts published on day, binding it as a date
// in hand-written SQL.
func CountPublishedOn(ctx context.Context, conn *database.Connection, day time.Time) (int, error) {
	rows, err := conn.Query(ctx, "SELECT COUNT(*) FROM posts WHERE published = ?", database.Typed(day, "date"))
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	n := 0
	if rows.Next() {
		if err := rows.Scan(&n); err != nil {
			return 0, err
		}
	}
	return n, rows.Err()
}

// UnarchivedIDs returns the ids of the posts that are not archived. It
// writes EXCEPT when the server has it, and NOT IN on MySQL before 8.0.31.
func UnarchivedIDs(ctx context.Context, conn *database.Connection) ([]int, error) {
	query := "SELECT id FROM posts WHERE id NOT IN (SELECT id FROM posts WHERE archived = ?) ORDER BY id"
	except, err := conn.Supports(ctx, database.FeatureExcept)
	if err != nil {
		return nil, err
	}
	if except {
		query = "SELECT id FROM posts EXCEPT SELECT id FROM posts WHERE archived = ? ORDER BY id"
	}
	rows, err := conn.Query(ctx, query, database.Typed(true, "boolean"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// lostRace are the error codes of a transaction that lost a race with
// another writer: MySQL's deadlock and lock wait timeout, PostgreSQL's
// serialization failure and deadlock, SQLite's busy database.
var lostRace = []string{"1213", "1205", "40001", "40P01", "5"}

// ArchiveRetrying archives as ArchiveBefore does, in a transaction that is
// run again, up to three more times and a tenth of a second apart, when it
// loses a race.
func ArchiveRetrying(ctx context.Context, conn *database.Connection, day time.Time) (int64, error) {
	var n int64
	retry := core.NewCommandRetry(database.NewErrorCodeWaitStrategy(lostRace, 100*time.Millisecond), 3)
	err := retry.Run(ctx, func() error {
		return conn.Transactional(ctx, func(ctx context.Context) error {
			var err error
			n, err = ArchiveBefore(ctx, conn, day)
			return err
		})
	})
	return n, err
}

// CheckHealth makes sure conn's server answers, for a readiness probe: a
// pool that does not answer is dropped and a fresh one opened.
func CheckHealth(ctx context.Context, conn *database.Connection) error {
	if conn.IsConnected(ctx) {
		return nil
	}
	if err := conn.Disconnect(); err != nil {
		return err
	}
	return conn.Connect(ctx)
}

// CreateSettings creates a settings table whose value column defaults to
// fallback, written as a literal because DDL takes no placeholders. Text
// is quoted by the driver; numbers and booleans are written bare.
func CreateSettings(ctx context.Context, conn *database.Connection, fallback any) error {
	literal, err := database.SchemaValue(conn.Driver(), fallback)
	if err != nil {
		return err
	}
	_, err = conn.Execute(ctx, "CREATE TABLE settings (name VARCHAR(50) NOT NULL, value VARCHAR(100) DEFAULT "+literal+")")
	return err
}

// PollQueue counts the pending jobs every time tick fires, until ctx ends
// or tick is closed, reporting each count. The statement is built once and
// run again each time; FetchColumn reads the count and Close frees the
// connection between polls.
func PollQueue(ctx context.Context, conn *database.Connection, tick <-chan time.Time, report func(int64)) error {
	stmt, err := conn.Query(ctx, "SELECT COUNT(*) FROM jobs WHERE done = ?", false)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for {
		var pending int64
		if !stmt.Next() {
			return fmt.Errorf("no count: %w", stmt.Err())
		}
		if err := stmt.Scan(&pending); err != nil {
			return err
		}
		report(pending)
		if err := stmt.Close(); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case _, ok := <-tick:
			if !ok {
				return nil
			}
		}
		if err := stmt.Execute(ctx); err != nil {
			return err
		}
	}
}

// StrictSqlite is SQLite with foreign keys enforced on every connection
// the pool opens. It embeds the built-in driver and so behaves like it in
// everything else.
type StrictSqlite struct{ *database.Sqlite }

func init() {
	database.RegisterDriver("StrictSqlite", func(config map[string]any) (database.Driver, error) {
		settings := maps.Clone(config)
		settings["init"] = []string{"PRAGMA foreign_keys = ON"}
		d, err := database.NewDriver("Sqlite", settings)
		if err != nil {
			return nil, err
		}
		return StrictSqlite{d.(*database.Sqlite)}, nil
	})
}

// CreateComments creates a comments table from a schema.TableSchema: an
// auto-incrementing id, a post_id indexed and checked against posts, and
// the body. CreateSQL writes the statements in the connection's dialect;
// they are run in order.
func CreateComments(ctx context.Context, conn *database.Connection) error {
	comments := schema.NewTableSchema("comments",
		schema.Column{Name: "id", Type: schema.TypeInteger, Null: new(false)},
		schema.Column{Name: "post_id", Type: schema.TypeInteger, Null: new(false)},
		schema.Column{Name: "body", Type: schema.TypeText, Comment: "Markdown"})
	if err := comments.AddConstraint(&schema.Index{Name: "primary", Type: schema.ConstraintPrimary, Columns: []string{"id"}}); err != nil {
		return err
	}
	if err := comments.AddConstraint(&schema.ForeignKey{Name: "comments_post_fk", Columns: []string{"post_id"},
		ReferencedTable: "posts", ReferencedColumns: []string{"id"}, Delete: schema.ActionCascade}); err != nil {
		return err
	}
	if err := comments.AddIndex(schema.Index{Name: "comments_post_idx", Type: schema.IndexIndex, Columns: []string{"post_id"}}); err != nil {
		return err
	}
	statements, err := comments.CreateSQL(conn)
	if err != nil {
		return err
	}
	for _, sql := range statements {
		if _, err := conn.Execute(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}

// DescribePosts reads the posts table back from the database: its columns
// in order and its primary key. A table that does not exist is an error
// wrapping schema.ErrSchema.
func DescribePosts(ctx context.Context, conn *database.Connection) (columns, primaryKey []string, err error) {
	collection, err := schema.NewCollection(conn)
	if err != nil {
		return nil, nil, err
	}
	posts, err := collection.Describe(ctx, "posts")
	if err != nil {
		return nil, nil, err
	}
	return posts.Columns(), posts.PrimaryKey(), nil
}

// WarmMetadataCache keeps the descriptions of conn's tables in the engine
// configured as "_cake_model_" and describes every table now, so that the
// first requests after a deployment read the cache instead of the
// database. It returns the tables it described.
func WarmMetadataCache(ctx context.Context, conn *database.Connection) ([]string, error) {
	if err := cache.SetConfig(database.DefaultMetadataCache, cache.NewArrayEngine(0)); err != nil {
		return nil, err
	}
	conn.CacheMetadata(database.DefaultMetadataCache)
	metadata, err := schema.NewCache(conn)
	if err != nil {
		return nil, err
	}
	return metadata.Build(ctx, "")
}

// EmailType stores e-mail addresses as strings. It declares its own
// columns: VARCHAR(254), the longest address there is, whatever length the
// schema gives. A described column is left to the dialect.
type EmailType struct {
	*database.StringType
}

// ColumnSQL writes the column as VARCHAR(254), NOT NULL when the schema
// says so.
func (EmailType) ColumnSQL(t *schema.TableSchema, column string, driver database.Driver) (string, bool, error) {
	c, err := t.Column(column)
	if err != nil {
		return "", false, err
	}
	sql := driver.QuoteIdentifier(column) + " VARCHAR(254)"
	if c.Null != nil && !*c.Null {
		sql += " NOT NULL"
	}
	return sql, true, nil
}

// ConvertColumnDefinition leaves described columns to the dialect.
func (EmailType) ConvertColumnDefinition(schema.Column, database.Driver) (schema.Column, bool) {
	return schema.Column{}, false
}

// MapEmailType maps the column type "email" to EmailType, so that a
// TableSchema column of type "email" is declared by it.
func MapEmailType() {
	database.MapType("email", func(name string) database.Type {
		return EmailType{database.NewStringType(name)}
	})
}
