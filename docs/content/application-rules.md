---
title: "Application Rules"
linkTitle: "Application Rules"
group: "ORM"
weight: 20
description: "Checks that need more than the submitted data: a table's RulesChecker runs them before every save and delete and leaves their messages on the entity."
---

Validation looks at the data a user submitted. Some checks need more
than that: whether a name is already taken, whether a referenced row
exists, whether a row may be deleted yet. These are a table's
application rules. They live in package
`github.com/gocake-dev/gocake/orm`, run inside `Save` and `Delete`,
and put their messages on the entity, where a form shows them beside
the field.

| CakePHP | gocake |
|---|---|
| `buildRules(RulesChecker $rules)` | add to `table.Rules()` where the table is built |
| `$rules->add($rule, 'name', ['errorField' => ..., 'message' => ...])` | `rules.Add(orm.RuleInvoker[E]{Rule, Name, ErrorField, Message})` |
| `addCreate`, `addUpdate`, `addDelete`, `remove...` | `AddCreate`, `AddUpdate`, `AddDelete`, `Remove...` |
| a `message` closure | `MessageFunc: func(*E) string` |
| a rule returning a string | `return false, orm.RuleFailed("...")` |
| `$rules->isUnique()`, `$rules->existsIn()` | `rules.IsUnique(fields, message)`, `rules.ExistsIn(fields, association, message)` |
| `$rules->existsInNullable()`, `existsIn(..., ['allowNullableNulls' => true])` | `rules.ExistsInNullable(fields, association, message)` |
| `new ExistsIn($fields, $table, $options)` | `rules.ExistsInRule(fields, orm.ExistsInConfig{Table: t, ...})` in a `RuleInvoker` |
| `isUnique($fields, ['allowMultipleNulls' => false])` | `rules.IsUniqueRule(fields, orm.IsUniqueConfig{CompareNulls: true})` in a `RuleInvoker` |
| the `$options` a rule receives | `orm.RuleOptions(ctx)` |
| `$table->save($entity, ['checkRules' => false])` | `table.Save(ctx, entity, orm.CheckRules(false))` |
| `$table->save($entity, ['atomic' => false])` | `table.Save(ctx, entity, orm.Atomic(false))`: the rows that pass their rules are saved, the others keep their errors |
| `$rules->isLinkedTo('Articles')`, `isNotLinkedTo('Comments', 'comments', $message)` | `rules.IsLinkedTo("Articles", "", "")`, `rules.IsNotLinkedTo("Comments", "comments", message)` |
| `$rules->validCount('tags', 3, '>=')` | `rules.ValidCount("tags", 3, validation.CompareGreaterOrEqual, "")` |
| `['rule' => 'validateUnique', 'provider' => 'table']` in a validator | `validation.Rule{Func: table.ValidateUnique(scope, orm.IsUniqueConfig{})}` |
| `new LinkConstraint($association, LinkConstraint::STATUS_LINKED)` | `rules.LinkConstraintRule(name, orm.LinkStatusLinked)` in a `RuleInvoker` |
| `$rules->check($entity, RulesChecker::CREATE, $options)` | `rules.Check(ctx, entity, orm.RulesCreate, options)` |

## Adding rules

A rule is a function of the entity that reports whether it may be
saved. Its error goes on `ErrorField` (the rule's name when empty,
`_rule` when there is no name either), keyed by the rule's name. The
message is `Message`, or what `MessageFunc` builds from the entity, or
`invalid`. `Add` checks a rule on every save, `AddCreate` and
`AddUpdate` on one kind of save only, and `AddDelete` before a delete.
The entity type must embed `orm.Entity` to receive the errors.

```go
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
```

Saving a team of three returns `false` with the message
"A team needs 5 players, not 3" on `players`; a second team called
Owls gets "That team already exists" on `name`.

## A rule with its own message

A rule that knows why it broke returns `orm.RuleFailed(message)`. The
check counts that as a broken rule, not an error, and the message
replaces the invoker's. Any other error is a failure to check (a query
that failed) and is returned by `Save` or `Delete`.

```go
// coachless lets a team be deleted only once it has no coach, and says
// who the coach is when it has one.
func coachless(_ context.Context, t *Team) (bool, error) {
	if t.Coach != "" {
		return false, orm.RuleFailed(t.Coach + " still coaches this team")
	}
	return true, nil
}
```

A name may be used once in each list; adding a second rule with the
same name panics, since `Remove` could only ever find one of them.

## Options and skipping the rules

