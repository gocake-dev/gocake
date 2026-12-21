package scaffold

import (
	"net/http"
	"testing"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/validation"
)

// The validation response is always {"errors": {...}}: nil errors are an
// empty object, never null, and nested errors keep FieldErrors' encoding.
func TestRenderValidationErrors(t *testing.T) {
	nested := validation.FieldErrors{{Rule: "street", Message: "Street is required."}}
	for _, tc := range []struct {
		name string
		errs validation.Errors
		want string
	}{
		{"nil", nil, `{"errors":{}}`},
		{"empty", validation.Errors{}, `{"errors":{}}`},
		{"field", validation.Errors{"name": {{Rule: "required", Message: "Name is required."}}}, `{"errors":{"name":{"required":"Name is required."}}}`},
		{"nested", validation.Errors{"address": {{Rule: "address", Children: &nested}}}, `{"errors":{"address":{"address":{"street":"Street is required."}}}}`},
	} {
		c := &controller.BaseController{}
		s := &Scaffold[struct{}]{}
		if err := s.renderValidationErrors(&request{c: c}, tc.errs); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		resp := c.Response()
		if resp.StatusCode() != http.StatusUnprocessableEntity || string(resp.Body()) != tc.want {
			t.Errorf("%s: %d %s, want 422 %s", tc.name, resp.StatusCode(), resp.Body(), tc.want)
		}
	}
}
