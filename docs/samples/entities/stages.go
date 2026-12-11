package entities

import (
	"context"
	"errors"
	"strings"

	"github.com/gocake-dev/gocake/collection"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// Stage is a stage of a festival site.
type Stage struct {
	orm.Entity
	ID    int
	Name  string
	Slots []Slot
	// Sign is what the signpost to the stage reads; no column holds it.
	Sign string `orm:"sign,virtual"`
}

// Slot is a set played on a stage; it belongs to its stage.
type Slot struct {
	orm.Entity
	ID      int
	StageID *int
	Act     string
	Stage   *Stage
}

// NewSlotsTable builds the slots table with its stage association.
func NewSlotsTable(connection string) *orm.Table[Slot] {
	slots := orm.NewTable[Slot](orm.TableConfig{Alias: "Slots", Connection: connection})
	orm.AddBelongsTo(slots, "Stages", NewStagesTable(connection), orm.BelongsToConfig{})
	return slots
}

// NewStagesTable builds the stages table with its "named" finder, which
// keeps the stage whose name is its argument.
func NewStagesTable(connection string) *orm.Table[Stage] {
	stages := orm.NewTable[Stage](orm.TableConfig{Alias: "Stages", Connection: connection})
	stages.AddFinder("named", func(q *orm.Query[Stage], args ...any) (*orm.Query[Stage], error) {
		if len(args) != 1 {
			return nil, errors.New("named: give the stage's name")
		}
		return q.Where(map[string]any{stages.AliasField("name"): args[0]}), nil
	})
	return stages
}

// NewLineupTable builds the stages table with their slots, a hasMany
// read by the subquery strategy and sorted by act.
func NewLineupTable(connection string) *orm.Table[Stage] {
	stages := NewStagesTable(connection)
	slots := orm.NewTable[Slot](orm.TableConfig{Alias: "Slots", Connection: connection})
	orm.AddHasMany(stages, "Slots", slots, orm.HasManyConfig{
		Strategy: orm.StrategySubquery,
		Sort:     "Slots.act",
	})
	return stages
}

// FirstStages lists the first n stages by name, each with its slots:
// the query reading the slots joins this one (limit and order included)
// as a subquery, instead of listing the stages' keys.
func FirstStages(ctx context.Context, stages *orm.Table[Stage], n int) ([]Stage, error) {
	return stages.Find().
		Contain("Slots").
		OrderByAsc("Stages.name").
		Limit(n).
		All(ctx)
}

// RunningOrder lists the slots by stage name, then by act, each with
// its stage: the stage is joined into the same query, so the order can
// use its columns. A slot without a stage comes with Stage nil.
func RunningOrder(ctx context.Context, slots *orm.Table[Slot]) ([]Slot, error) {
	return slots.Find().
		Contain("Stages").
		OrderByAsc("Stages.name").
		OrderByAsc("Slots.act").
		All(ctx)
}

// SlotsOnStage lists the slots on the stage named stage, by act, each
// with its stage's name: the INNER join's conditions drop the slots on
// other stages, and only the stage's name (and key) is read.
func SlotsOnStage(ctx context.Context, slots *orm.Table[Slot], stage string) ([]Slot, error) {
	return slots.Find().
		ContainWithOptions("Stages", orm.ContainOptions{
			JoinType:   database.JoinInner,
			Conditions: map[string]any{"Stages.name": stage},
			Fields:     []string{"name"},
		}).
		OrderByAsc("Slots.act").
		All(ctx)
}

// SlotsMarkedForStage lists every slot by act; only those on the stage
// named stage come with their Stage, which the stages' "named" finder
// picks for the join.
func SlotsMarkedForStage(ctx context.Context, slots *orm.Table[Slot], stage string) ([]Slot, error) {
	return slots.Find().
		ContainWithOptions("Stages", orm.ContainOptions{Finder: "named", FinderArgs: []any{stage}}).
		OrderByAsc("Slots.act").
		All(ctx)
}

// signStages fills each stage's Sign from its name.
func signStages(stages []Stage, _ orm.AnyQuery) []Stage {
	for i := range stages {
		stages[i].Sign = "-> " + strings.ToUpper(stages[i].Name)
	}
	return stages
}

// SignedRunningOrder is RunningOrder with each slot's stage signposted:
// the formatter given to the stages' query in the contain's builder runs
// on the stages the join read, before the slots are returned.
func SignedRunningOrder(ctx context.Context, slots *orm.Table[Slot]) ([]Slot, error) {
	return slots.Find().
		ContainWith("Stages", func(q orm.AnyQuery) orm.AnyQuery {
			stages, _ := orm.QueryOf[Stage](q)
			return stages.FormatResults(signStages, orm.FormatAppend).Any()
		}).
		OrderByAsc("Slots.act").
		All(ctx)
}

// ActsPerStage counts the acts on each stage, by stage name: the mapper
// puts each slot's act in its stage's bucket (a slot without a stage in
// none), and the reducer emits a bucket's size under its name.
func ActsPerStage(ctx context.Context, slots *orm.Table[Slot]) (map[string]int, error) {
	counts := orm.MapReduce(slots.Find().Contain("Stages"),
		func(slot Slot, _ int, e *collection.Emitter[string, string, int]) {
			if slot.Stage != nil {
				e.EmitIntermediate(slot.Act, slot.Stage.Name)
			}
		},
		func(acts collection.Collection[any, string], stage string, e *collection.Emitter[string, string, int]) {
			e.EmitKey(acts.Count(), stage)
		})
	result, err := counts.All(ctx)
	if err != nil {
		return nil, err
	}
	perStage := map[string]int{}
	for stage, n := range result.All() {
		perStage[stage.(string)] = n
	}
	return perStage, nil
}

// CachedStages reads the stages through the cache configured as
// "stages": the first call stores the stages under "all_stages", the
// following ones read them from there without a query.
func CachedStages(ctx context.Context, stages *orm.Table[Stage]) ([]Stage, error) {
	return stages.Find().
		OrderByAsc("Stages.name").
		Cache(&datasource.QueryCacher{Key: "all_stages", Config: "stages"}).
		All(ctx)
}

// StagesPage reads page page of the stages by name, limit to a page,
// with the clauses given at once as a listing would hand them over.
func StagesPage(ctx context.Context, stages *orm.Table[Stage], page, limit int) ([]Stage, error) {
	return stages.Find().ApplyOptions(orm.FindOptions{
		Order: "Stages.name",
		Limit: &limit,
		Page:  &page,
	}).All(ctx)
}

// StageIfNamed reads the stage with the key id through the "named"
// finder, so it is found only when its name is name, together with its
// slots.
func StageIfNamed(ctx context.Context, stages *orm.Table[Stage], id int, name string) (*Stage, error) {
	return stages.Get(ctx, id, orm.GetOptions{
		Finder:  "named",
		Args:    []any{name},
		Options: orm.FindOptions{Contain: []string{"Slots"}},
	})
}

// ActOptions lists the scheduled acts for a select box, by slot id,
// grouped by the name of their stage: each slot's act read as its value,
// its stage's name through the association property.
func ActOptions(ctx context.Context, slots *orm.Table[Slot]) ([]orm.ListGroup, error) {
	return slots.Find().
		Contain("Stages").
		Where(map[string]any{"Slots.stage_id IS NOT": nil}).
		OrderByAsc("Slots.act").
		GroupedList(ctx, orm.ListOptions{
			ValueField: []string{"act"},
			GroupField: []string{"stage.name"},
		})
}

// ActsOnStageOrNamed lists the slots on the stage with the key stageID,
// together with any slot whose act is act, by id: a dynamic finder reads
// its conditions from its name, one value per field, joined by OR.
func ActsOnStageOrNamed(ctx context.Context, slots *orm.Table[Slot], stageID int, act string) ([]Slot, error) {
	return slots.FindBy("findByStageIdOrAct", stageID, act).OrderByAsc("Slots.id").All(ctx)
}

// AssociationsByProperty maps the entity property of each of the table's
// associations to the association's name ("stage" to "Stages"): what a
// generic page (an export, a form) needs to tell associated data apart
// from columns.
func AssociationsByProperty[E any](table *orm.Table[E]) map[string]string {
	out := map[string]string{}
	for name, a := range table.Associations().All() {
		out[a.Property()] = name
	}
	return out
}

// SaveSlotOnly saves the slot's own columns and none of its
// associations, even when the stage it holds was changed: a form editing
// one slot cannot create or rename a stage through it.
func SaveSlotOnly(ctx context.Context, slots *orm.Table[Slot], slot *Slot) (bool, error) {
	return slots.Save(ctx, slot, orm.SaveAssociated())
}
