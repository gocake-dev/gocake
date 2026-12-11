package managertest

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/migrations"
)

// Ports: Migrations/Util/UtilTest::testGetCurrentTimestamp, Migrations/Util/UtilTest::testGetVersionFromFileName, Migrations/Util/UtilTest::testGetVersionFromFileNameErrorNoVersion, Migrations/Util/UtilTest::testGetVersionFromFileNameErrorZeroVersion, Migrations/Util/UtilTest::testMapClassNameToFileName, Migrations/Util/UtilTest::testMapFileNameToClassName
func TestUtilTimestampsVersionsAndNaming(t *testing.T) {
	ts := migrations.CurrentTimestamp()
	if !regexp.MustCompile(`^\d{14}$`).MatchString(ts) {
		t.Fatalf("CurrentTimestamp = %q", ts)
	}
	tsPlus := migrations.CurrentTimestamp(60)
	if tsPlus == ts {
		t.Fatalf("CurrentTimestamp(60) = %q, expected different from %q", tsPlus, ts)
	}

	v, err := migrations.VersionFromFileName("20240101120000_create_users.php")
	if err != nil || v != 20240101120000 {
		t.Fatalf("VersionFromFileName = (%d, %v)", v, err)
	}
	if _, err := migrations.VersionFromFileName("create_users.php"); err == nil {
		t.Fatal("expected error for missing version")
	}
	if _, err := migrations.VersionFromFileName("00000000000000_create_users.php"); err == nil {
		t.Fatal("expected error for zero version")
	}

	gotFile := migrations.MapClassNameToFileNameAt("CreateUserTable", "20240101000000")
	if gotFile != "20240101000000_create_user_table.php" {
		t.Fatalf("MapClassNameToFileNameAt = %q", gotFile)
	}
	gotFile2 := migrations.MapClassNameToFileNameAt("LimitResourceNamesTo30Chars", "20240101000000")
	if gotFile2 != "20240101000000_limit_resource_names_to_30_chars.php" {
		t.Fatalf("MapClassNameToFileNameAt digits = %q", gotFile2)
	}
	if got := migrations.MapClassNameToFileName("CreateUsers"); !regexp.MustCompile(`^\d{14}_create_users\.php$`).MatchString(got) {
		t.Fatalf("MapClassNameToFileName = %q", got)
	}

	if cls := migrations.MapFileNameToClassName("20240101000000_create_user_table.php"); cls != "CreateUserTable" {
		t.Fatalf("MapFileNameToClassName = %q", cls)
	}
	if cls := migrations.MapFileNameToClassName("20240101000000.php"); cls != "V20240101000000" {
		t.Fatalf("MapFileNameToClassName no-name = %q", cls)
	}
	if cls := migrations.MapFileNameToClassName("20240101000000_create_users.go"); cls != "CreateUsers" {
		t.Fatalf("MapFileNameToClassName .go = %q", cls)
	}
}

// Ports: Migrations/Util/UtilTest::testGetExistingMigrationClassNames, Migrations/Util/UtilTest::testGetExistingMigrationClassNamesWithFile, Migrations/Util/UtilTest::testGetFiles, Migrations/Util/UtilTest::testGlobAll, Migrations/Util/UtilTest::testGlobPath
func TestUtilFilesGlobsAndExistingClassNames(t *testing.T) {
	dir := t.TempDir()
	subA := filepath.Join(dir, "a")
	subB := filepath.Join(dir, "b")
	if err := os.MkdirAll(subA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subB, 0o755); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(subA, "20240101000001_create_users.php")
	f2 := filepath.Join(subB, "20240101000002_create_posts.php")
	fInvalid := filepath.Join(subA, "not_a_migration.txt")
	for _, f := range []string{f1, f2, fInvalid} {
		if err := os.WriteFile(f, []byte("test"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// ExistingMigrationClassNames on directory vs regular file.
	names, err := migrations.ExistingMigrationClassNames(subA)
	if err != nil || !slices.Equal(names, []string{"CreateUsers"}) {
		t.Fatalf("ExistingMigrationClassNames(dir) = (%v, %v)", names, err)
	}
	namesFromFile, err := migrations.ExistingMigrationClassNames(f1)
	if err != nil || len(namesFromFile) != 0 {
		t.Fatalf("ExistingMigrationClassNames(file) = (%v, %v), want empty", namesFromFile, err)
	}

	// GlobPath with brace expansion and GlobAll.
	globbed, err := migrations.GlobPath(filepath.Join(dir, "{a,b}", "*.php"))
	if err != nil || len(globbed) != 2 {
		t.Fatalf("GlobPath brace = (%v, %v)", globbed, err)
	}
	all, err := migrations.GlobAll([]string{filepath.Join(subA, "*.php"), filepath.Join(subB, "*.php")})
	if err != nil || len(all) != 2 {
		t.Fatalf("GlobAll = (%v, %v)", all, err)
	}

	// MigrationFiles deduplicates overlapping paths.
	files, err := migrations.MigrationFiles(subA, subA, subB)
	if err != nil || len(files) != 2 {
		t.Fatalf("MigrationFiles = (%v, %v)", files, err)
	}
}

// Ports: Migrations/Util/TableFinderTest::testFetchTableNames, Migrations/Util/TableFinderTest::testGetTableNames
func TestTableFinderFetchAndFilter(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	if err := migrations.NewTable("articles", nil, a).AddColumn("title", migrations.TypeString, nil).Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("users", nil, a).AddColumn("name", migrations.TypeString, nil).Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("blog_phinxlog", nil, a).AddColumn("version", migrations.TypeBigInteger, nil).Create(ctx); err != nil {
		t.Fatal(err)
	}

	coll, err := schema.NewCollection(a.Connection())
	if err != nil {
		t.Fatal(err)
	}
	finder := migrations.NewTableFinder("test")

	raw, err := finder.FetchTableNames(ctx, coll)
	if err != nil || !slices.Contains(raw, "articles") || !slices.Contains(raw, "phinxlog") {
		t.Fatalf("FetchTableNames = (%v, %v)", raw, err)
	}

	filtered, err := finder.TableNames(ctx, coll, migrations.TableFinderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(filtered, "articles") || !slices.Contains(filtered, "users") {
		t.Fatalf("TableNames missing user tables: %v", filtered)
	}
	if slices.Contains(filtered, "phinxlog") || slices.Contains(filtered, "blog_phinxlog") {
		t.Fatalf("TableNames should exclude phinxlog tables: %v", filtered)
	}
}
