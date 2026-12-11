package routing

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
)

// RedirectError stops route selection with a redirect response.
type RedirectError struct {
	Location string
	Status   int
	Headers  http.Header
}

func (e *RedirectError) Error() string   { return e.Location }
func (e *RedirectError) StatusCode() int { return e.Status }

// RedirectRoute redirects a matching request to a literal or reverse-routed URL.
type RedirectRoute struct {
	*Route
	collection *RouteCollection
	path       string
	target     *URLArray
}

// ContextParser is a route that parses with the request's URL context
// (its base and routing params). RouteCollection.ParseRequest calls
// ParseContext instead of Parse on a route that implements it; the
// built-in RedirectRoute does, so its Location keeps the request's base.
type ContextParser interface {
	ParseContext(path, method string, ctx MatchContext) (*Params, error)
}

// NewRedirectRoute builds the redirect route RouteBuilder.Redirect
// connects, from the defaults a RouteClass receives: a "redirect" default
// is a literal target (a string URL), any other defaults are the routing
// array reverse-routed through c. A custom RedirectClass can wrap it.
func NewRedirectRoute(c *RouteCollection, template string, defaults map[string]string, opts RouteOptions) (*RedirectRoute, error) {
	r, err := NewRoute(template, defaults, opts)
	if err != nil {
		return nil, err
	}
	rr := &RedirectRoute{Route: r, collection: c}
	if path, ok := defaults["redirect"]; ok {
		rr.path = path
	} else {
		rr.target = redirectURL(defaults, URLArray{})
	}
	return rr, nil
}

// redirectURL is the redirect target: base (the caller's URLArray, with
// its query, passed arguments and other non-default keys) with the
// connected route's defaults, which carry the scope's params. A plugin
// of "" is CakePHP's `'plugin' => null`, which leaves the request's out.
func redirectURL(defaults map[string]string, base URLArray) *URLArray {
	u := base
	u.Named = maps.Clone(base.Named)
	if u.Named == nil {
		u.Named = map[string]string{}
	}
	u.Pass = slices.Clone(base.Pass)
	u.Query = slices.Clone(base.Query)
	u.Methods = slices.Clone(base.Methods)
	fields := u.routingFields()
	for key, v := range defaults {
		if f := fields[key]; f != nil {
			*f = v
		} else {
			u.Named[key] = v
		}
	}
	if u.Plugin == "" {
		u.NoPlugin = true
	}
	return &u
}

// Redirect connects a redirect to a string, URLArray or map of route
// defaults, RouteBuilder::redirect. The route class (RedirectClass, or
// NewRedirectRoute) receives {"redirect": url} for a string and the
// routing array for the others, with the scope's params added; a
// URLArray's passed arguments, query and other non-default keys reach
// only the built-in class. A non-nil Persist slice forwards passed
// arguments and the named parameters it lists.
func (b *RouteBuilder) Redirect(template string, target any, opts RouteOptions) RouteParser {
	var defaults map[string]string
	var base URLArray
	switch v := target.(type) {
	case string:
		defaults = map[string]string{"redirect": v}
	case map[string]string:
		defaults = v
	case URLArray:
		base = v
		defaults = maps.Clone(v.Named)
		if defaults == nil {
			defaults = map[string]string{}
		}
		for key, field := range v.routingFields() {
			if *field != "" {
				defaults[key] = *field
			}
		}
	default:
		panic(fmt.Errorf("%w: unsupported redirect destination %T", ErrInvalidRoute, target))
	}
	class := opts.RedirectClass
	if class == nil {
		class = func(t string, d map[string]string, o RouteOptions) (RouteParser, error) {
			r, err := NewRedirectRoute(b.collection, t, d, o)
			if err != nil {
				return nil, err
			}
			if r.target != nil {
				r.target = redirectURL(d, base)
			}
			return r, nil
		}
	}
	return b.connect(template, defaults, opts, class)
}

func (u *URLArray) routingFields() map[string]*string {
	return map[string]*string{"controller": &u.Controller, "plugin": &u.Plugin, "action": &u.Action, "prefix": &u.Prefix, "_ext": &u.Ext}
}

// SetStatus configures the redirect response code.
func (r *RedirectRoute) SetStatus(status int) *RedirectRoute { r.opts.Status = status; return r }

// Match excludes redirects from reverse routing.
func (r *RedirectRoute) Match(URLArray, MatchContext) (string, bool) { return "", false }

// Parse redirects successful matches and lets other paths fall through.
func (r *RedirectRoute) Parse(path, method string) (*Params, error) {
	return r.ParseContext(path, method, MatchContext{})
}

// ParseContext redirects a successful match, writing the context's base
// before a reverse-routed target.
func (r *RedirectRoute) ParseContext(path, method string, ctx MatchContext) (*Params, error) {
	p, err := r.Route.Parse(path, method)
	if p == nil || err != nil {
		return p, err
	}
	var location string
	if r.target != nil {
		u := *r.target
		if r.opts.Persist != nil {
			if u.Pass == nil {
				u.Pass = p.Pass
			}
			u.Named = maps.Clone(u.Named)
			if u.Named == nil {
				u.Named = map[string]string{}
			}
			fields := u.routingFields()
			for _, key := range r.opts.Persist {
				if v, ok := p.Get(key); ok {
					if f := fields[key]; f != nil {
						*f = v
					} else {
						u.Named[key] = v
					}
				}
			}
		}
		u.Full = true
		location, err = r.collection.URL(u, ctx)
		if err != nil {
			return nil, err
		}
	} else {
		location = ctx.StringURL(r.path, true)
	}
	status := r.opts.Status
	if status < 300 || status >= 400 {
		status = http.StatusMovedPermanently
	}
	return nil, &RedirectError{Location: location, Status: status}
}
