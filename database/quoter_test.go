package database

import (
	"errors"
	"strings"
	"testing"
)

// quoteIdentifierCases are the identifiers of SqliteTest and MysqlTest
// ::testQuoteIdentifier, with "\x00" standing for the driver's quote.
var quoteIdentifierCases = [][2]string{
	{"name", "\x00name\x00"},
	{"Model.*", "\x00Model\x00.*"},
	{"Items.No_ 2", "\x00Items\x00.\x00No_ 2\x00"},
	{"Items.No_ 2 thing", "\x00Items\x00.\x00No_ 2 thing\x00"},
	{"Items.No_ 2 thing AS thing", "\x00Items\x00.\x00No_ 2 thing\x00 AS \x00thing\x00"},
	{"Items.Item Category Code = :c1", "\x00Items\x00.\x00Item Category Code\x00 = :c1"},
	{"MTD()", "MTD()"},
	{"(sm)", "(sm)"},
	{"name AS x", "\x00name\x00 AS \x00x\x00"},
	{"Model.name AS x", "\x00Model\x00.\x00name\x00 AS \x00x\x00"},
	{"Function(Something.foo)", "Function(\x00Something\x00.\x00foo\x00)"},
	{"Function(SubFunction(Something.foo))", "Function(SubFunction(\x00Something\x00.\x00foo\x00))"},
	{"Function(Something.foo) AS x", "Function(\x00Something\x00.\x00foo\x00) AS \x00x\x00"},
	{"name-with-minus", "\x00name-with-minus\x00"},
	{"my-name", "\x00my-name\x00"},
	{"Foo-Model.*", "\x00Foo-Model\x00.*"},
	{"Team.P%", "\x00Team\x00.\x00P%\x00"},
	{"Team.G/G", "\x00Team\x00.\x00G/G\x00"},
	{"Model.name as y", "\x00Model\x00.\x00name\x00 AS \x00y\x00"},
	{"nämé", "\x00nämé\x00"},
	{"aßa.nämé", "\x00aßa\x00.\x00nämé\x00"},
	{"aßa.*", "\x00aßa\x00.*"},
	{"Modeß.nämé as y", "\x00Modeß\x00.\x00nämé\x00 AS \x00y\x00"},
	{"Model.näme Datum as y", "\x00Model\x00.\x00näme Datum\x00 AS \x00y\x00"},
}

func checkQuoteIdentifier(t *testing.T, d Driver, quote string, extra [][2]string) {
	t.Helper()
	for _, c := range append(quoteIdentifierCases, extra...) {
		want := strings.ReplaceAll(c[1], "\x00", quote)
		if got := d.QuoteIdentifier(c[0]); got != want {
			t.Errorf("%s.QuoteIdentifier(%q) = %q, want %q", d.Name(), c[0], got, want)
		}
	}
}

// Ports: Database/Driver/SqliteTest::testQuoteIdentifier
//
// Generated SQL quotes every table and column name, so names that are
// reserved words or contain spaces, dashes or non-ASCII letters still work.
func TestSqliteQuoteIdentifier(t *testing.T) {
	d, err := NewDriver("Sqlite", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	checkQuoteIdentifier(t, d, `"`, nil)
}

// Ports: Database/Driver/MysqlTest::testQuoteIdentifier
//
// MySQL quotes with backticks, recognises DISTINCT inside aggregates and
// leaves an alias that is already quoted alone when SQL is compiled twice.
func TestMysqlQuoteIdentifier(t *testing.T) {
	d, err := NewDriver("Mysql", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	checkQuoteIdentifier(t, d, "`", [][2]string{
		{"COUNT(DISTINCT Something.foo)", "COUNT(DISTINCT `Something`.`foo`)"},
		{"count(distinct foo) AS x", "count(DISTINCT `foo`) AS `x`"},
		{"COUNT(`id`) AS `n`", "COUNT(`id`) AS `n`"},
	})
}

// Ports: Database/Driver/SqliteTest::testQuote, Database/Driver/PostgresTest::testQuote, Database/Driver/MysqlTest::testQuote
//
// Value quoting must produce a literal the server reads back unchanged:
// doubled quotes on every driver, and backslash escapes too for MySQL.
// PDO writes \' for a quote on MySQL; gocake doubles it, which MySQL reads
// the same and which cannot end the literal in NO_BACKSLASH_ESCAPES mode
// (TestQuotedLiteralsReadBack). Bytes that are not UTF-8 are kept.
func TestQuote(t *testing.T) {
	doubled := [][2]string{
		{"name", "'name'"}, {"Model.*", "'Model.*'"}, {"O'hare", "'O''hare'"},
		{"O''hare", "'O''''hare'"}, {`O\slash`, `'O\slash'`},
	}
	cases := map[string][][2]string{
		"Sqlite":   doubled,
		"Postgres": doubled,
		"Mysql": {
			{"name", "'name'"}, {"Model.*", "'Model.*'"}, {"O'hare", `'O''hare'`},
			{"O''hare", `'O''''hare'`}, {`O\slash`, `'O\\slash'`},
			{"caf\xe9'", "'caf\xe9'''"}, {"a\x00\n\r\x1a\"b", `'a\0\n\r\Z\"b'`},
		},
	}
	for name, values := range cases {
		d, err := NewDriver(name, map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range values {
			if got := d.Quote(c[0]); got != c[1] {
				t.Errorf("%s.Quote(%q) = %q, want %q", name, c[0], got, c[1])
			}
		}
	}
}

// Ports: Database/DriverTest::testConstructorException
//
// A configuration that says "login" instead of "username" would otherwise
// connect as the default user; it is rejected with a hint.
func TestDriverRejectsLogin(t *testing.T) {
	_, err := NewDriver("Mysql", map[string]any{"login": "Bear"})
	if !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), `please pass "username" instead of "login"`) {
		t.Fatalf("error = %v", err)
	}
}

// PostgreSQL numbers its placeholders; question marks inside literals,
// quoted identifiers and comments are not placeholders.
func TestRebindNumbered(t *testing.T) {
	cases := [][2]string{
		{"SELECT 1", "SELECT 1"},
		{"SELECT ? + ?", "SELECT $1 + $2"},
		{"SELECT '?', \"a?\", ? -- why?\n, ? /* ? */", "SELECT '?', \"a?\", $1 -- why?\n, $2 /* ? */"},
		{"SELECT 'it''s?', ?", "SELECT 'it''s?', $1"},
		{"SELECT 'unterminated ?", "SELECT 'unterminated ?"},
	}
	for _, c := range cases {
		if got := rebindNumbered(c[0]); got != c[1] {
			t.Errorf("rebindNumbered(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}
