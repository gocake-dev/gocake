package savetest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// The entities of the save option tests: a post belongs to a writer and
// a section and has notes and one summary; a writer has one mentor; a
// mentor belongs to many badges; a note belongs to a writer.
type SoPost struct {
	orm.Entity
	ID        int
	WriterID  *int
	SectionID *int
	Title     string
	Writer    *SoWriter
	Section   *SoSection
	Notes     []SoNote
	Summary   *SoSummary
}

type SoWriter struct {
	orm.Entity
	ID     int
	Name   string
	Mentor *SoMentor
}

type SoSection struct {
	orm.Entity
	ID   int
	Name string
}

type SoNote struct {
	orm.Entity
	ID       int
	SoPostID int `orm:"post_id"`
	WriterID *int
	Body     string
	Writer   *SoWriter
}

type SoSummary struct {
	orm.Entity
	ID       int
	SoPostID int `orm:"post_id"`
	Body     string
}

type SoMentor struct {
	orm.Entity
	ID         int
	SoWriterID int `orm:"writer_id"`
	Name       string
	Badges     []SoBadge
}

type SoBadge struct {
	orm.Entity
	ID   int
	Name string
}

// soTables holds the tables of the save option tests.
type soTables struct {
	posts    *orm.Table[SoPost]
	writers  *orm.Table[SoWriter]
	sections *orm.Table[SoSection]
	notes    *orm.Table[SoNote]
	sums     *orm.Table[SoSummary]
	mentors  *orm.Table[SoMentor]
	badges   *orm.Table[SoBadge]
	conn     *database.Connection
}

// soSetup creates the tables of the save option tests on a fresh
// database and associates them.
func soSetup(t *testing.T, kind, dsn string) soTables {
	t.Helper()
	name := ormtest.CreateTable(t, kind, dsn, "name VARCHAR(50)", "writers")
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE posts (id " + pk + ", writer_id INTEGER, section_id INTEGER, title VARCHAR(50))",
		"CREATE TABLE sections (id " + pk + ", name VARCHAR(50))",
		"CREATE TABLE notes (id " + pk + ", post_id INTEGER NOT NULL, writer_id INTEGER, body VARCHAR(50))",
		"CREATE TABLE summaries (id " + pk + ", post_id INTEGER NOT NULL, body VARCHAR(50))",
		"CREATE TABLE mentors (id " + pk + ", writer_id INTEGER NOT NULL, name VARCHAR(50))",
		"CREATE TABLE badges (id " + pk + ", name VARCHAR(50))",
		"CREATE TABLE badges_mentors (id " + pk + ", mentor_id INTEGER NOT NULL, badge_id INTEGER NOT NULL)",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	ts := soTables{
		posts:    orm.NewTable[SoPost](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: name}),
		writers:  orm.NewTable[SoWriter](orm.TableConfig{Alias: "Writers", Table: "writers", Connection: name}),
		sections: orm.NewTable[SoSection](orm.TableConfig{Alias: "Sections", Table: "sections", Connection: name}),
		notes:    orm.NewTable[SoNote](orm.TableConfig{Alias: "Notes", Table: "notes", Connection: name}),
		sums:     orm.NewTable[SoSummary](orm.TableConfig{Alias: "Summaries", Table: "summaries", Connection: name}),
		mentors:  orm.NewTable[SoMentor](orm.TableConfig{Alias: "Mentors", Table: "mentors", Connection: name}),
		badges:   orm.NewTable[SoBadge](orm.TableConfig{Alias: "Badges", Table: "badges", Connection: name}),
		conn:     conn,
	}
	orm.AddBelongsTo(ts.posts, "Writers", ts.writers, orm.BelongsToConfig{})
	orm.AddBelongsTo(ts.posts, "Sections", ts.sections, orm.BelongsToConfig{})
	orm.AddHasMany(ts.posts, "Notes", ts.notes, orm.HasManyConfig{ForeignKey: []string{"post_id"}})
	orm.AddHasOne(ts.posts, "Summaries", ts.sums, orm.HasOneConfig{Property: "summary", ForeignKey: []string{"post_id"}})
	orm.AddHasOne(ts.writers, "Mentors", ts.mentors, orm.HasOneConfig{ForeignKey: []string{"writer_id"}})
	orm.AddBelongsTo(ts.notes, "Writers", ts.writers, orm.BelongsToConfig{})
	orm.AddBelongsToMany(ts.mentors, "Badges", ts.badges, orm.BelongsToManyConfig{ForeignKey: "mentor_id", TargetForeignKey: "badge_id"})
	return ts
}

// count returns the number of rows of table.
func (ts soTables) count(t *testing.T, table string) int {
	t.Helper()
	ctx := context.Background()
	rows, err := ts.conn.SelectQuery().Select("id").From(table).Execute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	values, err := rows.FetchAllNum()
	if err != nil {
		t.Fatal(err)
	}
	return len(values)
}

