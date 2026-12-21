package scaffold

import (
	"net/url"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
)

// linker reverse routes the actions of one controller with URLFor: u
// holds the controller and its prefix. The zero linker, for a controller
// no route reaches, links nowhere.
type linker struct {
	req *cakehttp.ServerRequest
	u   routing.URLArray
}

// url is the path of the action with the passed arguments, Router::url
// with array('controller' => ..., 'action' => ..., ...); "" when no route
// matches.
func (l linker) url(action string, pass ...string) string {
	out, _ := l.urlE(action, pass...)
	return out
}

// urlE preserves routing errors when preparing records. A zero linker
// deliberately omits links to controllers without routes.
func (l linker) urlE(action string, pass ...string) (string, error) {
	if l.req == nil {
		return "", nil
	}
	u := l.u
	u.Action, u.Pass = action, pass
	return routing.URLFor(l.req, u)
}

// selfLinker links to the scaffolded controller itself, under the current
// prefix as array('action' => ...) does. No route to its index is an
// error, as CakePHP's MissingRouteException.
func selfLinker(c *controller.BaseController) (linker, string, error) {
	l := linker{req: c.Request(), u: routing.URLArray{Controller: c.Name()}}
	u := l.u
	u.Action = "index"
	index, err := routing.URLFor(l.req, u)
	return l, index, err
}

// targetLinker links to the controller named name, of plugin ("" for
// the application), of an associated table: under its prefix in Scaffold.Prefixes, otherwise under the current
// prefix (CakePHP 2's Router::url persists it) or, when no route is
// there, under none. The first whose index a route reaches is taken.
func (s *Scaffold[E]) targetLinker(req *cakehttp.ServerRequest, plugin, name string) linker {
	var candidates []routing.URLArray
	if prefix, ok := s.Prefixes[name]; ok {
		candidates = append(candidates, routing.URLArray{Plugin: plugin, Controller: name, Prefix: prefix, NoPrefix: prefix == ""})
	} else {
		candidates = append(candidates, routing.URLArray{Plugin: plugin, Controller: name}, routing.URLArray{Plugin: plugin, Controller: name, NoPrefix: true})
	}
	for _, u := range candidates {
		if l := (linker{req: req, u: u}); l.url("index") != "" {
			return l
		}
	}
	return linker{}
}

// AssociatedLink is a pair of links the pages offer for each table the
// scaffolded one is associated with: its list and its add form.
type AssociatedLink struct {
	ListTitle, ListURL, NewTitle, NewURL string
}

// associatedLinks are the "List <Controller>" and "New <Alias>" links of
// the actions menu, one pair per target controller other than c's own
// that a route reaches. When parentKey is non-empty (on view pages),
// hasOne and hasMany New links carry ?<fk>=<parentKey>.
func associatedLinks(c *controller.BaseController, assocs []association) []AssociatedLink {
	return associatedLinksFor(c, assocs, "")
}

func associatedLinksFor(c *controller.BaseController, assocs []association, parentKey string) []AssociatedLink {
	var out []AssociatedLink
	done := map[string]bool{utility.Underscore(c.Name()): true}
	for _, a := range assocs {
		if done[a.info.Controller] || a.info.URL == "" {
			continue
		}
		done[a.info.Controller] = true
		addURL := a.info.AddURL
		if parentKey != "" && addURL != "" && (a.Type() == orm.OneToOne || a.Type() == orm.OneToMany) {
			addURL = appendQueryParam(addURL, a.info.ForeignKey, parentKey)
		}
		out = append(out, AssociatedLink{
			ListTitle: "List " + utility.Humanize(a.info.Controller, "_"), ListURL: a.info.URL,
			NewTitle: "New " + utility.Humanize(utility.Underscore(utility.Singularize(a.info.Alias)), "_"), NewURL: addURL,
		})
	}
	return out
}

func appendQueryParam(rawURL, key, value string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
	return u.String()
}
