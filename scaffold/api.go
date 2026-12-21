package scaffold

import (
	"errors"
	"net/http"

	"github.com/gocake-dev/gocake/cakehttp"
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

func isNotFoundError(err error) bool {
	if sc, ok := errors.AsType[cakehttp.StatusCoder](err); ok {
		return sc.StatusCode() == http.StatusNotFound
	}
	return false
}
