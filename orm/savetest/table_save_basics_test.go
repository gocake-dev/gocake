package savetest

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// SbUser is CakePHP's users fixture row, with a virtual field that no
// column holds (the 'crazyness' of testSaveEntityOnlySchemaFields).
type SbUser struct {
	orm.Entity
	ID        int
	Username  string
	Password  string
	Created   time.Time
	Updated   time.Time
	Crazyness string `orm:"crazyness,virtual"`
}

// sbUsers creates the users fixture (mariano, nate, larry, garrett) and
// returns its table and connection.
func sbUsers(t *testing.T, kind, dsn string) (*orm.Table[SbUser], *database.Connection) {
	t.Helper()
	name := ormtest.CreateTable(t, kind, dsn, "username VARCHAR(50), password VARCHAR(255), created TIMESTAMP NULL, updated TIMESTAMP NULL", "users")
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	if _, err := conn.Execute(context.Background(), "INSERT INTO users (username, password) VALUES "+
		"('mariano', 'secret'), ('nate', 'secret'), ('larry', 'secret'), ('garrett', 'secret')"); err != nil {
		t.Fatal(err)
	}
	return orm.NewTable[SbUser](orm.TableConfig{Alias: "Users", Connection: name}), conn
}

// newSbUser is the entity the save cases build by hand.
func newSbUser(name string) *SbUser {
	at := time.Date(2013, 10, 10, 0, 0, 0, 0, time.UTC)
	return &SbUser{Username: name, Password: "root", Created: at, Updated: at}
}

// allQueries logs every statement conn runs from now until the test
// ends and returns a function giving them, identifier quotes removed.
func allQueries(t *testing.T, conn *database.Connection) func() []string {
	t.Helper()
	var mu sync.Mutex
	var messages []string
	conn.SetLogger(slog.New(ormtest.MessageHandler{Mu: &mu, Messages: &messages}))
	conn.EnableQueryLogging()
	t.Cleanup(func() {
		conn.DisableQueryLogging()
		conn.SetLogger(nil)
	})
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := make([]string, len(messages))
		for i, m := range messages {
			out[i] = strings.NewReplacer(`"`, "", "`", "").Replace(m)
		}
		messages = messages[:0]
		return out
	}
}

// statements returns the logged lines that contain verb (" SELECT ",
// " UPDATE ") and table, leaving out schema reflection.
func statements(lines []string, verb, table string) []string {
	var out []string
	for _, l := range lines {
		if strings.Contains(l, verb) && strings.Contains(l, table) {
			out = append(out, l)
		}
	}
	return out
}

// Ports: ORM/TableTest::testExists
// Exists is how a rule or a controller asks "is there such a row"
// without loading it: true for a match on one or several columns, false
// for none.
func TestExistsConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		users, _ := sbUsers(t, kind, dsn)
		for _, c := range []struct {
			cond map[string]any
			want bool
		}{
			{map[string]any{"id": 1}, true},
			{map[string]any{"id": 501}, false},
			{map[string]any{"id": 3, "username": "larry"}, true},
			{map[string]any{"id": 3, "username": "nate"}, false},
		} {
			if got, err := users.Exists(ctx, c.cond); err != nil || got != c.want {
				t.Errorf("Exists(%v) = %v, %v; want %v", c.cond, got, err, c.want)
			}
		}
	})
}

// Ports: ORM/TableTest::testDeleteAllAliasedConditions
// DeleteAll's conditions may name columns through the table's alias, as
// every other query's do, even though a DELETE names only the table:
// conditions written for Find are reused for a bulk delete.
func TestDeleteAllAliasedConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, conn := sbUsers(t, kind, dsn)
		managers := orm.NewTable[SbUser](orm.TableConfig{Alias: "Managers", Table: "users", Connection: conn.ConfigName()})
		n, err := managers.DeleteAll(ctx, map[string]any{"Managers.id <": 4})
		if err != nil || n != 3 {
			t.Fatalf("DeleteAll = %d, %v; want 3", n, err)
		}
		rows, err := managers.Find().All(ctx)
		if err != nil || len(rows) != 1 || rows[0].ID != 4 {
			t.Errorf("rows left = %+v, %v; want user 4 only", rows, err)
		}
	})
}

