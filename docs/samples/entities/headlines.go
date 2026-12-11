package entities

import (
	"context"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/orm"
)

// Headline is a festival as a list of festivals shows it: its name, and
// how many acts it books, which no column holds.
type Headline struct {
	orm.Entity
	ID   int
	Name string
	// ActCount is not stored: a query that selects it fills it.
	ActCount int `orm:"act_count,virtual"`
}

// Headlines lists the festivals by name with the number of acts each
// books: every column of the entity, and one value the database computes
// with a subquery.
func Headlines(ctx context.Context, connection string) ([]Headline, error) {
	festivals := orm.NewTable[Headline](orm.TableConfig{Alias: "Festivals", Table: "festivals", Connection: connection})
	conn, err := festivals.Connection()
	if err != nil {
		return nil, err
	}
	acts := conn.SelectQuery().
		Select(conn.SelectQuery().Func().Count("*")).
		From("acts_festivals").
		Where(map[string]any{"festival_id": database.NewIdentifierExpression("Festivals.id")})
	return festivals.Find().
		SelectAs("act_count", acts).
		EnableAutoFields(true).
		OrderByAsc("Festivals.name").
		All(ctx)
}

// FestivalNames reads only the names of the festivals: the entities'
// other fields keep their zero value.
func FestivalNames(ctx context.Context, festivals *orm.Table[Festival]) ([]Festival, error) {
	return festivals.Find().Select("name").OrderByAsc("Festivals.name").All(ctx)
}

// FestivalRows reads the festivals and their acts as plain rows for a
// JSON export: no entities are built, each festival is a map keyed by
// column, and its acts are a list of maps, each with the link that books
// the act under "_joinData".
func FestivalRows(ctx context.Context, festivals *orm.Table[Festival]) ([]map[string]any, error) {
	return festivals.Find().Contain("Acts").OrderByAsc("Festivals.name").AllRows(ctx)
}

// BusyFestivalCount counts the festivals that book at least `least`
// acts: the query finds one row per festival with enough acts, and Count
// counts those rows, not the links read to find them.
func BusyFestivalCount(ctx context.Context, festivals *orm.Table[Festival], least int) (int, error) {
	return festivals.Find().
		InnerJoinWith("Acts").
		Select("Festivals.id").
		GroupBy("Festivals.id").
		Having(map[string]any{"COUNT(*) >=": least}).
		Count(ctx)
}

// FestivalsBooking finds the festivals that book the act named act: the
// condition goes into the join with the acts, so only festivals with
// such an act are found, and nothing of the acts is read.
func FestivalsBooking(ctx context.Context, festivals *orm.Table[Festival], act string) ([]Festival, error) {
	return festivals.Find().
		InnerJoinWith("Acts", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Acts.name": act})
		}).
		OrderByAsc("Festivals.name").
		All(ctx)
}

// FestivalsWithout finds the festivals that do not book the act named
// act, those booking no act at all included.
func FestivalsWithout(ctx context.Context, festivals *orm.Table[Festival], act string) ([]Festival, error) {
	return festivals.Find().
		NotMatching("Acts", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Acts.name": act})
		}).
		OrderByAsc("Festivals.name").
		All(ctx)
}

// Billing is a festival found through one of its acts: Matched holds the
// act that matched, read by the same query.
type Billing struct {
	orm.Entity
	ID      int
	Name    string
	Acts    []Act
	Matched struct {
		Acts *Act
	} `orm:"_matchingData"`
}

// NewBillingsTable builds the festivals table read as billings.
func NewBillingsTable(connection string) *orm.Table[Billing] {
	festivals := orm.NewTable[Billing](orm.TableConfig{Alias: "Festivals", Table: "festivals", Connection: connection})
	acts := orm.NewTable[Act](orm.TableConfig{Alias: "Acts", Connection: connection})
	orm.AddBelongsToMany(festivals, "Acts", acts, orm.BelongsToManyConfig{ForeignKey: "festival_id", TargetForeignKey: "act_id"})
	return festivals
}

// Billings lists the festivals booking an act whose name starts with
// prefix, once per such act, each with the act it books.
func Billings(ctx context.Context, festivals *orm.Table[Billing], prefix string) ([]Billing, error) {
	return festivals.Find().
		Matching("Acts", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Acts.name LIKE": prefix + "%"})
		}).
		OrderByAsc("Festivals.name").
		OrderByAsc("Acts.name").
		All(ctx)
}

// FestivalsWithActs lists every festival by name with only those of its
// acts whose names start with prefix, sorted by name: a festival booking
// none still appears, with an empty list.
func FestivalsWithActs(ctx context.Context, festivals *orm.Table[Festival], prefix string) ([]Festival, error) {
	return festivals.Find().
		ContainWith("Acts", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Acts.name LIKE": prefix + "%"}).OrderByAsc("Acts.name")
		}).
		OrderByAsc("Festivals.name").
		All(ctx)
}

// AddActs loads the acts of festivals that were read without them, the
// way a find containing "Acts" reads them: one query for all of them,
// and the Acts field of each is replaced.
func AddActs(ctx context.Context, festivals *orm.Table[Festival], list []Festival) error {
	entities := make([]*Festival, len(list))
	for i := range list {
		entities[i] = &list[i]
	}
	return festivals.LoadInto(ctx, entities, "Acts")
}

// FestivalSummary is a festival as a public API returns it: a plain
// struct, not an entity, with the names of its acts.
type FestivalSummary struct {
	ID   int
	Name string
	Acts []ActSummary
}

// ActSummary is an act in a FestivalSummary.
type ActSummary struct {
	Name string
}

// FestivalSummaries reads the festivals and their acts straight into
// summaries: each row, and each contained act, is mapped by field name.
func FestivalSummaries(ctx context.Context, festivals *orm.Table[Festival]) ([]FestivalSummary, error) {
	return orm.ProjectAs[FestivalSummary](festivals.Find().Contain("Acts").OrderByAsc("Festivals.name")).All(ctx)
}

// Booking is one link between a festival and an act.
type Booking struct {
	orm.Entity
	FestivalID int
	ActID      int
}

// FestivalsOfActs finds the festivals that book any of the acts with the
// ids given. The links' Subquery selects festival_id by its bare name,
// not under an alias, so it is the list the IN compares the ids with.
func FestivalsOfActs(ctx context.Context, festivals *orm.Table[Festival], bookings *orm.Table[Booking], acts ...int) ([]Festival, error) {
	booked, err := bookings.Subquery().
		Select("festival_id").
		Where(map[string]any{"act_id IN": acts}).
		DatabaseQuery(ctx)
	if err != nil {
		return nil, err
	}
	return festivals.Find().
		Where(map[string]any{"Festivals.id IN": booked}).
		OrderByAsc("Festivals.name").
		All(ctx)
}
