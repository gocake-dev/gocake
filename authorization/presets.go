package authorization

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

// DefaultUnauthorizedHandler returns an UnauthorizedHandler suitable for
// applications serving both HTML pages and JSON/REST APIs:
//   - For JSON or /api requests: returns 401 Unauthorized JSON when
//     unauthenticated and 403 Forbidden JSON when authenticated.
//   - For unauthenticated web requests: returns a 302 Found redirect to
//     redirectURL (default "/login", preserving ?redirect=... on GET).
//   - For authenticated forbidden web requests: returns a 403 HTTPError so
//     the error middleware renders the 403 error page.
func DefaultUnauthorizedHandler(redirectURL string) UnauthorizedHandler {
	if redirectURL == "" {
		redirectURL = "/login"
	}
	redirect := RedirectHandler{
		URL: redirectURL,
		RedirectOptions: RedirectOptions{
			Match: func(error) bool { return true },
		},
	}
	return UnauthorizedHandlerFunc(func(err error, req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		unauthenticated := isUnauthenticatedRequest(err, req)
		if isJSONOrAPIRequest(req) {
			status := http.StatusForbidden
			if unauthenticated {
				status = http.StatusUnauthorized
			}
			body, _ := json.Marshal(map[string]string{"error": err.Error()})
			resp := cakehttp.NewResponse().SetStatus(status).SetBody(string(body))
			resp.Header().Set("Content-Type", "application/json; charset=UTF-8")
			return resp, nil
		}
		if unauthenticated {
			return redirect.Handle(err, req)
		}
		return nil, cakehttp.NewForbiddenError(err.Error())
	})
}

func isUnauthenticatedRequest(err error, req *cakehttp.ServerRequest) bool {
	var missing *MissingIdentityError
	if errors.As(err, &missing) {
		return true
	}
	if req == nil {
		return true
	}
	raw, ok := req.Attribute(DefaultIdentityAttribute)
	return !ok || nilReference(raw)
}

func isJSONOrAPIRequest(req *cakehttp.ServerRequest) bool {
	if req == nil {
		return false
	}
	path := req.Path()
	if path == "/api" || strings.HasPrefix(path, "/api/") {
		return true
	}
	if p, ok := routing.RequestParams(req); ok && strings.EqualFold(p.Ext, "json") {
		return true
	}
	if ext, ok := req.Param("_ext").(string); ok && strings.EqualFold(ext, "json") {
		return true
	}
	if cakehttp.PreferredType(req, "application/json", "text/html") == "application/json" {
		return true
	}
	return strings.Contains(strings.ToLower(req.ContentType()), "application/json")
}