// Ports: ORM/TableTest::testUpdateExpression
// UpdateAll sets a column from an SQL expression over the row itself
// (post_count = post_count + 1), so a counter is raised in one
// statement without reading it first and losing a concurrent increment.
func TestUpdateAllExpression(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "name VARCHAR(50), post_count INTEGER", "counter_users")
		type CounterUser struct {
			orm.Entity
			ID        int
			Name      string
			PostCount int
		}
		users := orm.NewTable[CounterUser](orm.TableConfig{Alias: "CounterUsers", Table: "counter_users", Connection: name})
		u := &CounterUser{Name: "test", PostCount: 3}
		if saved, err := users.Save(ctx, u); err != nil || !saved {
			t.Fatal(saved, err)
		}
		raise := database.NewQueryExpression([]any{"post_count + 1"}, nil, "AND")
		n, err := users.UpdateAll(ctx, map[string]any{"post_count": raise}, map[string]any{"id": u.ID})
		if err != nil || n != 1 {
			t.Fatalf("UpdateAll = %d, %v; want 1", n, err)
		}
		got, err := users.Get(ctx, u.ID)
		if err != nil || got.PostCount != 4 {
			t.Errorf("post_count = %+v, %v; want 4", got, err)
		}
	})
}

// Ports: ORM/TableTest::testSaveNewEntityNoExists, ORM/TableTest::testSavePrimaryKeyEntityNoExists, ORM/TableTest::testSaveUpdateWithHint, ORM/TableTest::testSaveCleanEntity, ORM/TableTest::testSaveUpdatePrimaryKeyNotModified
// Save asks the database whether a row exists only when it cannot tell:
// not for an entity without a key (it is new), not for one it read or
// saved (it is stored), and not when CheckExisting(false) says the key
// set in code is new. An unchanged stored entity runs no query at all,
// and an update never writes the key it matches the row by.
func TestSaveChecksExistingOnlyWhenUnknown(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		users, conn := sbUsers(t, kind, dsn)
		// The schema is read before the queries are logged.
		if _, err := users.Exists(ctx, map[string]any{"id": 1}); err != nil {
			t.Fatal(err)
		}
		queries := allQueries(t, conn)
		selects := func() []string { return statements(queries(), " SELECT ", "users") }

		mark := newSbUser("mark")
		if saved, err := users.Save(ctx, mark); err != nil || !saved || mark.ID != 5 {
			t.Fatalf("new entity: saved %v, err %v, id %d", saved, err, mark.ID)
		}
		if s := selects(); len(s) != 0 {
			t.Errorf("a new entity without a key ran %q", s)
		}

		keyed := newSbUser("keyed")
		keyed.ID = 20
		if saved, err := users.Save(ctx, keyed, orm.CheckExisting(false)); err != nil || !saved || keyed.ID != 20 {
			t.Fatalf("CheckExisting(false): saved %v, err %v, id %d", saved, err, keyed.ID)
		}
		if s := selects(); len(s) != 0 {
			t.Errorf("CheckExisting(false) ran %q", s)
		}
		if ok, err := users.Exists(ctx, map[string]any{"id": 20, "username": "keyed"}); err != nil || !ok {
			t.Errorf("the row with key 20 = %v, %v; want inserted", ok, err)
		}

		stored, err := users.Get(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		queries()
		// Nothing changed: no query, and still a success.
		if saved, err := users.Save(ctx, stored); err != nil || !saved {
			t.Fatalf("clean entity: saved %v, err %v", saved, err)
		}
		if q := queries(); len(q) != 0 {
			t.Errorf("a clean entity ran %q", q)
		}
		ormtest.MustPatchEntity(t, users, stored, map[string]any{"username": "baggins"})
		if saved, err := users.Save(ctx, stored); err != nil || !saved {
			t.Fatalf("stored entity: saved %v, err %v", saved, err)
		}
		q := queries()
		if s := statements(q, " SELECT ", "users"); len(s) != 0 {
			t.Errorf("a stored entity ran %q", s)
		}
		updates := statements(q, " UPDATE ", "users")
		if len(updates) != 1 {
			t.Fatalf("updates = %q, want one", updates)
		}
		set, _, _ := strings.Cut(updates[0], " WHERE ")
		if !strings.Contains(set, "username") || strings.Contains(set, "id") {
			t.Errorf("SET clause %q: want username and not the key", set)
		}
		if got, _ := users.Get(ctx, 2); got == nil || got.Username != "baggins" {
			t.Errorf("row 2 = %+v", got)
		}
	})
}

