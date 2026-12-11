// Package rules is the sample of the Application Rules page: a table
// whose rules check what validation of the submitted data cannot.
package rules

import (
	"context"
	"fmt"

	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Team is a team entity; it embeds orm.Entity to receive rule errors.
type Team struct {
	orm.Entity
	ID      int
	Name    string
	Players int
	Coach   string
	Squad   []Player
}

// MinPlayers is the smallest team that may be saved.
const MinPlayers = 5

// NewTeamsTable builds the Teams table with its application rules.
func NewTeamsTable(connection string) *orm.Table[Team] {
	teams := orm.NewTable[Team](orm.TableConfig{Alias: "Teams", Connection: connection})
	rules := teams.Rules()
	rules.Add(rules.IsUnique([]string{"name"}, "That team already exists"))
	rules.Add(orm.RuleInvoker[Team]{
		Name:       "enoughPlayers",
		ErrorField: "players",
		Rule: func(_ context.Context, t *Team) (bool, error) {
			return t.Players >= MinPlayers, nil
		},
		MessageFunc: func(t *Team) string {
			return fmt.Sprintf("A team needs %d players, not %d", MinPlayers, t.Players)
		},
	})
	rules.AddDelete(orm.RuleInvoker[Team]{
		Name:       "noCoach",
		ErrorField: "coach",
		Rule:       coachless,
	})
	return teams
}

// coachless lets a team be deleted only once it has no coach, and says
// who the coach is when it has one.
func coachless(_ context.Context, t *Team) (bool, error) {
	if t.Coach != "" {
		return false, orm.RuleFailed(t.Coach + " still coaches this team")
	}
	return true, nil
}

// Player plays for a team, or for none yet (a nil TeamID).
type Player struct {
	orm.Entity
	ID     int
	Name   string
	TeamID *int
	Team   *Team
}

// NewPlayersTable builds the Players table: a player's team must exist.
func NewPlayersTable(connection string, teams *orm.Table[Team]) *orm.Table[Player] {
	players := orm.NewTable[Player](orm.TableConfig{Alias: "Players", Connection: connection})
	orm.AddBelongsTo(players, "Teams", teams, orm.BelongsToConfig{})
	rules := players.Rules()
	rules.Add(rules.ExistsIn([]string{"team_id"}, "Teams", "There is no such team"))
	rules.AddUpdate(orm.RuleInvoker[Player]{
		Name:       "transferWindow",
		ErrorField: "team_id",
		Message:    "Players change teams only in a transfer",
		Rule:       transferAllowed,
	})
	guardSquads(teams, players)
	return players
}

// guardSquads keeps a team that still has players from being deleted.
func guardSquads(teams *orm.Table[Team], players *orm.Table[Player]) {
	orm.AddHasMany(teams, "Squad", players, orm.HasManyConfig{ForeignKey: []string{"team_id"}})
	rules := teams.Rules()
	rules.AddDelete(rules.IsNotLinkedTo("Squad", "", "This team still has players"))
}

// transferAllowed lets a stored player change teams only in a save given
// orm.WithOption("transfer", true).
func transferAllowed(ctx context.Context, p *Player) (bool, error) {
	return !p.IsDirty("team_id") || orm.RuleOptions(ctx)["transfer"] == true, nil
}

// Match is a fixture; its lineup is the players who start it.
type Match struct {
	orm.Entity
	ID       int
	Opponent string
	Lineup   []Player
}

// NewMatchesTable builds the Matches table: a match needs a full lineup.
func NewMatchesTable(connection string, players *orm.Table[Player]) *orm.Table[Match] {
	matches := orm.NewTable[Match](orm.TableConfig{Alias: "Matches", Connection: connection})
	orm.AddBelongsToMany(matches, "Lineup", players, orm.BelongsToManyConfig{
		JoinTable: "lineups", ForeignKey: "match_id", TargetForeignKey: "player_id",
	})
	rules := matches.Rules()
	rules.Add(rules.ValidCount("lineup", MinPlayers, validation.CompareGreaterOrEqual, ""))
	return matches
}

// UseTeamForm gives the Teams table the "default" validator its
// NewEntity and PatchEntity run: a team's name is required and must not
// be taken, which the form reports before Save checks the rules.
func UseTeamForm(teams *orm.Table[Team]) {
	form := validation.NewValidator()
	form.RequirePresence("name")
	form.Add("name", "unique", validation.Rule{
		Func:    teams.ValidateUnique(nil, orm.IsUniqueConfig{}),
		Message: "That team name is taken",
	})
	teams.SetValidator(orm.DefaultValidator, form)
}
