package controller

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/event"
)

// CheckHttpCacheComponent inspects HTTP caching headers (Etag / If-None-Match
// and Last-Modified / If-Modified-Since) before rendering, CakePHP's
// CheckHttpCacheComponent. When the response has not been modified, it turns
// the response into 304 Not Modified and stops the Controller.beforeRender
// event so rendering is skipped.
type CheckHttpCacheComponent struct {
	BaseComponent
}

// NewCheckHttpCacheComponent creates a CheckHttpCacheComponent bound to
// registry.
func NewCheckHttpCacheComponent(registry *ComponentRegistry, config map[string]any) (*CheckHttpCacheComponent, error) {
	c := &CheckHttpCacheComponent{}
	if err := c.Init(c, registry, nil, config, nil); err != nil {
		return nil, err
	}
	return c, nil
}

// BeforeRender checks whether the controller's response is not modified
// relative to the request's conditional headers and, if so, converts the
// response to 304 Not Modified and stops event propagation.
func (c *CheckHttpCacheComponent) BeforeRender(_ context.Context, e *event.Event) error {
	ctrl := c.Controller()
	if ctrl == nil {
		if sub, ok := e.Subject().(Controller); ok {
			ctrl = sub
		}
	}
	if ctrl == nil {
		return nil
	}
	b := ctrl.baseController()
	req := b.Request()
	resp := b.Response()
	if req == nil || resp == nil {
		return nil
	}
	if !responseNotModified(resp, req) {
		return nil
	}
	markNotModified(resp)
	e.StopPropagation()
	return nil
}

// responseNotModified ports CakePHP's Response::isNotModified.
func responseNotModified(resp *cakehttp.Response, req *cakehttp.ServerRequest) bool {
	var etagMatched *bool
	rawNoneMatch := strings.TrimSpace(req.HeaderLine("If-None-Match"))
	responseTag := resp.Header().Get("Etag")
	if responseTag != "" && rawNoneMatch != "" {
		etags := splitTrimNonEmpty(rawNoneMatch)
		if len(etags) > 0 {
			opaqueResp := strings.TrimPrefix(responseTag, "W/")
			matched := slices.Contains(etags, "*")
			if !matched {
				for _, tag := range etags {
					if strings.TrimPrefix(tag, "W/") == opaqueResp {
						matched = true
						break
					}
				}
			}
			etagMatched = &matched
		}
	}

	var timeMatched *bool
	modifiedSince := strings.TrimSpace(req.HeaderLine("If-Modified-Since"))
	lastModified := strings.TrimSpace(resp.Header().Get("Last-Modified"))
	if modifiedSince != "" && lastModified != "" {
		if since, ok := parseHTTPDate(modifiedSince); ok {
			if mod, ok := parseHTTPDate(lastModified); ok {
				matched := !mod.After(since)
				timeMatched = &matched
			}
		}
	}

	if etagMatched == nil && timeMatched == nil {
		return false
	}
	if etagMatched != nil && !*etagMatched {
		return false
	}
	if timeMatched != nil && !*timeMatched {
		return false
	}
	return true
}

// markNotModified ports CakePHP's Response::withNotModified in place.
func markNotModified(resp *cakehttp.Response) {
	resp.SetStatus(http.StatusNotModified)
	resp.SetBody("")
	h := resp.Header()
	for _, name := range []string{
		"Allow",
		"Content-Encoding",
		"Content-Language",
		"Content-Length",
		"Content-MD5",
		"Content-Type",
		"Last-Modified",
	} {
		h.Del(name)
	}
}

func splitTrimNonEmpty(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func parseHTTPDate(s string) (time.Time, bool) {
	if t, err := http.ParseTime(s); err == nil {
		return t, true
	}
	for _, layout := range []string{
		"2006-01-02 15:04:05",
		time.RFC3339,
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