// Ports: ORM/TableTest::testASavedEntityIsClean, ORM/TableTest::testASavedEntityIsNotNew, ORM/TableTest::testSaveCorrectPrimaryKeyType, ORM/TableTest::testSaveEntityOnlySchemaFields
// After an insert the entity is what the next read would give: its key
// is the generated id as the field's own type, it is no longer new and
// nothing in it is dirty, so a second Save is an update or nothing. A
// virtual field is kept on the entity and never written: the row read
// back equals the entity without it.
func TestSavedEntityIsStored(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		users, _ := sbUsers(t, kind, dsn)
		u := newSbUser("superuser")
		u.Crazyness = "super crazy value"
		if saved, err := users.Save(ctx, u); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if u.ID != 5 {
			t.Errorf("id = %d, want 5", u.ID)
		}
		if users.IsNew(u) {
			t.Error("a saved entity is new")
		}
		for _, f := range []string{"username", "password", "created", "updated", "crazyness"} {
			if u.IsDirty(f) {
				t.Errorf("%s is dirty after the save", f)
			}
		}
		if u.Crazyness != "super crazy value" {
			t.Errorf("the virtual field was lost: %q", u.Crazyness)
		}
		row, err := users.Get(ctx, 5)
		if err != nil {
			t.Fatal(err)
		}
		if row.Username != "superuser" || row.Password != "root" || !row.Created.Equal(u.Created) || !row.Updated.Equal(u.Updated) || row.Crazyness != "" {
			t.Errorf("row = %+v", *row)
		}
	})
}

// Ports: ORM/TableTest::testSaveWithClonedEntity
// Copying a read entity and clearing its key is how a row is duplicated:
// the copy is inserted as a new row with every column of the original,
// and the original's row is unchanged.
func TestSaveClonedEntity(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		articles, _, _ := seedPieces(t, kind, dsn)
		article, err := articles.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		copied := *article
		cloned := &copied
		cloned.ID = 0
		if saved, err := articles.Save(ctx, cloned); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if cloned.ID != 4 || cloned.Title != article.Title || cloned.AuthorID != article.AuthorID {
			t.Errorf("clone = %+v, original %+v", *cloned, *article)
		}
		row, err := articles.Get(ctx, 4)
		if err != nil || row.Title != "First Article" || row.Body != "First Article Body" || row.AuthorID != 1 {
			t.Errorf("row 4 = %+v, %v", row, err)
		}
		if n, _ := articles.Find().Count(ctx); n != 4 {
			t.Errorf("rows = %d, want 4", n)
		}
	})
}

