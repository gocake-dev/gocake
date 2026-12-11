package datasource

import (
	"testing"
	"unicode/utf8"
)

// FuzzDSN feeds arbitrary strings to the DSN parser. DATABASE_URL and other
// DSNs come from the environment and configuration files; whatever they
// hold, parsing returns a configuration or an error and never panics, and a
// configuration always names a driver and a connection class.
func FuzzDSN(f *testing.F) {
	for _, seed := range []string{
		"", "bagof:nope", "sqlite:///:memory:", "sqlite:////absolute/path",
		"mysql://root:secret@localhost:3306/database?log=1",
		"mysql://user:/?#][{}$%20@!@localhost:3306/database?log=1&quoteIdentifiers=1",
		"postgres://u:p@[::1]:5432/db?a[]=1&a[b]=2&a[]=3#frag",
		"file:///?types[]=notice&types[x][]=y&%zz=1",
		"Connection://localhost:3306/database?driver=Mysql&className=",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, dsn string) {
		config, err := ParseDSN(dsn)
		if err != nil {
			return
		}
		if dsn == "" {
			return
		}
		if _, ok := config["className"]; !ok {
			t.Fatalf("ParseDSN(%q) has no className: %v", dsn, config)
		}
		if _, ok := config["driver"]; !ok {
			t.Fatalf("ParseDSN(%q) has no driver: %v", dsn, config)
		}
		if p, ok := config["port"]; ok {
			if n, isInt := p.(int); isInt && (n < 0 || n > 65535) {
				t.Fatalf("ParseDSN(%q) port %d out of range", dsn, n)
			}
		}
		if db, ok := config["database"].(string); ok && utf8.ValidString(dsn) && !utf8.ValidString(db) {
			t.Fatalf("ParseDSN(%q) produced an invalid database name %q", dsn, db)
		}
	})
}
