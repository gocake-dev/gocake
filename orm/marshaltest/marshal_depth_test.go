package marshaltest

import (
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/orm"
)

// Essay belongs to a writer, who has one bio: two levels of association.
type Essay struct {
	orm.Entity
	ID       int
	AuthorID *int
	Title    string
	Writer   *ormtest.Writer
}

// Request data is marshalled one association deep: the writer under an
// essay is built, but the bio under that writer is not, because the
// nested marshaller gets no associations of its own (CakePHP's default
// 'associated' for a nested entity is empty). Otherwise a form could
// create rows in tables the controller never exposed, and data nested
// many levels deep would make that many entities.
func TestNestedDataMarshalsOneLevel(t *testing.T) {
	essays := orm.NewTable[Essay](orm.TableConfig{Alias: "Essays"})
	writers := orm.NewTable[ormtest.Writer](orm.TableConfig{Alias: "Authors"})
	bios := orm.NewTable[ormtest.Bio](orm.TableConfig{Alias: "Bios"})
	orm.AddBelongsTo(essays, "Writers", writers, orm.BelongsToConfig{ForeignKey: []string{"author_id"}})
	orm.AddHasOne(writers, "Bios", bios, orm.HasOneConfig{})

	data := map[string]any{"title": "On depth", "writer": map[string]any{"name": "mark", "bio": map[string]any{"body": "secret"}}}
	e := ormtest.MustNewEntity(t, essays, data)
	if e.Writer == nil || e.Writer.Name != "mark" || !e.IsDirty("writer") {
		t.Fatalf("NewEntity: writer %+v, dirty %v; want the writer marshalled", e.Writer, e.IsDirty("writer"))
	}
	if e.Writer.Bio != nil || e.Writer.IsDirty("bio") {
		t.Errorf("NewEntity marshalled the writer's bio %+v", e.Writer.Bio)
	}

	stored := &Essay{ID: 1, Title: "On depth", Writer: &ormtest.Writer{ID: 2, Name: "mark"}}
	stored.Clean()
	stored.Writer.Clean()
	ormtest.MustPatchEntity(t, essays, stored, map[string]any{"writer": map[string]any{"name": "Mark", "bio": map[string]any{"body": "secret"}}})
	if stored.Writer.Name != "Mark" || stored.Writer.Bio != nil {
		t.Errorf("PatchEntity: writer %+v; want the name patched and no bio", stored.Writer)
	}

	// The writer's own table still marshals its bio.
	w := ormtest.MustNewEntity(t, writers, map[string]any{"name": "mark", "bio": map[string]any{"body": "secret"}})
	if w.Bio == nil || w.Bio.Body != "secret" {
		t.Errorf("Writers.NewEntity: bio %+v; want it marshalled", w.Bio)
	}
}

// A self-referential belongsTo nested many levels deep in request data
// builds the first parent only, however deep the data goes.
func TestNestedSelfReferenceMarshalsOneLevel(t *testing.T) {
	categories := orm.NewTable[ormtest.Category](orm.TableConfig{Alias: "Categories"})
	orm.AddBelongsTo(categories, "Parents", categories, orm.BelongsToConfig{ForeignKey: []string{"parent_id"}, Property: "parent"})

	data := map[string]any{"name": "leaf"}
	for range 50 {
		data = map[string]any{"name": "level", "parent": data}
	}
	c := ormtest.MustNewEntity(t, categories, data)
	if c.Parent == nil || c.Parent.Name != "level" {
		t.Fatalf("parent %+v; want the first level marshalled", c.Parent)
	}
	if c.Parent.Parent != nil {
		t.Errorf("the parent's parent %+v was marshalled; want one level only", c.Parent.Parent)
	}
}
