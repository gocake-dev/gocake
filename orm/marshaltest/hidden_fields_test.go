package marshaltest

import (
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/orm"
)

type hiddenFieldsUser struct {
	orm.Entity
	ID       int
	Email    string `json:"email"`
	Password string `json:"-"`
	Note     string `json:"note,omitempty"`
	Token    string `orm:"token,virtual" json:"-"`
}

// Generic pages (the scaffold) read the hidden fields from the table, so
// that a password hash tagged json:"-" is never shown or written there;
// any other json tag leaves the field shown.
func TestTableHiddenFields(t *testing.T) {
	table := orm.NewTable[hiddenFieldsUser](orm.TableConfig{Alias: "Users"})
	if got, want := table.HiddenFields(), []string{"password", "token"}; !slices.Equal(got, want) {
		t.Errorf("HiddenFields() = %v, want %v", got, want)
	}
}
