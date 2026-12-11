package model

import (
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// UsersTable is the gateway to the users table.
type UsersTable struct {
	*orm.Table[User]
}

// NewUsersTable returns the users table on the default connection, with
// its validation and application rules; users keep their created and
// modified times.
func NewUsersTable() *UsersTable {
	t := &UsersTable{Table: orm.NewTable[User](orm.TableConfig{Alias: "Users"})}
	t.SetValidator(orm.DefaultValidator, t.validationDefault(validation.NewValidator()))
	t.buildRules(t.Rules())
	t.AddBehavior("Timestamp", &orm.TimestampBehavior{})
	return t
}

// validationDefault checks registration data: a well-formed email, and a
// password of at least 8 characters that bcrypt can hash whole (72
// bytes).
func (t *UsersTable) validationDefault(v *validation.Validator) *validation.Validator {
	v.Email("email").
		RequirePresence("email", validation.On(validation.OnCreate)).
		NotEmptyString("email")
	v.MinLength("password", 8).
		MaxLengthBytes("password", 72).
		RequirePresence("password", validation.On(validation.OnCreate)).
		NotEmptyString("password")
	return v
}

// buildRules makes email addresses unique.
func (t *UsersTable) buildRules(rules *orm.RulesChecker[User]) {
	rules.Add(rules.IsUnique([]string{"email"}, ""))
}
