package marshaltest

import (
	"encoding/json"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Shelf holds associated entities in each shape a property can take.
type Shelf struct {
	orm.Entity
	ID       int
	Thing    string
	User     *ormtest.Bio
	Owner    ormtest.Bio
	Multiple []ormtest.Bio
	Refs     []*ormtest.Bio
	Self     *Shelf
}

func fieldErrs(rule, msg string) validation.FieldErrors {
	return validation.FieldErrors{{Rule: rule, Message: msg}}
}

// Ports: ORM/EntityTest::testErrorsDeep, ORM/EntityTest::testGetErrorsRecursionError
// The errors of the entities an entity holds are nested under their
// property, a list's by index, beside the entity's own; that is the shape
// an API answers with. A cycle of properties is read once.
func TestErrorsOfNestsAssociatedErrors(t *testing.T) {
	user := &ormtest.Bio{}
	user.SetErrors(validation.Errors{"a": fieldErrs("", "error1"), "b": fieldErrs("", "error2")}, false)
	shelf := &Shelf{Thing: "baz", User: user}
	shelf.Owner.SetErrors(validation.Errors{"c": fieldErrs("", "error3")}, false)
	shelf.SetFieldErrors("thing", fieldErrs("", "this is a mistake"), false)
	shelf.Multiple = []ormtest.Bio{{}, {}}
	shelf.Multiple[1].SetFieldErrors("d", fieldErrs("rule", "error4"), false)
	shelf.Refs = []*ormtest.Bio{user, nil}
	shelf.Self = shelf

	got, err := json.Marshal(orm.ErrorsOf(shelf))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"multiple":{"1":{"d":{"rule":"error4"}}},"owner":{"c":{"0":"error3"}},` +
		`"refs":{"0":{"a":{"0":"error1"},"b":{"0":"error2"}}},"thing":{"0":"this is a mistake"},` +
		`"user":{"a":{"0":"error1"},"b":{"0":"error2"}}}`
	if string(got) != want {
		t.Errorf("errors =\n%s\nwant\n%s", got, want)
	}
	// user is reached twice but is no cycle; only shelf.Self is.
	errs := orm.ErrorsOf(shelf)
	if _, ok := errs.Associated["self"]; ok {
		t.Error("the cycle back to the shelf was read again")
	}
}

// Ports: ORM/EntityTest::testHasErrors
// ErrorsOf is empty only when neither the entity nor any entity it holds
// has an error: cleaning the outer entity keeps the inner one's errors,
// HasErrors reads the entity's own only, and an empty list of errors is
// none.
func TestErrorsOfEmpty(t *testing.T) {
	shelf := &Shelf{}
	if !orm.ErrorsOf(shelf).Empty() {
		t.Error("a new entity has errors")
	}
	shelf.User = &ormtest.Bio{}
	if !orm.ErrorsOf(shelf).Empty() {
		t.Error("an entity holding a clean one has errors")
	}
	shelf.User.SetFieldErrors("description", fieldErrs("", "oops"), false)
	if orm.ErrorsOf(shelf).Empty() || shelf.HasErrors() {
		t.Errorf("nested errors: Empty %v, own HasErrors %v", orm.ErrorsOf(shelf).Empty(), shelf.HasErrors())
	}
	shelf.Clean()
	if orm.ErrorsOf(shelf).Empty() {
		t.Error("cleaning the outer entity dropped the nested errors")
	}
	shelf.User.Clean()
	if !orm.ErrorsOf(shelf).Empty() {
		t.Error("errors after cleaning the nested entity")
	}
	shelf.SetFieldErrors("foo", nil, false)
	if !orm.ErrorsOf(shelf).Empty() || shelf.HasErrors() {
		t.Error("an empty list of errors counts as an error")
	}
	if got, _ := json.Marshal(orm.ErrorsOf(shelf)); string(got) != "{}" {
		t.Errorf("no errors encode as %s", got)
	}
}