A rule finds the options of the save or delete it checks with
`orm.RuleOptions(ctx)`: the values given with `orm.WithOption`, the
rule's own `Options` (which win over them), `checkRules`, `atomic`,
`_primary`, the table as `repository`, and, for the entities a hasMany
saves, the parent's table as `_sourceTable`. Here a stored player may
change teams only in a save that says it is a transfer:

```go
// transferAllowed lets a stored player change teams only in a save given
// orm.WithOption("transfer", true).
func transferAllowed(ctx context.Context, p *Player) (bool, error) {
	return !p.IsDirty("team_id") || orm.RuleOptions(ctx)["transfer"] == true, nil
}
```

`players.Save(ctx, player, orm.WithOption("transfer", true))` moves the
player; without the option the save returns `false` with the rule's
message on `team_id`. `orm.CheckRules(false)` saves or deletes without
running any rule, nor the `Model.beforeRules` and `Model.afterRules`
events; the saves of the entity's associations skip theirs too.

`IsUnique` lets entities with a nil value in one of its fields pass,
since SQL's `NULL` never equals `NULL`. `IsUniqueRule` with
`orm.IsUniqueConfig{CompareNulls: true}` treats nil as a value like any
other, so a second `(nil, 1)` pair is a duplicate.

## Foreign keys that must exist

`ExistsIn` checks that a foreign key points at a row of an
association's target (its binding key, usually the primary key), with
the association's conditions and finder applied. A key nobody changed
is not checked, and neither is one that is nil: a pointer field is how
an entity says its column may be null.

```go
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
```

A player with team 99 is not saved and gets "There is no such team" on
`team_id`; a player with no team is saved. The `transferWindow` rule is
explained under "Options and skipping the rules" below, and
`guardSquads` under "Rows that must or must not have links".

For a composite foreign key, `ExistsIn` compares a nil part with
`IS NULL`, so a key with one part missing never matches.
`ExistsInNullable` leaves the nil parts out and checks the rest.
`ExistsInRule` returns the bare rule function, to look in a table that
is not associated (`orm.ExistsInConfig{Table: authors}`) or to add the
check under a name and error field of your own. The entities a hasMany
saves for their parent skip an `ExistsIn` on the parent's table: the
association has just set their key to the parent it saved.

## Rows that must or must not have links

`IsNotLinkedTo` refuses to delete a row that still has rows associated
with it, the usual guard for a parent whose children would be left
pointing at nothing. `IsLinkedTo` is the opposite: the row must have at
least one, for example a comment may be updated only while its article
exists. Both count through an association of the table, so its
conditions and finder apply.

```go
// guardSquads keeps a team that still has players from being deleted.
func guardSquads(teams *orm.Table[Team], players *orm.Table[Player]) {
	orm.AddHasMany(teams, "Squad", players, orm.HasManyConfig{ForeignKey: []string{"team_id"}})
	rules := teams.Rules()
	rules.AddDelete(rules.IsNotLinkedTo("Squad", "", "This team still has players"))
}
```

Deleting a team with a player returns `false` and leaves "This team
still has players" on `squad`. The error goes on the association's
property unless a field is given; the default message is "Cannot
modify row: a constraint for the `Squad` association fails.". An
association held as a value is named by its `Name()`. The rule looks
the association up on the table checking its rules, when the check
runs, so it may be added before the association (the error field is then the
association's name underscored); an association the
table does not have makes the `Save` or `Delete` return an error.
`LinkConstraintRule` returns the bare rule function for a
`RuleInvoker` of your own.

## Counting associated rows

`ValidCount` compares how many values a property holds, usually the
entities of a hasMany or belongsToMany, with a number:

```go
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
```

A match with three starters fails with "The count does not match >=5"
on `lineup`. The operator is one of `validation`'s `Compare...`
constants (`CompareGreater` when empty). The rule counts what the
entity holds, without a query, so a match whose lineup was never set
(a nil slice) fails as well: load or set the property before saving.
`ValidCountRule` returns the bare rule function.

## Uniqueness while validating

`IsUnique` runs when the entity is saved. To report a taken value
together with the other errors of a form, while the request data is
validated, give the field a rule made by the table's `ValidateUnique`:

```go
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
```

The rule reads the values from the submitted data: the field's, and
those of the columns named in its scope (the first argument), which
must match together. When `PatchEntity` validates a stored team, the
team's key joins the data, so its own row is not counted and a team
may keep its name. As with `IsUnique`, a nil value passes unless
`CompareNulls` is set. The query runs under the context given to
`NewEntity` or `PatchEntity`; if it fails, the rule fails too, since
the value could not be checked. `HasValidator(name)` reports whether a
table has a validator by that name.
