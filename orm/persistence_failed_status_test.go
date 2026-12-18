package orm

import (
	"net/http"
	"testing"

	"github.com/gocake-dev/gocake/validation"
)

type statusEntity struct{ errs validation.Errors }

func (e *statusEntity) Errors() validation.Errors { return e.errs }

func TestPersistenceFailedErrorStatusCode(t *testing.T) {
	invalid := &PersistenceFailedError{Entity: &statusEntity{errs: validation.Errors{"name": {{Rule: "_empty", Message: "required"}}}}, Operation: "save"}
	if got := invalid.StatusCode(); got != http.StatusUnprocessableEntity {
		t.Fatalf("with validation errors: status %d, want 422", got)
	}
	for name, e := range map[string]*PersistenceFailedError{
		"no errors": {Entity: &statusEntity{}, Operation: "save"},
		"no entity": {Operation: "delete"},
	} {
		if got := e.StatusCode(); got != http.StatusInternalServerError {
			t.Fatalf("%s: status %d, want 500", name, got)
		}
	}
}
