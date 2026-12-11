package entities

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// TestHeadlines reads the festivals with a computed count of their acts,
// and then their names only, on every database.
func TestHeadlines(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := "entities_headlines_" + kind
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
			"CREATE TABLE festivals (id INTEGER PRIMARY KEY, name VARCHAR(50))",
			"CREATE TABLE acts_festivals (festival_id INTEGER NOT NULL, act_id INTEGER NOT NULL, PRIMARY KEY (festival_id, act_id))",
			"INSERT INTO festivals VALUES (1, 'Summer'), (2, 'Autumn')",
			"INSERT INTO acts_festivals VALUES (1, 1), (1, 2), (1, 3), (2, 1)",
			"CREATE TABLE acts (id INTEGER PRIMARY KEY, name VARCHAR(50))",
			"INSERT INTO acts VALUES (1, 'Brass'), (2, 'Strings'), (3, 'Drums')",
		} {
			if _, err := c.(*database.Connection).Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		list, err := Headlines(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 2 || list[0].Name != "Autumn" || list[0].ActCount != 1 || list[1].ID != 1 || list[1].ActCount != 3 {
			t.Errorf("headlines %+v; want Autumn with 1 act, then Summer (id 1) with 3", list)
		}
		names, err := FestivalNames(ctx, NewFestivalsTable(name))
		if err != nil {
			t.Fatal(err)
		}
		if len(names) != 2 || names[0].Name != "Autumn" || names[0].ID != 0 {
			t.Errorf("names %+v; want the names only", names)
		}
		for least, want := range map[int]int{1: 2, 2: 1, 4: 0} {
			if n, err := BusyFestivalCount(ctx, NewFestivalsTable(name), least); err != nil || n != want {
				t.Errorf("BusyFestivalCount(%d) = %d, %v; want %d", least, n, err, want)
			}
		}
		for act, want := range map[string][]string{"Brass": {"Autumn", "Summer"}, "Drums": {"Summer"}, "Choir": {}} {
			found, err := FestivalsBooking(ctx, NewFestivalsTable(name), act)
			if err != nil {
				t.Fatal(err)
			}
			if got := festivalNames(found); !reflect.DeepEqual(got, want) {
				t.Errorf("FestivalsBooking(%s) = %v, want %v", act, got, want)
			}
		}
		bookings := orm.NewTable[Booking](orm.TableConfig{Alias: "Bookings", Table: "acts_festivals", Connection: name})
		for acts, want := range map[[2]int][]string{{1, 1}: {"Autumn", "Summer"}, {3, 3}: {"Summer"}, {4, 5}: {}} {
			found, err := FestivalsOfActs(ctx, NewFestivalsTable(name), bookings, acts[0], acts[1])
			if err != nil {
				t.Fatal(err)
			}
			if got := festivalNames(found); !reflect.DeepEqual(got, want) {
				t.Errorf("FestivalsOfActs(%v) = %v, want %v", acts, got, want)
			}
		}
		for act, want := range map[string][]string{"Brass": {}, "Drums": {"Autumn"}, "Choir": {"Autumn", "Summer"}} {
			found, err := FestivalsWithout(ctx, NewFestivalsTable(name), act)
			if err != nil {
				t.Fatal(err)
			}
			if got := festivalNames(found); !reflect.DeepEqual(got, want) {
				t.Errorf("FestivalsWithout(%s) = %v, want %v", act, got, want)
			}
		}
		billings, err := Billings(ctx, NewBillingsTable(name), "Br")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, b := range billings {
			if b.Matched.Acts == nil {
				t.Fatalf("billing %+v has no matched act", b)
			}
			got = append(got, b.Name+"/"+b.Matched.Acts.Name)
		}
		if want := []string{"Autumn/Brass", "Summer/Brass"}; !reflect.DeepEqual(got, want) {
			t.Errorf("Billings(Br) = %v, want %v", got, want)
		}
		lineups, err := FestivalsWithActs(ctx, NewFestivalsTable(name), "S")
		if err != nil {
			t.Fatal(err)
		}
		var lineup []string
		for _, f := range lineups {
			lineup = append(lineup, f.Name+":"+strings.Join(actNames(f.Acts), ","))
		}
		if want := []string{"Autumn:", "Summer:Strings"}; !reflect.DeepEqual(lineup, want) {
			t.Errorf("FestivalsWithActs(S) = %v, want %v", lineup, want)
		}
		bare, err := NewFestivalsTable(name).Find().OrderByAsc("Festivals.name").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := AddActs(ctx, NewFestivalsTable(name), bare); err != nil {
			t.Fatal(err)
		}
		if len(bare) != 2 || len(bare[0].Acts) != 1 || bare[0].Acts[0].Name != "Brass" || len(bare[1].Acts) != 3 {
			t.Errorf("AddActs: %+v; want Autumn with Brass, then Summer with 3 acts", bare)
		}
		rows, err := FestivalRows(ctx, NewFestivalsTable(name))
		if err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{{"id": int64(2), "name": "Autumn", "acts": []map[string]any{
			{"id": int64(1), "name": "Brass", "_joinData": map[string]any{"festival_id": int64(2), "act_id": int64(1)}},
		}}}
		if len(rows) != 2 || !reflect.DeepEqual(rows[:1], want) || len(rows[1]["acts"].([]map[string]any)) != 3 {
			t.Errorf("rows %#v; want Autumn with Brass, then Summer with 3 acts", rows)
		}
		summaries, err := FestivalSummaries(ctx, NewFestivalsTable(name))
		if err != nil {
			t.Fatal(err)
		}
		wantSummary := FestivalSummary{ID: 2, Name: "Autumn", Acts: []ActSummary{{Name: "Brass"}}}
		if len(summaries) != 2 || !reflect.DeepEqual(summaries[0], wantSummary) || len(summaries[1].Acts) != 3 {
			t.Errorf("summaries %+v; want Autumn with Brass, then Summer with 3 acts", summaries)
		}
	})
}

// festivalNames returns the names of festivals, in order.
func festivalNames(festivals []Festival) []string {
	names := []string{}
	for _, f := range festivals {
		names = append(names, f.Name)
	}
	return names
}

// actNames returns the names of acts, in order.
func actNames(acts []Act) []string {
	names := []string{}
	for _, a := range acts {
		names = append(names, a.Name)
	}
	return names
}
