package schema

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// Ports: Database/Schema/MysqlSchemaDialectTest::testColumnSqlPrimaryKey
//
// An integer id that alone is the primary key auto-increments, whatever
// its integer size, so a table declared without saying so still numbers
// its rows.
func TestMysqlColumnSQLPrimaryKey(t *testing.T) {
	d, conn := mysqlDialect(t)
	for typ, want := range map[string]string{
		TypeInteger:    "`id` INTEGER NOT NULL AUTO_INCREMENT",
		TypeBigInteger: "`id` BIGINT NOT NULL AUTO_INCREMENT",
	} {
		articles := NewTableSchema("articles", Column{Name: "id", Type: typ, Null: new(false)})
		must(t, articles.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}}))
		assertSQL(t, d.ColumnSQL, articles, "id", want)
		created, err := articles.CreateSQL(conn)
		must(t, err)
		run(t, conn, append(created, "DROP TABLE articles"))
	}
}

// Ports: Database/Schema/MysqlSchemaDialectTest::testConstraintSql, Database/Schema/MysqlSchemaDialectTest::testIndexSql
//
// MySQL declares keys and indexes inside CREATE TABLE, unique keys and
// indexes with a prefix length per column when one is given. Each line is
// created on the server, except the prefix length case: the PHP case puts
// a prefix on an integer column, which MySQL rejects, so it is created with
// a string in its place.
func TestMysqlConstraintAndIndexSQL(t *testing.T) {
	d, conn := mysqlDialect(t)
	fk := func(update string) string {
		return "CONSTRAINT `author_id_idx` FOREIGN KEY (`author_id`) REFERENCES `authors` (`id`) ON UPDATE " + update + " ON DELETE RESTRICT"
	}
	want := []string{
		"PRIMARY KEY (`title`)",
		"UNIQUE KEY `unique_idx` (`title`, `author_id`)",
		fk("RESTRICT"), fk("CASCADE"), fk("RESTRICT"), fk("SET NULL"), fk("NO ACTION"),
		// MySQL writes no deferrable mode (the PHP provider has no such case).
		fk("NO ACTION"),
		"CONSTRAINT `author_id_check` CHECK (author_id > 0)",
	}
	run(t, conn, []string{"CREATE TABLE authors (id INTEGER PRIMARY KEY)"})
	for i, tc := range constraintCases {
		articles := articlesForKeys("articles")
		must(t, articles.AddConstraint(tc.c))
		assertSQL(t, d.ConstraintSQL, articles, constraintName(tc.c), want[i])
		created, err := articles.CreateSQL(conn)
		must(t, err)
		run(t, conn, append(created, "DROP TABLE articles"))
	}

	articles := articlesForKeys("articles")
	must(t, articles.AddConstraint(&Index{Name: "length_idx", Type: ConstraintUnique,
		Columns: []string{"author_id", "title"}, Length: map[string]int{"author_id": 5, "title": 4}}))
	assertSQL(t, d.ConstraintSQL, articles, "length_idx", "UNIQUE KEY `length_idx` (`author_id`(5), `title`(4))")
	prefixed := NewTableSchema("prefixed",
		Column{Name: "title", Type: TypeString, Length: new(255)},
		Column{Name: "author_id", Type: TypeString, Length: new(20)})
	must(t, prefixed.AddConstraint(&Index{Name: "length_idx", Type: ConstraintUnique,
		Columns: []string{"author_id", "title"}, Length: map[string]int{"author_id": 5, "title": 4}}))
	created, err := prefixed.CreateSQL(conn)
	must(t, err)
	run(t, conn, created)

	indexed := articlesForKeys("indexed")
	must(t, indexed.AddIndex(Index{Name: "key_key", Type: IndexIndex, Columns: []string{"author_id"}}))
	must(t, indexed.AddIndex(Index{Name: "full_text", Type: IndexFulltext, Columns: []string{"title"}}))
	assertSQL(t, d.IndexSQL, indexed, "key_key", "KEY `key_key` (`author_id`)")
	assertSQL(t, d.IndexSQL, indexed, "full_text", "FULLTEXT KEY `full_text` (`title`)")
	created, err = indexed.CreateSQL(conn)
	must(t, err)
	run(t, conn, created)
}

// Ports: Database/Schema/MysqlSchemaDialectTest::testAddConstraintSql, Database/Schema/MysqlSchemaDialectTest::testDropConstraintSql
//
// Foreign keys are added after the tables exist (so that tables may refer
// to each other) and dropped before the tables go.
func TestMysqlAddAndDropConstraintSQL(t *testing.T) {
	_, conn := mysqlDialect(t)
	posts := postsWithForeignKeys(t)
	add, err := posts.AddConstraintSQL(conn)
	must(t, err)
	wantAdd := []string{
		"ALTER TABLE `posts` ADD CONSTRAINT `author_fk` FOREIGN KEY (`author_id`) REFERENCES `authors` (`id`) ON UPDATE CASCADE ON DELETE CASCADE;",
		"ALTER TABLE `posts` ADD CONSTRAINT `category_fk` FOREIGN KEY (`category_id`, `category_name`) REFERENCES `categories` (`id`, `name`) ON UPDATE CASCADE ON DELETE CASCADE;",
	}
	if !slices.Equal(add, wantAdd) {
		t.Errorf("add:\n got %q\nwant %q", add, wantAdd)
	}
	drop, err := posts.DropConstraintSQL(conn)
	must(t, err)
	wantDrop := []string{"ALTER TABLE `posts` DROP FOREIGN KEY `author_fk`;", "ALTER TABLE `posts` DROP FOREIGN KEY `category_fk`;"}
	if !slices.Equal(drop, wantDrop) {
		t.Errorf("drop:\n got %q\nwant %q", drop, wantDrop)
	}

	// The constraints left in place make CreateSQL declare them too; build
	// the table without them, then add and drop them.
	bare := NewTableSchema("posts")
	for _, name := range posts.Columns() {
		c, err := posts.Column(name)
		must(t, err)
		bare.AddColumn(c)
	}
	created, err := bare.CreateSQL(conn)
	must(t, err)
	run(t, conn, []string{"CREATE TABLE authors (id INTEGER PRIMARY KEY)",
		"CREATE TABLE categories (id INTEGER, name INTEGER, PRIMARY KEY (id, name))"})
	run(t, conn, created)
	run(t, conn, add)
	run(t, conn, drop)
}