// counts checks the number of rows of each table.
func (ts soTables) counts(t *testing.T, want map[string]int) {
	t.Helper()
	for table, n := range want {
		if got := ts.count(t, table); got != n {
			t.Errorf("%s: %d rows, want %d", table, got, n)
		}
	}
}

// soPost returns a new post whose every association property holds a new
// entity, each with its own associations filled too, all dirty as
// Entity::set would leave them.
func soPost() *SoPost {
	p := &SoPost{
		Title:   "first",
		Writer:  soWriter([]SoBadge{{Name: "gold"}}),
		Section: &SoSection{Name: "news"},
		Notes:   []SoNote{{Body: "a", Writer: &SoWriter{Name: "note writer"}}, {Body: "b"}},
		Summary: &SoSummary{Body: "short"},
	}
	for _, prop := range []string{"writer", "section", "notes", "summary"} {
		p.SetDirty(prop, true)
	}
	p.Notes[0].SetDirty("writer", true)
	return p
}

// soWriter returns a new writer whose mentor holds badges, the
// properties dirty.
func soWriter(badges []SoBadge) *SoWriter {
	w := &SoWriter{Name: "juan", Mentor: &SoMentor{Name: "marc", Badges: badges}}
	w.SetDirty("mentor", true)
	w.Mentor.SetDirty("badges", true)
	return w
}

// Ports: ORM/AssociationCollectionTest::testSaveParents, ORM/AssociationCollectionTest::testSaveParentsFiltered
// Save saves only the associations its 'associated' option names: a
// belongsTo it names is saved before the post (whose foreign key it sets)
// and a child after it, with the options given for it (a dotted path
// limits the writer's own associations to the mentor); a belongsTo it
// does not name is not saved, although its property is dirty.
func TestSaveAssociatedParents(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		ts := soSetup(t, kind, dsn)

		post := soPost()
		saved, err := ts.posts.Save(ctx, post, orm.SaveAssociated("Writers", "Notes"))
		if err != nil || !saved {
			t.Fatalf("Save = %v, %v", saved, err)
		}
		// Writers alone saves the writer with all of its own associations,
		// as 'associated' => ['Writers'] does; Notes saves the notes with
		// theirs (the first note's writer).
		ts.counts(t, map[string]int{"posts": 1, "writers": 2, "mentors": 1, "badges": 1, "badges_mentors": 1, "sections": 0, "notes": 2, "summaries": 0})
		if post.WriterID == nil || *post.WriterID != post.Writer.ID || post.Writer.ID == 0 {
			t.Errorf("writer_id = %v, writer id %d", post.WriterID, post.Writer.ID)
		}
		if post.Notes[0].SoPostID != post.ID || post.Notes[1].SoPostID != post.ID {
			t.Errorf("notes' post_id = %d, %d, want %d", post.Notes[0].SoPostID, post.Notes[1].SoPostID, post.ID)
		}
		if post.SectionID != nil || post.Section.ID != 0 || post.Summary.ID != 0 {
			t.Errorf("unnamed associations saved: section_id %v, section %d, summary %d", post.SectionID, post.Section.ID, post.Summary.ID)
		}
		row, err := ts.posts.Get(ctx, post.ID)
		if err != nil || row.WriterID == nil || *row.WriterID != post.Writer.ID {
			t.Errorf("stored writer_id = %v (%v), want %d", row, err, post.Writer.ID)
		}

		// testSaveParentsFiltered: the writer is saved with the
		// associations named below it, the section not at all.
		post = soPost()
		post.Writer.Mentor.Badges = nil
		saved, err = ts.posts.Save(ctx, post, orm.SaveAssociated("Writers.Mentors"))
		if err != nil || !saved {
			t.Fatalf("Save = %v, %v", saved, err)
		}
		ts.counts(t, map[string]int{"posts": 2, "writers": 3, "mentors": 2, "sections": 0, "notes": 2, "summaries": 0})
		if post.Writer.Mentor.SoWriterID != post.Writer.ID || post.Section.ID != 0 {
			t.Errorf("mentor's writer_id %d (writer %d), section %d", post.Writer.Mentor.SoWriterID, post.Writer.ID, post.Section.ID)
		}

		// The writer's own options name no association: its mentor stays
		// unsaved.
		post = soPost()
		saved, err = ts.posts.Save(ctx, post, orm.SaveAssociatedWith("Writers", orm.SaveAssociated()))
		if err != nil || !saved {
			t.Fatalf("Save = %v, %v", saved, err)
		}
		ts.counts(t, map[string]int{"posts": 3, "writers": 4, "mentors": 2})
	})
}

