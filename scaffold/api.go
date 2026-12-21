package scaffold

import (
	"errors"
	"net/http"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/validation"
)

type jsonPaging struct {
	Page       int  `json:"page"`
	PerPage    int  `json:"per_page"`
	Count      int  `json:"count"`
	TotalCount int  `json:"total_count"`
	PageCount  int  `json:"page_count"`
	HasPrev    bool `json:"has_prev"`
	HasNext    bool `json:"has_next"`
}

// renderJSON encodes payload as JSON onto the controller response with status
// and disables HTML auto-rendering via BaseController.RespondJSON.
func (s *Scaffold[E]) renderJSON(r *request, status int, payload any) error {
	return r.c.RespondJSON(status, payload)
}

// renderValidationErrors writes the scaffold's one validation response:
// 422 {"errors": {field: {rule: message}}}, with nested errors as
// validation.FieldErrors encodes them. Nil errors are an empty object.
func (s *Scaffold[E]) renderValidationErrors(r *request, errs validation.Errors) error {
	if errs == nil {
		errs = validation.Errors{}
	}
	return s.renderJSON(r, http.StatusUnprocessableEntity, map[string]any{"errors": errs})
}

func isNotFoundError(err error) bool {
	if sc, ok := errors.AsType[cakehttp.StatusCoder](err); ok {
		return sc.StatusCode() == http.StatusNotFound
	}
	return false
}