// Ports: ORM/TableTest::testEntityFinalizedSynchronouslyInOuterTransaction, ORM/TableTest::testDeleteWorksOnEntitySavedInOuterTransaction, ORM/TableTest::testSaveThenUpdateInOuterTransaction, ORM/TableTest::testEntityFinalizedDespiteEventualRollback
// A save inside the caller's transaction finishes the entity at once
// (not new, clean), not when that transaction commits: the code that
// goes on in the transaction updates or deletes it as a stored row. The
// entity stays finished when the caller then rolls back; only the row is
// gone.
func TestSaveInOuterTransaction(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		users, conn := sbUsers(t, kind, dsn)
		err := conn.Transactional(ctx, func(ctx context.Context) error {
			u := newSbUser("outertxnuser")
			if err := users.SaveOrFail(ctx, u); err != nil {
				return err
			}
			if users.IsNew(u) || len(u.Dirty()) != 0 {
				t.Errorf("inside the transaction: new %v, dirty %v", users.IsNew(u), u.Dirty())
			}
			u.Username = "updateduser"
			u.SetDirty("username", true)
			if err := users.SaveOrFail(ctx, u); err != nil {
				return err
			}
			row, err := users.Get(ctx, u.ID)
			if err != nil || row.Username != "updateduser" {
				t.Errorf("row after the update = %+v, %v", row, err)
			}
			d := newSbUser("deletetxnuser")
			if err := users.SaveOrFail(ctx, d); err != nil {
				return err
			}
			if ok, err := users.Delete(ctx, d); err != nil || !ok {
				t.Errorf("Delete of an entity saved in the transaction = %v, %v", ok, err)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if ok, _ := users.Exists(ctx, map[string]any{"username": "updateduser"}); !ok {
			t.Error("the committed row is missing")
		}

		var rolledBack *SbUser
		errRollback := errors.New("roll back")
		err = conn.Transactional(ctx, func(ctx context.Context) error {
			rolledBack = newSbUser("rollbackfinalizeuser")
			if err := users.SaveOrFail(ctx, rolledBack); err != nil {
				return err
			}
			return errRollback
		})
		if !errors.Is(err, errRollback) {
			t.Fatalf("Transactional = %v", err)
		}
		if users.IsNew(rolledBack) || len(rolledBack.Dirty()) != 0 {
			t.Errorf("after the rollback: new %v, dirty %v", users.IsNew(rolledBack), rolledBack.Dirty())
		}
		if ok, _ := users.Exists(ctx, map[string]any{"username": "rollbackfinalizeuser"}); ok {
			t.Error("the rolled back row exists")
		}
	})
}

// Ports: ORM/TableTest::testUpdateNoPrimaryButOtherKeys
// An entity that was read without its key cannot be updated: Save says
// so instead of guessing a row, and runs no UPDATE.
func TestSaveStoredEntityWithoutKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		users, conn := sbUsers(t, kind, dsn)
		u, err := users.Find().Select("username").Where(map[string]any{"id": 1}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ormtest.MustPatchEntity(t, users, u, map[string]any{"username": "mariano2"})
		queries := allQueries(t, conn)
		saved, err := users.Save(ctx, u)
		if saved || err == nil || !strings.Contains(err.Error(), "primary key") {
			t.Errorf("Save = %v, %v; want a missing primary key error", saved, err)
		}
		if u := statements(queries(), " UPDATE ", "users"); len(u) != 0 {
			t.Errorf("ran %q", u)
		}
	})
}

// Ports: ORM/TableTest::testBeforeSaveModifyOptions
// The beforeSave listeners of one save share its options: a value one
// listener puts there is seen by the next, so behaviors can pass
// decisions along.
func TestBeforeSaveSharesOptions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		users, _ := sbUsers(t, kind, dsn)
		seen := false
		users.OnBeforeSave(func(_ context.Context, ev *event.Event, _ *SbUser, _ bool) error {
			orm.OptionsOf(ev)["crazy"] = true
			return nil
		})
		users.OnBeforeSave(func(_ context.Context, ev *event.Event, _ *SbUser, _ bool) error {
			seen = orm.OptionsOf(ev)["crazy"] == true
			return nil
		})
		u := newSbUser("superuser")
		if saved, err := users.Save(ctx, u); err != nil || !saved || u.ID != 5 {
			t.Fatal(saved, err, u.ID)
		}
		if !seen {
			t.Error("the second listener did not see the first one's option")
		}
		row, err := users.Get(ctx, 5)
		if err != nil || row.Username != "superuser" || row.Password != "root" {
			t.Errorf("row = %+v, %v", row, err)
		}
	})
}

