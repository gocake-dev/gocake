package command_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
)

type spyCacheEngine struct {
	mu      sync.Mutex
	gets    []string
	sets    []string
	deletes []string
	data    map[string]any
}

func newSpyCacheEngine() *spyCacheEngine {
	return &spyCacheEngine{data: map[string]any{}}
}

func (e *spyCacheEngine) Get(_ context.Context, key string) (any, bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.gets = append(e.gets, key)
	v, ok := e.data[key]
	return v, ok, nil
}

func (e *spyCacheEngine) Set(_ context.Context, key string, value any, _ time.Duration) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sets = append(e.sets, key)
	e.data[key] = value
	return nil
}

func (e *spyCacheEngine) Delete(_ context.Context, key string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.deletes = append(e.deletes, key)
	delete(e.data, key)
	return nil
}

func (e *spyCacheEngine) Clear(_ context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	clear(e.data)
	return nil
}

func (e *spyCacheEngine) resetCalls() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.gets = nil
	e.sets = nil
	e.deletes = nil
}

type schemaCacheApp struct{}

func (schemaCacheApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("schema_cache build", &command.SchemaCacheBuildCommand{}).
		Add("schema_cache clear", &command.SchemaCacheClearCommand{})
}

func setupSchemaCacheEnv(t *testing.T) (*database.Connection, *spyCacheEngine) {
	t.Helper()
	spy := newSpyCacheEngine()
	cache.Drop("orm_cache")
	cache.Drop(database.DefaultMetadataCache)
	if err := cache.SetConfig("orm_cache", spy); err != nil {
		t.Fatalf("SetConfig(orm_cache): %v", err)
	}
	if err := cache.SetConfig(database.DefaultMetadataCache, spy); err != nil {
		t.Fatalf("SetConfig(%s): %v", database.DefaultMetadataCache, err)
	}
	t.Cleanup(func() {
		cache.Drop("orm_cache")
		cache.Drop(database.DefaultMetadataCache)
	})

	connName := "schema_cmd_test"
	datasource.Drop(connName)
	conn, err := database.Open(connName, "sqlite:///:memory:")
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	ctx := context.Background()
	if _, err := conn.Execute(ctx, `CREATE TABLE articles (id INTEGER PRIMARY KEY, title TEXT)`); err != nil {
		t.Fatalf("CREATE TABLE articles: %v", err)
	}
	if _, err := conn.Execute(ctx, `CREATE TABLE tags (id INTEGER PRIMARY KEY, name TEXT)`); err != nil {
		t.Fatalf("CREATE TABLE tags: %v", err)
	}
	conn.CacheMetadata("orm_cache")
	if err := datasource.SetConnection(connName, conn); err != nil {
		t.Fatalf("datasource.SetConnection: %v", err)
	}
	t.Cleanup(func() {
		datasource.Drop(connName)
		_ = conn.Close()
	})
	return conn, spy
}

func execSchemaCache(t *testing.T, argv ...string) (int, string, string) {
	t.Helper()
	out := consoletest.NewStubOutput()
	errOut := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, consoletest.NewStubInput())
	code, err := console.NewCommandRunner(schemaCacheApp{}, "cake").Run(context.Background(), append([]string{"cake"}, argv...), io)
	if err != nil {
		t.Fatalf("Run(%v): %v", argv, err)
	}
	return code, out.Output(), errOut.Output()
}

