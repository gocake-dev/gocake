package associationtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Association/BelongsToManyTest::testCascadeDeleteWithCallbacks, ORM/Association/BelongsToManyTest::testCascadeDeleteCallbacksRuleFailure, ORM/TableTest::testDeleteBelongsToManyDependentFailure
// With CascadeCallbacks a deleted source's junction rows are deleted one
// by one through the junction table, so its Model.beforeDelete runs for
// each and its delete rules can refuse: then the source's Delete returns
// false and every link (and the source) stays.
func TestBelongsToManyCascadeDeleteCallbacks(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		name := conn.ConfigName()
		links := orm.NewTable[ormtest.LkLink](orm.TableConfig{Alias: "PostsTags", Table: "posts_tags", Connection: name, PrimaryKey: []string{"post_id", "tag_id"}})
		posts := orm.NewTable[ormtest.LkPost](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: name})
		tags := orm.NewTable[ormtest.LkTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: name})
		orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links, CascadeCallbacks: true})
		linked := func(id int) int {
			t.Helper()
			n, err := links.Find().Where(map[string]any{"post_id": id}).Count(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		contained := func(id int) *ormtest.LkPost {
			t.Helper()
			p, err := posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": id}).FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}

		refuse := true
		links.OnBuildRules(func(_ context.Context, _ *event.Event, rules *orm.RulesChecker[ormtest.LkLink]) error {
			rules.AddDelete(orm.RuleInvoker[ormtest.LkLink]{Name: "refuse", Rule: func(context.Context, *ormtest.LkLink) (bool, error) { return !refuse, nil }})
			return nil
		})
		counter := 0
		links.OnBeforeDelete(func(context.Context, *event.Event, *ormtest.LkLink) error {
			counter++
			return nil
		})

		post := contained(2)
		if len(post.Tags) != 2 {
			t.Fatalf("post 2 has %d tags, want 2", len(post.Tags))
		}
		if ok, err := posts.Delete(ctx, post); err != nil || ok {
			t.Fatalf("Delete with a refusing junction rule = %v, %v", ok, err)
		}
		if post = contained(2); len(post.Tags) != 2 {
			t.Errorf("post 2 has %d tags after a refused delete, want 2", len(post.Tags))
		}
		if n := linked(2); n != 2 {
			t.Errorf("%d links of post 2 after a refused delete, want 2", n)
		}

		refuse = false
		counter = 0
		if n := linked(1); n != 2 {
			t.Fatalf("%d links of post 1, want 2", n)
		}
		if ok, err := posts.Delete(ctx, &ormtest.LkPost{ID: 1}); err != nil || !ok {
			t.Fatalf("Delete = %v, %v", ok, err)
		}
		if n := linked(1); n != 0 {
			t.Errorf("%d links of post 1 after the delete, want 0", n)
		}
		if counter != 2 {
			t.Errorf("the junction's beforeDelete ran %d times, want 2", counter)
		}
		if n := linked(2); n != 2 {
			t.Errorf("%d links of post 2, want 2: only the deleted post's go", n)
		}
	})
}

// CascadeCallbacks deletes through the junction table, so a belongsToMany
// without Through has nothing to call and is a set-up mistake.
func TestBelongsToManyCascadeCallbacksNeedThrough(t *testing.T) {
	posts := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts"})
	tags := orm.NewTable[ormtest.Tag](orm.TableConfig{Alias: "Tags"})
	defer func() {
		if r := recover(); r != "orm: the belongsToMany association Tags of Posts has CascadeCallbacks without Through" {
			t.Errorf("panic = %v", r)
		}
	}()
	orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id", CascadeCallbacks: true})
}