// Ports: Database/Schema/MysqlSchemaDialectTest::testCreateSqlJson, Database/Schema/MysqlSchemaDialectTest::testCreateTemporary, Database/Schema/MysqlSchemaDialectTest::testCreateSqlCompositeIntegerKey
//
// One CREATE TABLE carries columns, keys and the engine, charset and
// collation options. MySQL can auto-increment the first column of a
// composite key, so an explicit AutoIncrement is kept there.
func TestMysqlCreateSQL(t *testing.T) {
	_, conn := mysqlDialect(t)
	posts := NewTableSchema("posts",
		Column{Name: "id", Type: TypeInteger, Null: new(false)},
		Column{Name: "data", Type: TypeJSON})
	must(t, posts.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}}))
	posts.SetOptions(map[string]any{"engine": "InnoDB", "charset": "utf8", "collate": "utf8_general_ci"})
	assertStatements(t, posts, conn, []string{"CREATE TABLE `posts` (\n" +
		"`id` INTEGER NOT NULL AUTO_INCREMENT,\n" +
		"`data` JSON,\n" +
		"PRIMARY KEY (`id`)\n" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8 COLLATE=utf8_general_ci"})

	temporary := NewTableSchema("schema_articles", Column{Name: "id", Type: TypeInteger, Null: new(false)})
	temporary.SetTemporary(true)
	sql, err := temporary.CreateSQL(conn)
	must(t, err)
	if !strings.Contains(sql[0], "CREATE TEMPORARY TABLE") {
		t.Errorf("temporary: %s", sql[0])
	}
	run(t, conn, sql)

	tags, composite := compositeKeyTables(t)
	assertStatements(t, tags, conn, []string{"CREATE TABLE `articles_tags` (\n" +
		"`article_id` INTEGER NOT NULL,\n" +
		"`tag_id` INTEGER NOT NULL,\n" +
		"PRIMARY KEY (`article_id`, `tag_id`)\n)"})
	assertStatements(t, composite, conn, []string{"CREATE TABLE `composite_key` (\n" +
		"`id` INTEGER NOT NULL AUTO_INCREMENT,\n" +
		"`account_id` INTEGER NOT NULL,\n" +
		"PRIMARY KEY (`id`, `account_id`)\n)"})
}

// MysqlSchemaDialectTest::testCreateSql with the server gocake assumes:
// comments, a collation on a CHAR column and native JSON (the PHP case
// asks for MySQL 5.6, where JSON is LONGTEXT; see the deviation).
func TestMysqlCreateSQLWithCommentsAndCollation(t *testing.T) {
	_, conn := mysqlDialect(t)
	posts := NewTableSchema("posts",
		Column{Name: "id", Type: TypeInteger, Null: new(false)},
		Column{Name: "title", Type: TypeString, Null: new(false), Comment: "The title"},
		Column{Name: "body", Type: TypeText},
		Column{Name: "data", Type: TypeJSON},
		Column{Name: "hash", Type: TypeChar, Fixed: true, Length: new(40), Collate: "latin1_bin", Null: new(false)},
		Column{Name: "created", Type: TypeDatetime})
	must(t, posts.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}}))
	posts.SetOptions(map[string]any{"engine": "InnoDB", "charset": "utf8", "collate": "utf8_general_ci"})
	assertStatements(t, posts, conn, []string{"CREATE TABLE `posts` (\n" +
		"`id` INTEGER NOT NULL AUTO_INCREMENT,\n" +
		"`title` VARCHAR(255) NOT NULL COMMENT 'The title',\n" +
		"`body` TEXT,\n" +
		"`data` JSON,\n" +
		"`hash` CHAR(40) COLLATE latin1_bin NOT NULL,\n" +
		"`created` DATETIME,\n" +
		"PRIMARY KEY (`id`)\n" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8 COLLATE=utf8_general_ci"})
}

// Ports: Database/Schema/MysqlSchemaDialectTest::testDropSql, Database/Schema/MysqlSchemaDialectTest::testTruncateSql
//
// TRUNCATE TABLE empties the table and restarts its AUTO_INCREMENT.
func TestMysqlDropAndTruncateSQL(t *testing.T) {
	_, conn := mysqlDialect(t)
	articles := NewTableSchema("articles", Column{Name: "id", Type: TypeInteger, Null: new(false)})
	must(t, articles.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}}))
	created, err := articles.CreateSQL(conn)
	must(t, err)
	run(t, conn, append(created, "INSERT INTO articles () VALUES ()"))
	truncate, err := articles.TruncateSQL(context.Background(), conn)
	must(t, err)
	if !slices.Equal(truncate, []string{"TRUNCATE TABLE `articles`"}) {
		t.Errorf("truncate: %q", truncate)
	}
	run(t, conn, truncate)
	drop, err := articles.DropSQL(conn)
	must(t, err)
	if !slices.Equal(drop, []string{"DROP TABLE `articles`"}) {
		t.Errorf("drop: %q", drop)
	}
	run(t, conn, drop)
}