// Ports: Command/SchemaCacheCommandsTest::testClearEnablesMetadataCache, Command/SchemaCacheCommandsTest::testBuildEnablesMetadataCache, Command/SchemaCacheCommandsTest::testBuildInvalidConnection, Command/SchemaCacheCommandsTest::testClearInvalidConnection
func TestSchemaCacheEnablesMetadataAndInvalidConnection(t *testing.T) {
	conn, _ := setupSchemaCacheEnv(t)

	// testClearEnablesMetadataCache
	conn.CacheMetadata("")
	code, _, errOut := execSchemaCache(t, "schema_cache", "clear", "--connection", "schema_cmd_test")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("clear = %d, err=%q", code, errOut)
	}
	col, err := schema.CollectionFor(conn)
	if err != nil {
		t.Fatalf("CollectionFor: %v", err)
	}
	if _, ok := col.(*schema.CachedCollection); !ok {
		t.Fatalf("CollectionFor = %T, want *schema.CachedCollection", col)
	}

	// testBuildEnablesMetadataCache
	conn.CacheMetadata("")
	code, _, errOut = execSchemaCache(t, "schema_cache", "build", "--connection", "schema_cmd_test")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("build = %d, err=%q", code, errOut)
	}
	col, err = schema.CollectionFor(conn)
	if err != nil {
		t.Fatalf("CollectionFor: %v", err)
	}
	if _, ok := col.(*schema.CachedCollection); !ok {
		t.Fatalf("CollectionFor = %T, want *schema.CachedCollection", col)
	}

	// testBuildInvalidConnection
	code, _, _ = execSchemaCache(t, "schema_cache", "build", "--connection", "derpy-derp", "articles")
	if code != console.CodeError {
		t.Fatalf("build invalid connection = %d, want CodeError", code)
	}

	// testClearInvalidConnection
	code, _, _ = execSchemaCache(t, "schema_cache", "clear", "--connection", "derpy-derp", "articles")
	if code != console.CodeError {
		t.Fatalf("clear invalid connection = %d, want CodeError", code)
	}
}

// Ports: Command/SchemaCacheCommandsTest::testBuildNoArgs, Command/SchemaCacheCommandsTest::testBuildNamedModel, Command/SchemaCacheCommandsTest::testBuildOverwritesExistingData, Command/SchemaCacheCommandsTest::testClearNoArgs, Command/SchemaCacheCommandsTest::testClearNamedModel
func TestSchemaCacheBuildAndClearOperations(t *testing.T) {
	_, spy := setupSchemaCacheEnv(t)

	// testBuildNoArgs
	spy.resetCalls()
	code, _, errOut := execSchemaCache(t, "schema_cache", "build", "--connection", "schema_cmd_test")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("build = %d, err=%q", code, errOut)
	}
	if len(spy.sets) < 2 {
		t.Fatalf("expected >= 2 Set calls, got %v", spy.sets)
	}

	// testBuildNamedModel
	spy.resetCalls()
	code, _, errOut = execSchemaCache(t, "schema_cache", "build", "--connection", "schema_cmd_test", "articles")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("build articles = %d, err=%q", code, errOut)
	}
	if !slices.Equal(spy.sets, []string{"schema_cmd_test_articles"}) || len(spy.deletes) != 0 {
		t.Fatalf("sets=%v deletes=%v", spy.sets, spy.deletes)
	}

	// testBuildOverwritesExistingData (no Get, no Delete, one Set)
	spy.resetCalls()
	code, _, errOut = execSchemaCache(t, "schema_cache", "build", "--connection", "schema_cmd_test", "articles")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("build overwrite = %d, err=%q", code, errOut)
	}
	if !slices.Equal(spy.sets, []string{"schema_cmd_test_articles"}) || len(spy.gets) != 0 || len(spy.deletes) != 0 {
		t.Fatalf("sets=%v gets=%v deletes=%v", spy.sets, spy.gets, spy.deletes)
	}

	// testClearNoArgs
	spy.resetCalls()
	code, _, errOut = execSchemaCache(t, "schema_cache", "clear", "--connection", "schema_cmd_test")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("clear = %d, err=%q", code, errOut)
	}
	if len(spy.deletes) < 2 {
		t.Fatalf("expected >= 2 Delete calls, got %v", spy.deletes)
	}

	// testClearNamedModel
	spy.resetCalls()
	code, _, errOut = execSchemaCache(t, "schema_cache", "clear", "--connection", "schema_cmd_test", "articles")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("clear articles = %d, err=%q", code, errOut)
	}
	if len(spy.sets) != 0 || !slices.Equal(spy.deletes, []string{"schema_cmd_test_articles"}) {
		t.Fatalf("sets=%v deletes=%v", spy.sets, spy.deletes)
	}
}