// Ports: ORM/TableTest::testDeleteDependent, ORM/TableTest::testDeleteNoDependentNoCascade, ORM/TableTest::testDeleteDependentHasMany
// Deleting a row deletes the hasMany rows that depend on it, and only
// those of a dependent association; with cascading callbacks the target's
// delete rules decide, and one refusal keeps the source and its rows.
func TestTableDeleteDependentHasMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, tales, name := ormtest.SeedTales(t, kind, dsn)
		authors := func(config orm.HasManyConfig) *orm.Table[ormtest.Penman] {
			table := orm.NewTable[ormtest.Penman](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: name})
			orm.AddHasMany(table, "Tales", tales, config)
			return table
		}
		written := func(id int) int {
			t.Helper()
			n, err := tales.Find().Where(map[string]any{"author_id": id}).Count(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		del := func(table *orm.Table[ormtest.Penman], id int) bool {
			t.Helper()
			author, err := table.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			ok, err := table.Delete(ctx, author)
			if err != nil {
				t.Fatal(err)
			}
			return ok
		}

		// Not dependent: the author goes, the tales stay.
		if !del(authors(orm.HasManyConfig{}), 1) {
			t.Fatal("delete of author 1 refused")
		}
		if n := written(1); n != 2 {
			t.Errorf("%d tales of author 1 without dependent, want 2", n)
		}
		conn := mustConn(t, name)
		if _, err := conn.Execute(ctx, "INSERT INTO authors (id, name) VALUES (1, 'mariano')"); err != nil {
			t.Fatal(err)
		}

		// Dependent: the tales go with the author.
		if !del(authors(orm.HasManyConfig{Dependent: true}), 1) {
			t.Fatal("dependent delete of author 1 refused")
		}
		if n := written(1); n != 0 {
			t.Errorf("%d tales of author 1 after a dependent delete, want 0", n)
		}

		// Cascading callbacks: the tales' rule refuses author 3's.
		tales.Rules().AddDelete(orm.RuleInvoker[ormtest.Tale]{Name: "not larry", Rule: func(_ context.Context, e *ormtest.Tale) (bool, error) {
			return e.AuthorID == nil || *e.AuthorID != 3, nil
		}})
		if del(authors(orm.HasManyConfig{Dependent: true, CascadeCallbacks: true}), 3) {
			t.Error("the delete of author 3 was not refused")
		}
		if n := written(3); n != 1 {
			t.Errorf("%d tales of author 3 after a refused delete, want 1", n)
		}
		// Without callbacks the rule is not asked; author 2 has no tales.
		if !del(authors(orm.HasManyConfig{Dependent: true}), 2) {
			t.Error("delete of author 2 without callbacks refused")
		}
	})
}

// mustConn returns the connection configured as name.
func mustConn(t *testing.T, name string) *database.Connection {
	t.Helper()
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	return c.(*database.Connection)
}

// CdSection is a section whose members are linked through
// sections_members, CakePHP's Sections fixture.
type CdSection struct {
	orm.Entity
	ID              int
	Title           string
	Members         []CdMember
	SectionsMembers []CdSectionMember
}

// CdMember counts the sections it is in.
type CdMember struct {
	orm.Entity
	ID           int
	SectionCount int
}

// CdSectionMember is a row of sections_members.
type CdSectionMember struct {
	orm.Entity
	ID        int
	SectionID int
	MemberID  int
	Member    *CdMember
}

// Ports: ORM/TableTest::testDeleteAssociationsCascadingCallbacksOrder
// The associations that cascade with callbacks go first: the junction
// rows are deleted one by one through the hasMany, whose CounterCache
// recounts the member, before the belongsToMany's single DELETE could
// remove them unseen.
func TestDeleteCascadingCallbacksFirst(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "title VARCHAR(50)", "sections")
		conn := mustConn(t, name)
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		for _, stmt := range []string{
			"CREATE TABLE members (id " + pk + ", section_count INTEGER NOT NULL DEFAULT 0)",
			"CREATE TABLE sections_members (id " + pk + ", section_id INTEGER NOT NULL, member_id INTEGER NOT NULL)",
			"INSERT INTO sections (title) VALUES ('one'), ('two')",
			"INSERT INTO members (section_count) VALUES (2)",
			"INSERT INTO sections_members (section_id, member_id) VALUES (1, 1), (2, 1)",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		sections := orm.NewTable[CdSection](orm.TableConfig{Alias: "Sections", Connection: name})
		members := orm.NewTable[CdMember](orm.TableConfig{Alias: "Members", Connection: name})
		sectionsMembers := orm.NewTable[CdSectionMember](orm.TableConfig{Alias: "SectionsMembers", Connection: name})
		orm.AddBelongsToMany(sections, "Members", members, orm.BelongsToManyConfig{JoinTable: "sections_members", ForeignKey: "section_id", TargetForeignKey: "member_id"})
		orm.AddHasMany(sections, "SectionsMembers", sectionsMembers, orm.HasManyConfig{Dependent: true, CascadeCallbacks: true})
		orm.AddBelongsTo(sectionsMembers, "Members", members, orm.BelongsToConfig{})
		sectionsMembers.AddBehavior("CounterCache", &orm.CounterCacheBehavior{Counters: map[string][]orm.Counter{"Members": {{Field: "section_count"}}}})

		section, err := sections.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := sections.Delete(ctx, section); err != nil || !ok {
			t.Fatalf("Delete = %v, %v", ok, err)
		}
		member, err := members.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if member.SectionCount != 1 {
			t.Errorf("section_count = %d, want 1", member.SectionCount)
		}
	})
}