// Ports: ORM/TableTest::testAfterSaveNotCalled
// An INSERT that writes no row (a trigger or rule of the database
// skipped it) is a failed save, as one a rule refuses: Save returns
// false, afterSave and afterSaveCommit do not run, and the entity stays
// new. MySQL has no way to skip a row without an error, so the case runs
// on SQLite (RAISE(IGNORE)) and PostgreSQL (a BEFORE trigger returning
// NULL).
func TestInsertOfNoRowFailsSave(t *testing.T) {
	skipRow := map[string][]string{
		"sqlite": {"CREATE TRIGGER users_skip BEFORE INSERT ON users BEGIN SELECT RAISE(IGNORE); END"},
		"postgres": {
			"CREATE FUNCTION users_skip() RETURNS trigger AS $$ BEGIN RETURN NULL; END $$ LANGUAGE plpgsql",
			"CREATE TRIGGER users_skip BEFORE INSERT ON users FOR EACH ROW EXECUTE FUNCTION users_skip()",
		},
	}
	for _, kind := range []string{"sqlite", "postgres"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			users, conn := sbUsers(t, kind, testdb.New(t, kind))
			for _, stmt := range skipRow[kind] {
				if _, err := conn.Execute(ctx, stmt); err != nil {
					t.Fatal(err)
				}
			}
			called := false
			users.OnAfterSave(func(context.Context, *event.Event, *SbUser, bool) error { called = true; return nil })
			users.OnAfterSaveCommit(func(context.Context, *event.Event, *SbUser, bool) error { called = true; return nil })
			for _, u := range []*SbUser{newSbUser("superuser"), func() *SbUser { u := newSbUser("keyed"); u.ID = 30; return u }()} {
				want := u.ID
				if saved, err := users.Save(ctx, u); saved || err != nil {
					t.Errorf("Save of a skipped row = %v, %v; want false, nil", saved, err)
				}
				if called {
					t.Error("afterSave or afterSaveCommit ran for a skipped row")
				}
				if u.ID != want {
					t.Errorf("id = %d, want %d kept", u.ID, want)
				}
			}
			if n, _ := users.Find().Count(ctx); n != 4 {
				t.Errorf("rows = %d, want 4", n)
			}
		})
	}
}

// Ports: ORM/TableTest::testDeleteAcceptsGenericEntity
// An entity built in code with only its key deletes that row, without
// reading it first: the short way to delete by id.
func TestDeleteHandBuiltEntity(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		users, _ := sbUsers(t, kind, dsn)
		if ok, err := users.Delete(ctx, &SbUser{ID: 1}); err != nil || !ok {
			t.Fatalf("Delete = %v, %v", ok, err)
		}
		if ok, _ := users.Exists(ctx, map[string]any{"id": 1}); ok {
			t.Error("row 1 still exists")
		}
	})
}

// SbAuthor writes SbArticles; SbArticle has tags.
type SbAuthor struct {
	orm.Entity
	ID              int
	Name            string
	AliasedArticles []SbArticle
}

// SbArticle is an article of an SbAuthor, with comments and tags.
type SbArticle struct {
	orm.Entity
	ID       int
	AuthorID int
	Title    string
	Body     string
	Comments []SbComment
	Tags     []SbTag
}

// SbComment is a comment on an SbArticle.
type SbComment struct {
	orm.Entity
	ID        int
	ArticleID *int
	Comment   string
}

// SbTag is a tag of SbArticles.
type SbTag struct {
	orm.Entity
	ID   int
	Name string
}

// sbBlog creates authors (mariano, nate), articles (two by author 1,
// one by author 2), comments (on articles 1 and 2), tags and their links
// to the articles, and returns the connection name.
func sbBlog(t *testing.T, kind, dsn string) string {
	t.Helper()
	name := ormtest.CreateTable(t, kind, dsn, "name VARCHAR(50)", "authors")
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE sb_articles (id " + pk + ", author_id INTEGER, title VARCHAR(50), body VARCHAR(255))",
		"CREATE TABLE sb_comments (id " + pk + ", article_id INTEGER NULL, comment VARCHAR(255))",
		"CREATE TABLE sb_tags (id " + pk + ", name VARCHAR(50))",
		"CREATE TABLE sb_articles_tags (article_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (article_id, tag_id))",
		"INSERT INTO authors (name) VALUES ('mariano'), ('nate')",
		"INSERT INTO sb_articles (author_id, title, body) VALUES (1, 'First Article', 'First Body'), (2, 'Second Article', 'Second Body'), (1, 'Third Article', 'Third Body')",
		"INSERT INTO sb_comments (article_id, comment) VALUES (1, 'First Comment'), (2, 'Second Comment')",
		"INSERT INTO sb_tags (name) VALUES ('tag1'), ('tag2'), ('tag3')",
		"INSERT INTO sb_articles_tags (article_id, tag_id) VALUES (1, 1), (1, 2), (2, 1), (3, 3)",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return name
}

