package command_test

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

type ccUser struct {
	orm.Entity
	ID           int    `db:"id"`
	Name         string `db:"name"`
	CommentCount int    `db:"comment_count"`
}

type ccComment struct {
	orm.Entity
	ID     int     `db:"id"`
	UserID int     `db:"user_id"`
	Body   string  `db:"body"`
	User   *ccUser `db:"-"`
}

type counterCacheApp struct {
	cmd *command.CounterCacheCommand
}

func (a counterCacheApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.Add("counter_cache", a.cmd)
}

func setupCounterCacheEnv(t *testing.T) (*command.CounterCacheCommand, *orm.Table[ccUser]) {
	t.Helper()
	ctx := context.Background()
	connName := "cc_cmd_test"
	datasource.Drop(connName)
	conn, err := database.Open(connName, "sqlite:///:memory:")
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	if err := datasource.SetConnection(connName, conn); err != nil {
		t.Fatalf("SetConnection: %v", err)
	}
	t.Cleanup(func() {
		datasource.Drop(connName)
		_ = conn.Close()
	})

	for _, ddl := range []string{
		`CREATE TABLE counter_cache_users (id INTEGER PRIMARY KEY, name TEXT, comment_count INTEGER DEFAULT 0)`,
		`CREATE TABLE counter_cache_comments (id INTEGER PRIMARY KEY, user_id INTEGER, body TEXT)`,
		`INSERT INTO counter_cache_users (id, name, comment_count) VALUES (1, 'Alice', 0), (2, 'Bob', 0)`,
		`INSERT INTO counter_cache_comments (id, user_id, body) VALUES (1, 1, 'hi'), (2, 1, 'hello'), (3, 2, 'yo')`,
	} {
		if _, err := conn.Execute(ctx, ddl); err != nil {
			t.Fatalf("SQL %q: %v", ddl, err)
		}
	}

	locator := orm.NewTableLocator()
	users := orm.NewTable[ccUser](orm.TableConfig{
		Alias:      "Users",
		Table:      "counter_cache_users",
		Connection: connName,
	})
	comments := orm.NewTable[ccComment](orm.TableConfig{
		Alias:      "Comments",
		Table:      "counter_cache_comments",
		Connection: connName,
	})
	locator.Set("Users", users)
	locator.Set("Comments", comments)
	locator.Register("Users", func(_ *orm.TableLocator, _ orm.TableConfig) (datasource.Repository, error) { return users, nil })
	locator.Register("Comments", func(_ *orm.TableLocator, _ orm.TableConfig) (datasource.Repository, error) { return comments, nil })

	orm.AddBelongsTo(comments, "Users", users, orm.BelongsToConfig{ForeignKey: []string{"user_id"}})
	comments.AddBehavior("CounterCache", &orm.CounterCacheBehavior{
		Counters: map[string][]orm.Counter{
			"Users": {{Field: "comment_count"}},
		},
	})

	cmd := &command.CounterCacheCommand{}
	cmd.SetTableLocator(locator)
	return cmd, users
}

// Ports: Command/CounterCacheCommandTest::testExecute, Command/CounterCacheCommandTest::testExecuteWithOptions, Command/CounterCacheCommandTest::testExecuteFailure
func TestCounterCacheCommand(t *testing.T) {
	cmd, users := setupCounterCacheEnv(t)
	ctx := context.Background()

	runCC := func(argv ...string) (int, string, string) {
		out := consoletest.NewStubOutput()
		errOut := consoletest.NewStubOutput()
		io := console.NewConsoleIo(out, errOut, consoletest.NewStubInput())
		code, err := console.NewCommandRunner(counterCacheApp{cmd: cmd}, "cake").Run(ctx, append([]string{"cake"}, argv...), io)
		if err != nil {
			t.Fatalf("Run(%v): %v", argv, err)
		}
		return code, out.Output(), errOut.Output()
	}

	// testExecute
	code, out, errOut := runCC("counter_cache", "Comments")
	if code != console.CodeSuccess || errOut != "" || !strings.Contains(out, "Counter cache updated successfully.") {
		t.Fatalf("counter_cache Comments = %d, out=%q, err=%q", code, out, errOut)
	}
	u1, err := users.Get(ctx, 1)
	if err != nil || u1.CommentCount != 2 {
		t.Fatalf("user 1 comment_count = %d (err=%v), want 2", u1.CommentCount, err)
	}

	// testExecuteWithOptions
	code, _, errOut = runCC("counter_cache", "Comments", "--assoc", "Users", "--limit", "1", "--page", "1")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("counter_cache with options = %d, err=%q", code, errOut)
	}

	// testExecuteFailure
	code, _, errOut = runCC("counter_cache", "Users")
	if code != console.CodeError || !strings.Contains(errOut, "The specified model does not have the CounterCache behavior attached.") {
		t.Fatalf("counter_cache Users = %d, err=%q", code, errOut)
	}
}
