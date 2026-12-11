package bake

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
)

// A field hidden with `bake model --hidden` is a secret the application
// chose to keep out of JSON; bake template reads the baked entity (as
// TemplateCommand reads newEmptyEntity()->getHidden()) so the secret is
// not printed on the index or view page, nor in another page's table of
// related rows. Without an entity the default list (password) is hidden.
func TestTemplateHidesTheEntityHiddenFields(t *testing.T) {
	name, _ := fixture(t)
	conn := openConn(t, name)
	if _, err := conn.Execute(context.Background(), `ALTER TABLE users ADD COLUMN api_key VARCHAR(64)`); err != nil {
		t.Fatal(err)
	}
	modelDir := filepath.Join(t.TempDir(), "model")
	for _, argv := range [][]string{
		{"Users", "--hidden", "api_key"},
		{"Articles", "--hidden", "slug"},
	} {
		if code, out := runBake(t, append(argv, "--connection", name, "--path", modelDir)...); code != console.CodeSuccess {
			t.Fatalf("bake model %v: exit %d\n%s", argv, code, out)
		}
	}
	dir := t.TempDir()
	code, out, err := runBakeTemplate(t, "Users", "--connection", name, "--path", dir, "--model-path", modelDir)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("exit %d, %v:\n%s", code, err, out)
	}
	for _, page := range []string{"index", "view"} {
		src := readFile(t, filepath.Join(dir, "Users", page+".html"))
		if strings.Contains(src, "ApiKey") || strings.Contains(src, "api_key") || strings.Contains(src, "Api Key") {
			t.Errorf("%s shows the hidden api_key:\n%s", page, src)
		}
	}
	view := readFile(t, filepath.Join(dir, "Users", "view.html"))
	if !strings.Contains(view, `<h2 class="h4">Related Articles</h2>`) || strings.Contains(view, "Slug") {
		t.Errorf("the related articles show the hidden slug, or are missing:\n%s", view)
	}
	if add := readFile(t, filepath.Join(dir, "Users", "add.html")); !strings.Contains(add, `{{(form).Control "api_key" "maxlength" "64"}}`) {
		t.Errorf("the form lacks api_key:\n%s", add)
	}

	// Without a baked entity, token, password and passwd are hidden.
	code, out, err = runBakeTemplate(t, "Users", "index", "--connection", name, "--path", dir, "--model-path", t.TempDir(), "--force")
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("exit %d, %v:\n%s", code, err, out)
	}
	if src := readFile(t, filepath.Join(dir, "Users", "index.html")); strings.Contains(src, "password") || !strings.Contains(src, `Sort "api_key"`) {
		t.Errorf("index without an entity:\n%s", src)
	}
}

// --primary-key names the key the ORM uses, but the schema's own primary
// key stays out of the accessible fields (getFields removes
// $schema->getPrimaryKey()), so the real id cannot be mass-assigned; a key
// that is not a column is refused rather than baked into a broken table.
func TestModelPrimaryKeyOptionKeepsTheSchemaKeyGuarded(t *testing.T) {
	name, _ := fixture(t)
	conn := openConn(t, name)
	if _, err := conn.Execute(context.Background(), `CREATE TABLE members (id INTEGER PRIMARY KEY AUTOINCREMENT, uuid VARCHAR(36) NOT NULL, name VARCHAR(100) NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	s, err := NewScanner(conn)
	if err != nil {
		t.Fatal(err)
	}
	m := model(t, s, "Members", ModelOptions{PrimaryKey: "uuid"})
	if m.PrimaryKey != "uuid" {
		t.Errorf("PrimaryKey = %q", m.PrimaryKey)
	}
	if slices.Contains(m.Accessible, "id") || !slices.Equal(m.Accessible, []string{"uuid", "name"}) {
		t.Errorf("Accessible = %v, want [uuid name]", m.Accessible)
	}
	if _, err := s.Model(context.Background(), "Members", ModelOptions{PrimaryKey: "nope"}); !errors.Is(err, ErrBake) {
		t.Errorf("--primary-key nope: %v", err)
	}
	if code, _, err := runBakeErr(t, "Members", "--connection", name, "--path", t.TempDir(), "--primary-key", "nope"); code == console.CodeSuccess || !errors.Is(err, ErrBake) {
		t.Errorf("bake model --primary-key nope: exit %d, %v", code, err)
	}
}