// Ports: ORM/TableTest::testDeleteDependentAliased
// A dependent hasMany under an alias of its own (AliasedArticles on the
// articles table) cascades through its target's own associations: the
// author's articles are deleted one by one with their tag links, and the
// other author's are untouched.
func TestDeleteDependentAliased(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := sbBlog(t, kind, dsn)
		authors := orm.NewTable[SbAuthor](orm.TableConfig{Alias: "Authors", Connection: name})
		articles := orm.NewTable[SbArticle](orm.TableConfig{Alias: "Articles", Table: "sb_articles", Connection: name})
		tags := orm.NewTable[SbTag](orm.TableConfig{Alias: "Tags", Table: "sb_tags", Connection: name})
		orm.AddHasMany(authors, "AliasedArticles", articles, orm.HasManyConfig{ForeignKey: []string{"author_id"}, Dependent: true, CascadeCallbacks: true})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id", JoinTable: "sb_articles_tags"})
		deleted := 0
		articles.OnAfterDelete(func(context.Context, *event.Event, *SbArticle) error { deleted++; return nil })

		author, err := authors.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := authors.Delete(ctx, author); err != nil || !ok {
			t.Fatalf("Delete = %v, %v", ok, err)
		}
		if deleted != 2 {
			t.Errorf("article callbacks ran %d times, want 2", deleted)
		}
		left, err := articles.Find().Contain("Tags").All(ctx)
		if err != nil || len(left) != 1 || left[0].ID != 2 || len(left[0].Tags) != 1 {
			t.Fatalf("articles left = %+v, %v; want article 2 with its tag", left, err)
		}
		c, _ := datasource.Get(name)
		row := c.(*database.Connection)
		st, err := row.Query(ctx, "SELECT COUNT(*) FROM sb_articles_tags")
		if err != nil {
			t.Fatal(err)
		}
		var links int
		for st.Next() {
			if err := st.Scan(&links); err != nil {
				t.Fatal(err)
			}
		}
		_ = st.Close()
		if links != 1 {
			t.Errorf("links left = %d, want 1", links)
		}
	})
}

// Ports: ORM/TableTest::testSaveWithBuildRulesFailWithErrorMessage
// A rule of an associated table that breaks with its own message stops
// the whole save, and the message reaches the source entity under the
// association's property and the row's index, where a form shows it.
func TestSaveAssociatedRuleMessage(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := sbBlog(t, kind, dsn)
		articles := orm.NewTable[SbArticle](orm.TableConfig{Alias: "Articles", Table: "sb_articles", Connection: name})
		comments := orm.NewTable[SbComment](orm.TableConfig{Alias: "Comments", Table: "sb_comments", Connection: name})
		orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{ForeignKey: []string{"article_id"}})
		comments.Rules().Add(orm.RuleInvoker[SbComment]{Rule: func(context.Context, *SbComment) (bool, error) {
			return false, orm.RuleFailed("Xyz")
		}})

		article, err := articles.NewEntity(ctx, map[string]any{
			"title": "First Article", "body": "First Article Body", "author_id": 1,
			"comments": map[string]any{"_ids": []any{1}},
		}, orm.Associated("Comments"))
		if err != nil {
			t.Fatal(err)
		}
		if saved, err := articles.Save(ctx, article, orm.SaveAssociated("Comments")); err != nil || saved {
			t.Fatalf("Save = %v, %v; want false", saved, err)
		}
		errs := orm.FieldErrorsAt(article, "comments.0._rule")
		if len(errs) != 1 || errs[0].Message != "Xyz" {
			t.Errorf("comments.0._rule errors = %#v, want [Xyz]", errs)
		}
		if n, _ := articles.Find().Count(ctx); n != 3 {
			t.Errorf("articles = %d, want 3", n)
		}
	})
}
