package bake

import (
	"context"
	"errors"
	"html/template"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database/schema"
)

// REV-62: bake must not follow a dangling symlink when creating a file that
// does not exist (such as webroot/css/style.css).
func TestBakeTemplateRefusesDanglingStylesheetSymlink(t *testing.T) {
	name, _ := fixture(t)
	root := t.TempDir()
	templatesDir := filepath.Join(root, "templates")
	webroot := filepath.Join(root, "webroot")
	cssDir := filepath.Join(webroot, "css")
	if err := os.MkdirAll(cssDir, 0o750); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "escaped.css")
	linkPath := filepath.Join(cssDir, "style.css")
	if err := os.Symlink(outside, linkPath); err != nil {
		t.Fatal(err)
	}

	code, _, err := runBakeTemplate(t, "Articles", "--connection", name, "--path", templatesDir, "--webroot", webroot)
	if code == console.CodeSuccess || !errors.Is(err, ErrBake) {
		t.Fatalf("code=%d err=%v, want non-zero ErrBake refusing symlink", code, err)
	}
	if _, statErr := os.Stat(outside); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("symlink target %s was created: stat err = %v", outside, statErr)
	}
}

// REV-62: when two belongsTo associations share a foreign key, the first wins
// on view/form pages, and index writes one header and one cell per association
// (as BakeHelper::getViewFieldsData and index.twig do).
func TestTemplatesSharedForeignKeyBelongsTo(t *testing.T) {
	users := &Model{
		Alias:        "Users",
		Table:        "users",
		Entity:       "User",
		PrimaryKey:   "id",
		DisplayField: "username",
		Columns: []Column{
			{Name: "id", Field: "ID", Type: schema.TypeInteger, GoType: "int"},
			{Name: "username", Field: "Username", Type: schema.TypeString, GoType: "string"},
		},
	}
	articles := &Model{
		Alias:        "Articles",
		Table:        "articles",
		Entity:       "Article",
		PrimaryKey:   "id",
		DisplayField: "title",
		Columns: []Column{
			{Name: "id", Field: "ID", Type: schema.TypeInteger, GoType: "int"},
			{Name: "title", Field: "Title", Type: schema.TypeString, GoType: "string"},
			{Name: "user_id", Field: "UserID", Type: schema.TypeInteger, GoType: "int"},
		},
		Associations: []Association{
			{Kind: BelongsTo, Alias: "Authors", Target: "Users", Property: "author", Field: "Author", ForeignKey: "user_id"},
			{Kind: BelongsTo, Alias: "Reviewers", Target: "Users", Property: "reviewer", Field: "Reviewer", ForeignKey: "user_id"},
		},
	}
	tpl := &Templates{
		Name:     "Articles",
		Model:    articles,
		ModelPkg: "model",
		Targets:  map[string]*Model{"Users": users},
	}

	// View: first belongsTo (Author) wins.
	viewSrc, err := tpl.Source("view")
	if err != nil {
		t.Fatal(err)
	}
	viewStr := string(viewSrc)
	if !strings.Contains(viewStr, "<dt class=\"col-sm-3\">Author</dt>") || !strings.Contains(viewStr, "$article.Author") {
		t.Errorf("view should use first belongsTo Author:\n%s", viewStr)
	}
	if strings.Contains(viewStr, "$article.Reviewer") {
		t.Errorf("view should not use second belongsTo Reviewer for the same FK:\n%s", viewStr)
	}

	// Index: one header for user_id, and one cell per belongsTo association (Author then Reviewer).
	idxSrc, err := tpl.Source("index")
	if err != nil {
		t.Fatal(err)
	}
	idxStr := string(idxSrc)
	if got := strings.Count(idxStr, `{{(paginator).Sort "user_id"}}`); got != 1 {
		t.Errorf("index header count for user_id = %d, want 1:\n%s", got, idxStr)
	}
	authorPos := strings.Index(idxStr, "<td>{{with $article.Author}}")
	reviewerPos := strings.Index(idxStr, "<td>{{with $article.Reviewer}}")
	if authorPos < 0 || reviewerPos < 0 || authorPos > reviewerPos {
		t.Errorf("index should render Author cell then Reviewer cell (authorPos=%d, reviewerPos=%d):\n%s", authorPos, reviewerPos, idxStr)
	}
}

// REV-62: TemplateActions and ControllerActions return fresh copies.
func TestActionsReturnCopies(t *testing.T) {
	ta := TemplateActions()
	ta[0] = "mutated"
	if got := TemplateActions()[0]; got != "index" {
		t.Errorf("TemplateActions() was mutated: got %q", got)
	}
	ca := ControllerActions()
	ca[0] = "mutated"
	if got := ControllerActions()[0]; got != "index" {
		t.Errorf("ControllerActions() was mutated: got %q", got)
	}
}

// REV-62: every baked template parses cleanly with html/template in unit tests.
func TestAllBakedTemplatesParseWithHTMLTemplate(t *testing.T) {
	s := scanner(t)
	ctx := context.Background()
	tables, err := s.ListUnskipped(ctx)
	if err != nil {
		t.Fatal(err)
	}
	funcs := template.FuncMap{
		"form":      func() any { return nil },
		"paginator": func() any { return nil },
	}
	for _, table := range tables {
		m, err := s.Model(ctx, table, ModelOptions{})
		if err != nil {
			// Skip join tables with composite keys (not bakeable as standalone models).
			if errors.Is(err, ErrBake) {
				continue
			}
			t.Fatal(err)
		}
		targets := map[string]*Model{}
		for _, a := range m.Associations {
			if a.Self || targets[a.Target] != nil {
				continue
			}
			target, err := s.Target(ctx, a.Target)
			if err != nil {
				t.Fatal(err)
			}
			targets[a.Target] = target
		}
		tpl := &Templates{Name: m.Alias, Model: m, ModelPkg: "model", Targets: targets}
		for _, action := range TemplateActions() {
			src, err := tpl.Source(action)
			if err != nil {
				t.Fatalf("%s/%s: Source error: %v", m.Alias, action, err)
			}
			if _, err := template.New(m.Alias + "/" + action).Funcs(funcs).Parse(string(src)); err != nil {
				t.Errorf("%s/%s: html/template Parse failed: %v\n%s", m.Alias, action, err, src)
			}
		}
	}
}
