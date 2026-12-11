package entities

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// seedStages makes the stages and slots tables on a connection named
// for kind and returns its name; slot 4 has no stage.
func seedStages(t *testing.T, kind, dsn string) string {
	t.Helper()
	name := "entities_stages_" + kind
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig(name, config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"CREATE TABLE stages (id INTEGER PRIMARY KEY, name VARCHAR(50))",
		"CREATE TABLE slots (id INTEGER PRIMARY KEY, stage_id INTEGER NULL, act VARCHAR(50))",
		"INSERT INTO stages VALUES (1, 'Main'), (2, 'Forest')",
		"INSERT INTO slots VALUES (1, 1, 'Brass'), (2, 2, 'Strings'), (3, 1, 'Drums'), (4, NULL, 'Busker')",
	} {
		if _, err := c.(*database.Connection).Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return name
}

// TestRunningOrder orders slots by their joined stage's name on every
// database; the slot without a stage has Stage nil and sorts where the
// database puts NULL.
func TestRunningOrder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := seedStages(t, kind, dsn)
		order, err := RunningOrder(ctx, NewSlotsTable(name))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range order {
			stage := "-"
			if s.Stage != nil {
				stage = s.Stage.Name
			}
			got = append(got, stage+":"+s.Act)
		}
		// NULL sorts first on SQLite and MySQL, last on PostgreSQL.
		want := map[string][]string{
			"postgres": {"Forest:Strings", "Main:Brass", "Main:Drums", "-:Busker"},
		}[kind]
		if want == nil {
			want = []string{"-:Busker", "Forest:Strings", "Main:Brass", "Main:Drums"}
		}
		if len(got) != len(want) {
			t.Fatalf("running order = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("running order = %v, want %v", got, want)
				break
			}
		}
	})
}

// TestSlotsOnStage keeps only the slots on the named stage, with the
// stage's name read, on every database.
func TestSlotsOnStage(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := seedStages(t, kind, dsn)
		slots, err := SlotsOnStage(context.Background(), NewSlotsTable(name), "Main")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range slots {
			if s.Stage == nil {
				t.Fatalf("slot %s has no stage", s.Act)
			}
			got = append(got, s.Stage.Name+":"+s.Act)
		}
		if want := []string{"Main:Brass", "Main:Drums"}; !slices.Equal(got, want) {
			t.Errorf("slots on Main = %v, want %v", got, want)
		}
	})
}

// TestSlotsMarkedForStage gives the Forest stage to its slot only, and
// finds the stage by name through the finder, on every database.
func TestSlotsMarkedForStage(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := seedStages(t, kind, dsn)
		ctx := context.Background()
		slots, err := SlotsMarkedForStage(ctx, NewSlotsTable(name), "Forest")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range slots {
			stage := "-"
			if s.Stage != nil {
				stage = s.Stage.Name
			}
			got = append(got, s.Act+":"+stage)
		}
		if want := []string{"Brass:-", "Busker:-", "Drums:-", "Strings:Forest"}; !slices.Equal(got, want) {
			t.Errorf("slots = %v, want %v", got, want)
		}
		main, err := NewStagesTable(name).Find().Find("named", "Main").First(ctx)
		if err != nil || main == nil || main.ID != 1 {
			t.Errorf("named Main: %+v, %v", main, err)
		}
		if _, err := NewStagesTable(name).Find().Find("named").All(ctx); err == nil {
			t.Error("named without a name is no error")
		}
	})
}

// TestFirstStages reads a page of stages with their slots by the
// subquery strategy on every database: only the stages on the page get
// slots, each its own, sorted by act.
func TestFirstStages(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := seedStages(t, kind, dsn)
		stages, err := FirstStages(ctx, NewLineupTable(name), 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(stages) != 1 || stages[0].Name != "Forest" {
			t.Fatalf("stages = %+v, want Forest", stages)
		}
		var acts []string
		for _, s := range stages[0].Slots {
			acts = append(acts, s.Act)
		}
		if !slices.Equal(acts, []string{"Strings"}) {
			t.Errorf("Forest acts = %v, want Strings", acts)
		}
		all, err := FirstStages(ctx, NewLineupTable(name), 2)
		if err != nil {
			t.Fatal(err)
		}
		acts = nil
		for _, s := range all[1].Slots {
			acts = append(acts, s.Act)
		}
		if !slices.Equal(acts, []string{"Brass", "Drums"}) {
			t.Errorf("Main acts = %v, want Brass, Drums", acts)
		}
	})
}

// TestSignedRunningOrder checks on every database that the formatter
// signposts each joined stage, and leaves the slot without one alone.
func TestSignedRunningOrder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := seedStages(t, kind, dsn)
		order, err := SignedRunningOrder(context.Background(), NewSlotsTable(name))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range order {
			sign := "-"
			if s.Stage != nil {
				sign = s.Stage.Sign
			}
			got = append(got, s.Act+" "+sign)
		}
		want := []string{"Brass -> MAIN", "Busker -", "Drums -> MAIN", "Strings -> FOREST"}
		if !slices.Equal(got, want) {
			t.Errorf("signed running order = %v, want %v", got, want)
		}
	})
}

// TestActsPerStage checks on every database that the map reducer counts
// the acts of each stage and leaves out the slot without one.
func TestActsPerStage(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := seedStages(t, kind, dsn)
		got, err := ActsPerStage(context.Background(), NewSlotsTable(name))
		if err != nil {
			t.Fatal(err)
		}
		if want := map[string]int{"Main": 2, "Forest": 1}; !maps.Equal(got, want) {
			t.Errorf("acts per stage = %v, want %v", got, want)
		}
	})
}

