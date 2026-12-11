package rules

import (
	"context"
	"fmt"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// TestTeamsRules saves and deletes teams through the rules the page shows.
func TestTeamsRules(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := "rules_sample_" + kind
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
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		if _, err := c.(*database.Connection).Execute(ctx, "CREATE TABLE teams (id "+pk+", name VARCHAR(50), players INTEGER, coach VARCHAR(50))"); err != nil {
			t.Fatal(err)
		}
		teams := NewTeamsTable(name)
		if _, err := c.(*database.Connection).Execute(ctx, "CREATE TABLE players (id "+pk+", name VARCHAR(50), team_id INTEGER NULL)"); err != nil {
			t.Fatal(err)
		}
		players := NewPlayersTable(name, teams)
		lost := &Player{Name: "Ann", TeamID: new(int)}
		*lost.TeamID = 99
		if saved, err := players.Save(ctx, lost); err != nil || saved {
			t.Fatalf("a player of no team: saved %v, %v", saved, err)
		}
		if got := lost.FieldErrors("team_id").Messages(); fmt.Sprint(got) != "[There is no such team]" {
			t.Errorf("team_id errors = %v", got)
		}
		if saved, err := players.Save(ctx, &Player{Name: "Bea"}); err != nil || !saved {
			t.Fatalf("a free agent: saved %v, %v", saved, err)
		}

		small := &Team{Name: "Owls", Players: 3}
		if saved, err := teams.Save(ctx, small); err != nil || saved {
			t.Fatalf("a small team: saved %v, %v", saved, err)
		}
		if got := small.FieldErrors("players").Messages(); fmt.Sprint(got) != "[A team needs 5 players, not 3]" {
			t.Errorf("players errors = %v", got)
		}

		owls := &Team{Name: "Owls", Players: 6, Coach: "Ada"}
		if saved, err := teams.Save(ctx, owls); err != nil || !saved {
			t.Fatalf("Owls: saved %v, %v", saved, err)
		}
		again := &Team{Name: "Owls", Players: 7}
		if saved, err := teams.Save(ctx, again); err != nil || saved {
			t.Fatalf("a second Owls: saved %v, %v", saved, err)
		}
		if got := again.FieldErrors("name").Messages(); fmt.Sprint(got) != "[That team already exists]" {
			t.Errorf("name errors = %v", got)
		}

		// Bea joins the Owls: only a transfer may move her, unless the
		// rules are skipped.
		bea, err := players.Find().Where(map[string]any{"name": "Bea"}).First(ctx)
		if err != nil || bea == nil {
			t.Fatal(bea, err)
		}
		bea.TeamID = &owls.ID
		bea.SetDirty("team_id", true)
		if saved, err := players.Save(ctx, bea); err != nil || saved {
			t.Fatalf("a move outside a transfer: saved %v, %v", saved, err)
		}
		if got := bea.FieldErrors("team_id").Messages(); fmt.Sprint(got) != "[Players change teams only in a transfer]" {
			t.Errorf("team_id errors = %v", got)
		}
		bea.SetDirty("team_id", true) // drops the error about the value
		if saved, err := players.Save(ctx, bea, orm.WithOption("transfer", true)); err != nil || !saved {
			t.Fatalf("a transfer: saved %v, %v (%v)", saved, err, bea.Errors())
		}
		withBea, err := teams.Get(ctx, owls.ID)
		if err != nil {
			t.Fatal(err)
		}
		if deleted, err := teams.Delete(ctx, withBea); err != nil || deleted {
			t.Fatalf("a team with players: deleted %v, %v", deleted, err)
		}
		if got := withBea.FieldErrors("squad").Messages(); fmt.Sprint(got) != "[This team still has players]" {
			t.Errorf("squad errors = %v", got)
		}
		bea.TeamID = nil
		bea.SetDirty("team_id", true)
		if saved, err := players.Save(ctx, bea, orm.CheckRules(false)); err != nil || !saved {
			t.Fatalf("a release without rules: saved %v, %v", saved, err)
		}

		if deleted, err := teams.Delete(ctx, owls); err != nil || deleted {
			t.Fatalf("a coached team: deleted %v, %v", deleted, err)
		}
		if got := owls.FieldErrors("coach").Messages(); fmt.Sprint(got) != "[Ada still coaches this team]" {
			t.Errorf("coach errors = %v", got)
		}
		owls.Coach = ""
		if deleted, err := teams.Delete(ctx, owls); err != nil || !deleted {
			t.Fatalf("an uncoached team: deleted %v, %v", deleted, err)
		}

		// The form reports a taken name while the request is validated.
		if saved, err := teams.Save(ctx, &Team{Name: "Hawks", Players: 5}); err != nil || !saved {
			t.Fatalf("Hawks: saved %v, %v", saved, err)
		}
		UseTeamForm(teams)
		taken, err := teams.NewEntity(ctx, map[string]any{"name": "Hawks", "players": "6"})
		if err != nil {
			t.Fatal(err)
		}
		if got := taken.FieldErrors("name").Messages(); fmt.Sprint(got) != "[That team name is taken]" {
			t.Errorf("a taken name: errors = %v", got)
		}
		fresh, err := teams.NewEntity(ctx, map[string]any{"name": "Owls", "players": "6"})
		if err != nil || len(fresh.Errors()) != 0 {
			t.Errorf("a free name: errors %v, %v", fresh.Errors(), err)
		}
		hawks, err := teams.Find().Where(map[string]any{"name": "Hawks"}).First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := teams.PatchEntity(ctx, hawks, map[string]any{"name": "Hawks", "players": "8"}); err != nil || len(hawks.Errors()) != 0 {
			t.Errorf("keeping its own name: errors %v, %v", hawks.Errors(), err)
		}
	})
}

// TestMatchLineup checks the lineup count the page shows; the rule
// counts what the entity holds, so it needs no database.
func TestMatchLineup(t *testing.T) {
	matches := NewMatchesTable("default", orm.NewTable[Player](orm.TableConfig{Alias: "Players"}))
	ctx := context.Background()
	short := &Match{Opponent: "Hawks", Lineup: make([]Player, 3)}
	if ok, err := matches.Rules().Check(ctx, short, orm.RulesCreate, nil); err != nil || ok {
		t.Fatalf("three starters: passed %v, %v", ok, err)
	}
	if got := short.FieldErrors("lineup").Messages(); fmt.Sprint(got) != "[The count does not match >=5]" {
		t.Errorf("lineup errors = %v", got)
	}
	if ok, err := matches.Rules().Check(ctx, &Match{Opponent: "Hawks"}, orm.RulesCreate, nil); err != nil || ok {
		t.Errorf("no lineup: passed %v, %v", ok, err)
	}
	full := &Match{Opponent: "Hawks", Lineup: make([]Player, MinPlayers)}
	if ok, err := matches.Rules().Check(ctx, full, orm.RulesCreate, nil); err != nil || !ok {
		t.Errorf("a full lineup: passed %v, %v", ok, err)
	}
}
