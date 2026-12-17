package controller

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

// WantsJSON reports whether the current request prefers a JSON response:
// true when the route extension is "json" (.json / _ext) or when the Accept
// header prefers application/json over HTML (quality-weighted, RFC 9110).
// An explicit non-json route extension (e.g. .html or .xml) returns false.
func (c *BaseController) WantsJSON() bool {
	if c.request == nil {
		return false
	}
	if p, ok := routing.RequestParams(c.request); ok && p.Ext != "" {
		return strings.EqualFold(p.Ext, "json")
	}
	if ext, ok := c.request.Param("_ext").(string); ok && ext != "" {
		return strings.EqualFold(ext, "json")
	}
	return cakehttp.PreferredType(c.request, "application/json", "text/html", "application/xhtml+xml") == "application/json"
}

// RespondJSON marshals payload as JSON onto the controller's response with HTTP
// status code status, sets Content-Type to "application/json; charset=UTF-8",
// attaches X-Request-ID if present on the request context, and disables HTML
// auto-rendering. Named RespondJSON (rather than JSON) so controllers embedding
// both BaseController and *scaffold.Scaffold[E] (which has field JSON bool)
// never suffer selector collisions or breaking source changes.
//
// If status is 0, http.StatusOK is used. Status codes outside 200..599 return
// an error without mutating the response (informational 1xx statuses cannot
// carry a final JSON body). For 204 No Content, 205 Reset Content, and 304 Not
// Modified, no body or Content-Type header is written.
func (c *BaseController) RespondJSON(status int, payload any) error {
	if status == 0 {
		status = http.StatusOK
	}
	if status < 200 || status > 599 {
		return fmt.Errorf("controller: invalid HTTP status code %d", status)
	}
	if status == http.StatusNoContent || status == http.StatusResetContent || status == http.StatusNotModified {
		if c.response == nil {
			c.response = cakehttp.NewResponse()
		}
		c.response.SetStatus(status)
		c.response.Header().Del("Content-Type")
		c.response.Header().Del("Content-Length")
		c.response.SetBody("")
		c.DisableAutoRender()
		return nil
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if c.response == nil {
		c.response = cakehttp.NewResponse()
	}
	c.response.SetStatus(status)
	c.response.Header().Del("Content-Length")
	c.response.Header().Set("Content-Type", "application/json; charset=UTF-8")
	c.response.SetBody(string(b))
	c.DisableAutoRender()
	return nil
}

// RespondJSONError writes a JSON error envelope {"error": message} with HTTP
// status code status and disables HTML auto-rendering. If status is 0,
// http.StatusInternalServerError is used. Status codes outside 400..599 return
// an error so error responses cannot silently emit 2xx/204 success statuses.
func (c *BaseController) RespondJSONError(status int, message string) error {
	if status == 0 {
		status = http.StatusInternalServerError
	}
	if status < 400 || status > 599 {
		return fmt.Errorf("controller: RespondJSONError requires a 4xx or 5xx status code, got %d", status)
	}
	if message == "" {
		message = http.StatusText(status)
		if message == "" {
			message = "Error"
		}
	}
	payload := map[string]any{"error": message}
	if c.request != nil {
		if reqID := cakehttp.RequestID(c.request.Context()); reqID != "" {
			payload["request_id"] = reqID
		}
	}
	return c.RespondJSON(status, payload)
}