// Ports: ORM/AssociationCollectionTest::testSaveChildrenFiltered
// A child association named with options of its own is saved with them
// (the notes without their writers), and a child association not named
// (the summary) is not saved.
func TestSaveAssociatedChildren(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		ts := soSetup(t, kind, dsn)

		post := soPost()
		saved, err := ts.posts.Save(ctx, post, orm.SaveAssociatedWith("Notes", orm.SaveAssociated()))
		if err != nil || !saved {
			t.Fatalf("Save = %v, %v", saved, err)
		}
		ts.counts(t, map[string]int{"posts": 1, "notes": 2, "writers": 0, "summaries": 0, "sections": 0})
		if post.Notes[0].ID == 0 || post.Notes[0].Writer.ID != 0 || post.Notes[0].WriterID != nil || post.Summary.ID != 0 {
			t.Errorf("note %d with writer %d (writer_id %v), summary %d", post.Notes[0].ID, post.Notes[0].Writer.ID, post.Notes[0].WriterID, post.Summary.ID)
		}
	})
}

// Ports: ORM/AssociationCollectionTest::testErrorOnUnknownAlias
// Naming an association the table does not have is an error with
// CakePHP's message, whatever the entity holds, and the save is rolled
// back: no row is written and the post stays new.
func TestSaveAssociatedUnknown(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		ts := soSetup(t, kind, dsn)

		post := soPost()
		saved, err := ts.posts.Save(ctx, post, orm.SaveAssociated("Writers", "Profiles"))
		if saved || !errors.Is(err, orm.ErrUnknownAssociation) || !strings.Contains(err.Error(), "Cannot save `Profiles`, it is not associated to `Posts`.") {
			t.Fatalf("Save = %v, %v", saved, err)
		}
		ts.counts(t, map[string]int{"posts": 0, "writers": 0})
		if post.ID != 0 || post.Writer.ID != 0 {
			t.Errorf("post %d, writer %d kept keys of rolled-back rows", post.ID, post.Writer.ID)
		}
	})
}

// Ports: ORM/TableTest::testSaveDeepAssociationOptions
// Options reach every depth: the writer is saved with all of its
// associations but the mentor, named by a dotted path with options of its
// own, saves none of its badges. With no association to save, Save looks
// at the post's own errors only: an invalid writer it does not save does
// not stop it.
func TestSaveDeepAssociationOptions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		ts := soSetup(t, kind, dsn)

		post := soPost()
		post.Notes, post.Section, post.Summary = nil, nil, nil
		saved, err := ts.posts.Save(ctx, post,
			orm.SaveAssociated("Writers"),
			orm.SaveAssociatedWith("Writers.Mentors", orm.SaveAssociated()))
		if err != nil || !saved {
			t.Fatalf("Save = %v, %v", saved, err)
		}
		ts.counts(t, map[string]int{"posts": 1, "writers": 1, "mentors": 1, "badges": 0, "badges_mentors": 0})
		if post.Writer.Mentor.ID == 0 || post.Writer.Mentor.Badges[0].ID != 0 {
			t.Errorf("mentor %d, badge %d", post.Writer.Mentor.ID, post.Writer.Mentor.Badges[0].ID)
		}

		post = soPost()
		post.Writer.SetFieldErrors("name", validation.FieldErrors{{Rule: "custom", Message: "bad"}}, true)
		if saved, err := ts.posts.Save(ctx, post); err != nil || saved {
			t.Fatalf("a post holding an invalid writer saved: %v, %v", saved, err)
		}
		saved, err = ts.posts.Save(ctx, post, orm.SaveAssociated())
		if err != nil || !saved {
			t.Fatalf("Save without associations = %v, %v", saved, err)
		}
		ts.counts(t, map[string]int{"posts": 2, "writers": 1, "sections": 0, "notes": 0})
		post = soPost()
		post.SetFieldErrors("title", validation.FieldErrors{{Rule: "custom", Message: "bad"}}, true)
		if saved, err := ts.posts.Save(ctx, post, orm.SaveAssociated()); err != nil || saved {
			t.Fatalf("an invalid post saved: %v, %v", saved, err)
		}
	})
}

// A belongsToMany may name its junction property among its targets'
// associations without an unknown-association error: the entry is the
// junction rows' options, not the targets'.
func TestSaveAssociatedJunctionProperty(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		ts := soSetup(t, kind, dsn)

		writer := soWriter([]SoBadge{{Name: "gold"}, {Name: "silver"}})
		saved, err := ts.writers.Save(ctx, writer, orm.SaveAssociated("Mentors.Badges._joinData"))
		if err != nil || !saved {
			t.Fatalf("Save = %v, %v", saved, err)
		}
		ts.counts(t, map[string]int{"writers": 1, "mentors": 1, "badges": 2, "badges_mentors": 2})
	})
}
