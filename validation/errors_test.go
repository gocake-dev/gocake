package validation_test

import (
	"encoding/json"
	"testing"

	"github.com/gocake-dev/gocake/validation"
)

// An API answers a failed save with the entity's errors; clients read them
// as CakePHP sends them, {"field": {"rule": "message"}}, rules in the
// order they ran and unnamed messages keyed by position.
func TestErrorsMarshalJSON(t *testing.T) {
	errs := validation.Errors{
		"name":  {{Rule: "_empty", Message: "This field cannot be left empty"}},
		"email": {{Rule: "email", Message: "bad"}, {Message: "first"}, {Rule: "unique", Message: "taken"}, {Message: "second"}},
		"none":  {},
	}
	got, err := json.Marshal(errs)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"email":{"email":"bad","0":"first","unique":"taken","1":"second"},"name":{"_empty":"This field cannot be left empty"},"none":{}}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