// TestCachedStages checks on every database that the second read comes
// from the cache: a stage renamed in between is still read by its old
// name until the cache entry goes.
func TestCachedStages(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := seedStages(t, kind, dsn)
		engine := cache.NewArrayEngine(0)
		if err := cache.SetConfig("stages", engine); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cache.Drop("stages") })
		ctx := context.Background()
		stages := NewStagesTable(name)
		first, err := CachedStages(ctx, stages)
		if err != nil {
			t.Fatal(err)
		}
		c, _ := datasource.Get(name)
		if _, err := c.(*database.Connection).Execute(ctx, "UPDATE stages SET name = 'Lake' WHERE id = 2"); err != nil {
			t.Fatal(err)
		}
		again, err := CachedStages(ctx, stages)
		if err != nil {
			t.Fatal(err)
		}
		names := func(list []Stage) []string {
			out := []string{}
			for _, s := range list {
				out = append(out, s.Name)
			}
			return out
		}
		if want := []string{"Forest", "Main"}; !slices.Equal(names(first), want) || !slices.Equal(names(again), want) {
			t.Errorf("stages %v then %v, want %v both times", names(first), names(again), want)
		}
		if err := engine.Delete(ctx, "all_stages"); err != nil {
			t.Fatal(err)
		}
		fresh, err := CachedStages(ctx, stages)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"Lake", "Main"}; !slices.Equal(names(fresh), want) {
			t.Errorf("after the cache entry went: %v, want %v", names(fresh), want)
		}
	})
}

// TestStagesPage checks on every database that the page is taken by the
// limit given beside it: the second page of one stage is the second
// stage by name.
func TestStagesPage(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := seedStages(t, kind, dsn)
		page, err := StagesPage(context.Background(), NewStagesTable(name), 2, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) != 1 || page[0].Name != "Main" {
			t.Errorf("page 2 = %+v; want the Main stage alone", page)
		}
	})
}

// TestStageIfNamed checks on every database that Get goes through the
// finder: stage 1 comes with its slots under its own name and is not
// found under another.
func TestStageIfNamed(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := seedStages(t, kind, dsn)
		ctx := context.Background()
		stage, err := StageIfNamed(ctx, NewLineupTable(name), 1, "Main")
		if err != nil {
			t.Fatal(err)
		}
		if stage.Name != "Main" || len(stage.Slots) != 2 {
			t.Errorf("stage 1 = %+v; want Main with 2 slots", stage)
		}
		var notFound *datasource.RecordNotFoundError
		if _, err := StageIfNamed(ctx, NewLineupTable(name), 1, "Forest"); !errors.As(err, &notFound) {
			t.Errorf("stage 1 named Forest: err = %v; want RecordNotFoundError", err)
		}
	})
}

// TestActOptions groups the scheduled acts by stage name in the order
// the groups first appear.
func TestActOptions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		groups, err := ActOptions(context.Background(), NewSlotsTable(seedStages(t, kind, dsn)))
		if err != nil {
			t.Fatal(err)
		}
		got := map[any][]string{}
		var order []any
		for _, g := range groups {
			order = append(order, g.Key)
			for _, e := range g.Entries {
				got[g.Key] = append(got[g.Key], e.Value.(string))
			}
		}
		want := map[any][]string{"Main": {"Brass", "Drums"}, "Forest": {"Strings"}}
		if !slices.Equal(order, []any{"Main", "Forest"}) || !maps.EqualFunc(got, want, slices.Equal) {
			t.Errorf("groups %v = %v; want [Main Forest] %v", order, got, want)
		}
	})
}

// TestActsOnStageOrNamed finds the Forest stage's slot and the busker by
// a dynamic finder, on every database.
func TestActsOnStageOrNamed(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := seedStages(t, kind, dsn)
		slots, err := ActsOnStageOrNamed(context.Background(), NewSlotsTable(name), 2, "Busker")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range slots {
			got = append(got, s.Act)
		}
		if want := []string{"Strings", "Busker"}; !slices.Equal(got, want) {
			t.Errorf("acts = %v, want %v", got, want)
		}
	})
}

// TestAssociationsByProperty lists the slots table's one association by
// its property; names are exact, so "stages" is none of them. No
// database is read.
func TestAssociationsByProperty(t *testing.T) {
	slots := NewSlotsTable("unused")
	if got := AssociationsByProperty(slots); !maps.Equal(got, map[string]string{"stage": "Stages"}) {
		t.Errorf("AssociationsByProperty = %v", got)
	}
	if slots.Associations().Has("stages") || !slots.Associations().Has("Stages") {
		t.Error("association names are not compared exactly")
	}
}

// TestSaveSlotOnly saves a new slot holding a new, dirty stage on every
// database: the stage is not inserted and the slot keeps no stage_id.
func TestSaveSlotOnly(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := seedStages(t, kind, dsn)
		slots := NewSlotsTable(name)
		slot := &Slot{ID: 5, Act: "Choir", Stage: &Stage{ID: 3, Name: "Tent"}}
		slot.SetDirty("stage", true)
		if saved, err := SaveSlotOnly(ctx, slots, slot); err != nil || !saved {
			t.Fatalf("SaveSlotOnly = %v, %v", saved, err)
		}
		stored, err := slots.Get(ctx, 5)
		if err != nil || stored.Act != "Choir" || stored.StageID != nil {
			t.Fatalf("stored slot = %+v, %v", stored, err)
		}
		if n, err := NewStagesTable(name).Find().Count(ctx); err != nil || n != 2 {
			t.Errorf("stages = %d, %v; want the 2 seeded", n, err)
		}
	})
}
