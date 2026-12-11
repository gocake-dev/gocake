package routing

import (
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
)

// ReverseToArray converts dispatch parameters into a URL, removing route bookkeeping and duplicated passes.
func (c *RouteCollection) ReverseToArray(p *Params) URLArray {
	var query []QueryParam
	for _, key := range slices.Sorted(maps.Keys(p.Query)) {
		for _, value := range p.Query[key] {
			query = append(query, QueryParam{key, value})
		}
	}
	return c.reverseParams(p, p.Route, query)
}

// ReverseRequestToArray takes its query (in request order) and matched route from the request.
func (c *RouteCollection) ReverseRequestToArray(req *cakehttp.ServerRequest) URLArray {
	p, ok := RequestParams(req)
	if !ok {
		p = &Params{}
	}
	v, _ := req.Attribute(RouteAttribute)
	r, _ := v.(RouteParser)
	if r == nil {
		r = p.Route
	}
	return c.reverseParams(p, r, orderedRequestQuery(req))
}

func orderedRequestQuery(req *cakehttp.ServerRequest) []QueryParam {
	query := req.Query()
	if len(query) == 0 {
		return nil
	}
	remaining := make(map[string][]string, len(query))
	for k, vs := range query {
		remaining[k] = slices.Clone(vs)
	}
	var out []QueryParam
	if hr := req.HTTPRequest(); hr != nil && hr.URL != nil && hr.URL.RawQuery != "" {
		raw := hr.URL.RawQuery
		for raw != "" {
			var part string
			part, raw, _ = strings.Cut(raw, "&")
			if part == "" {
				continue
			}
			k, v, _ := strings.Cut(part, "=")
			key, err := url.QueryUnescape(k)
			if err != nil {
				continue
			}
			val, err := url.QueryUnescape(v)
			if err != nil {
				continue
			}
			vs := remaining[key]
			if idx := slices.Index(vs, val); idx >= 0 {
				out = append(out, QueryParam{Key: key, Value: val})
				vs = slices.Delete(vs, idx, idx+1)
				if len(vs) == 0 {
					delete(remaining, key)
				} else {
					remaining[key] = vs
				}
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(remaining)) {
		for _, value := range remaining[key] {
			out = append(out, QueryParam{Key: key, Value: value})
		}
	}
	return out
}

func (c *RouteCollection) reverseParams(p *Params, r RouteParser, query []QueryParam) URLArray {
	if r == nil && p.MatchedRoute != "" {
		for _, candidate := range c.routes {
			if candidate.Template() == p.MatchedRoute {
				r = candidate
				break
			}
		}
	}
	pass := p.Pass
	if r != nil {
		pass = pass[min(len(pass), len(r.Options().Pass)):]
	}
	u := URLArray{Plugin: p.Plugin, NoPlugin: p.Plugin == "", Prefix: p.Prefix, Controller: p.Controller, Action: p.Action, Named: maps.Clone(p.Named), Pass: slices.Clone(pass), Ext: p.Ext, Query: query}
	delete(u.Named, "_name")
	return u
}

// Reverse generates a URL from parsed dispatch parameters.
func (c *RouteCollection) Reverse(p *Params, full bool, ctx MatchContext) (string, error) {
	u := c.ReverseToArray(p)
	u.Full = full
	return c.URL(u, ctx)
}

// ReverseRequest generates a URL using the request's query, dispatch parameters and base path.
func (c *RouteCollection) ReverseRequest(req *cakehttp.ServerRequest, full bool) (string, error) {
	u := c.ReverseRequestToArray(req)
	u.Full = full
	return c.URL(u, RequestContext(req))
}
