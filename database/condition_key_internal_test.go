package database

import (
	"errors"
	"testing"
)

// A condition key is a field followed by an operator and nothing else:
// the query builder's conditions refuse a key whose field carries SQL after
// a name (the quoter used to copy the tail of "Users.id*1=..." raw) or
// that starts with a parenthesis, so a key cannot widen a filter even
// when it comes from somewhere it should not (REV-71).
func TestCompileConditionsRefusesSmuggledKeys(t *testing.T) {
	for _, key := range []string{
		"Users.id*1=(1)OR(1=1)OR(1)",
		"(1=1) OR id",
		"(id)",
		"id;DELETE",
		"id--",
		"id/*x*/",
		"Users.id' =",
		"LOWER(name) OR 1=1 OR LOWER(name)",
		"id = 1 OR id",
		// MySQL reads || as OR, so "id || ? AND tenant_id = ?" matched
		// every row with a non-zero id (review 225, REV-77).
		"id ||",
		"id =||",
		"id ||/",
		"",
	} {
		if sql, err := compileKey(t, key); !errors.Is(err, ErrInvalidExpression) {
			t.Errorf("%q: sql %q, err %v; want ErrInvalidExpression", key, sql, err)
		}
	}
	for key, want := range map[string]string{
		"Users.id":           `"Users"."id" = :c0`,
		"id >=":              `"id" >= :c0`,
		"title NOT LIKE":     `"title" NOT LIKE :c0`,
		"LOWER(Users.email)": `LOWER("Users"."email") = :c0`,
	} {
		sql, err := compileKey(t, key)
		if err != nil || sql != want {
			t.Errorf("%q: sql %q, err %v; want %q", key, sql, err, want)
		}
	}
}

// splitKey reads the grammar of condition_key.go: names, quoted names,
// calls with arithmetic, DISTINCT and nested calls as fields; word and
// symbol operators; nothing that ends one comparison and starts another.
func TestSplitKey(t *testing.T) {
	good := map[string][2]string{
		"Users.name":                                 {"Users.name", ""},
		"  Users.name   is   not ":                   {"Users.name", "IS NOT"},
		"FUNC(Users.first + Users.last) is not":      {"FUNC(Users.first + Users.last)", "IS NOT"},
		"FUNC(Users.name + Users.id) NOT SIMILAR TO": {"FUNC(Users.name + Users.id)", "NOT SIMILAR TO"},
		"COUNT(DISTINCT Articles.id) >":              {"COUNT(DISTINCT Articles.id)", ">"},
		"COUNT(*) >=":                                {"COUNT(*)", ">="},
		"COALESCE(a, (b * -2), LOWER(c)) <>":         {"COALESCE(a, (b * -2), LOWER(c))", "<>"},
		`"Users"."name" @>`:                          {`"Users"."name"`, "@>"},
		"`Users`.`name` !~":                          {"`Users`.`name`", "!~"},
		"deleted_at IS NOT DISTINCT FROM":            {"deleted_at", "IS NOT DISTINCT FROM"},
		"Users.name \\":                              {"Users.name", "\\"},
		"Ünïcode_naam =":                             {"Ünïcode_naam", "="},
	}
	for key, want := range good {
		field, op, ok := splitKey(key)
		if !ok || field != want[0] || op != want[1] {
			t.Errorf("%q: (%q, %q, %v), want (%q, %q)", key, field, op, ok, want[0], want[1])
		}
	}
	for _, key := range []string{
		"1=1 OR id =", "id OR", "id = 1 =", "id #", "id ::", "id ?", "id;", "id ;",
		"FUNC(a) b", "FUNC(SELECT a FROM b)", "FUNC(a", "FUNC(a))", "FUNC('x')",
		`"a""b"`, `"a`, "``", "a.", ".a", "a..b", "id AND", "id = (1)", "id -- x",
	} {
		if field, op, ok := splitKey(key); ok {
			t.Errorf("%q: accepted as (%q, %q)", key, field, op)
		}
	}
}

// compileKey compiles the condition {key: 1} as a query compiles its
// WHERE clause on SQLite: quoted, then written.
func compileKey(t *testing.T, key string) (string, error) {
	t.Helper()
	d, err := NewDriver("Sqlite", map[string]any{"database": ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	var b ValueBinder
	return prepareTree(d, NewQueryExpression(map[string]any{key: 1}, nil, "AND")).SQL(&b)
}
