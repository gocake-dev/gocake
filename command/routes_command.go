package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/routing"
)

// RoutesCommand lists the application's routes as a table (`cake
// routes`), then the routes that may collide: the same template for the
// same HTTP method, or for any method and a specific one. It ports
// CakePHP's RoutesCommand.
type RoutesCommand struct {
	Command
	routes *routing.RouteCollection
}

// NewRoutesCommand returns the command listing routes, the collection the
// application's routes were connected to.
func NewRoutesCommand(routes *routing.RouteCollection) *RoutesCommand {
	return &RoutesCommand{routes: routes}
}

// Description describes the command in the help listing.
func (c *RoutesCommand) Description() string {
	return "Get the list of routes connected in this application."
}

// BuildOptionParser defines --sort and --with-middlewares.
func (c *RoutesCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).AddOptions(
		console.OptionConfig{
			Name: "sort", Short: "s", Boolean: true, Help: "Sorts alphabetically by route name A-Z",
		},
		console.OptionConfig{
			Name: "with-middlewares", Short: "m", Boolean: true, Help: "Show route specific middlewares",
		},
	)
}

// Execute prints the routes. With --with-middlewares or --verbose a
// Middlewares column is included; with --verbose a Defaults column shows each
// route's defaults as JSON; with --sort the rows are ordered by name,
// ignoring case.
func (c *RoutesCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	verbose, _ := args.BooleanOption("verbose")
	withMiddlewares, _ := args.BooleanOption("with-middlewares")
	sorted, _ := args.BooleanOption("sort")
	showMiddlewares := withMiddlewares || verbose

	header := []string{"Route name", "URI template", "Plugin", "Prefix", "Controller", "Action", "Method(s)"}
	if showMiddlewares {
		header = append(header, "Middlewares")
	}
	if verbose {
		header = append(header, "Defaults")
	}

	routes := c.routes.Routes()
	rows := make([][]string, 0, len(routes)+1)
	for _, r := range routes {
		row := routeRow(r)
		if showMiddlewares {
			row = append(row, strings.Join(r.Middleware(), ", "))
		}
		if verbose {
			defaults, err := defaultsJSON(r)
			if err != nil {
				return console.CodeError, err
			}
			row = append(row, defaults)
		}
		rows = append(rows, row)
	}
	if sorted {
		sortRowsByName(rows)
	}
	if err := console.NewTableHelper(io).Output(append([][]string{header}, rows...)); err != nil {
		return console.CodeError, err
	}
	io.Out()

	var duplicates [][]string
	for _, r := range routeCollisions(routes) {
		duplicates = append(duplicates, routeRow(r))
	}
	if len(duplicates) > 0 {
		io.Warning("The following possible route collisions were detected.")
		if err := console.NewTableHelper(io).Output(append([][]string{header}, duplicates...)); err != nil {
			return console.CodeError, err
		}
		io.Out()
	}
	return console.CodeSuccess, nil
}

// routeCollisions returns routes that share a URI template and overlap in HTTP
// methods (same method, or any-method alongside another route on the same URI).
func routeCollisions(routes []routing.RouteParser) []routing.RouteParser {
	// counter[template][method] counts the routes per template and method;
	// "" is a route for any method.
	counter := map[string]map[string]int{}
	for _, r := range routes {
		if counter[r.Template()] == nil {
			counter[r.Template()] = map[string]int{}
		}
		for _, m := range routeMethods(r) {
			counter[r.Template()][m]++
		}
	}
	var collisions []routing.RouteParser
	for _, r := range routes {
		counts := counter[r.Template()]
		for _, m := range routeMethods(r) {
			_, anyMethod := counts[""]
			if counts[m] > 1 || (m == "" && len(counts) > 1) || (m != "" && anyMethod) {
				collisions = append(collisions, r)
				break
			}
		}
	}
	return collisions
}

// RoutesCheckCommand parses a URL string against a RouteCollection and prints
// the matched route name and parameters, or redirect target, porting CakePHP's
// RoutesCheckCommand (`cake routes check <url>`).
type RoutesCheckCommand struct {
	Command
	routes *routing.RouteCollection
}

// NewRoutesCheckCommand returns a RoutesCheckCommand checking URLs against routes.
func NewRoutesCheckCommand(routes *routing.RouteCollection) *RoutesCheckCommand {
	return &RoutesCheckCommand{routes: routes}
}

// Description describes the command in the help listing.
func (c *RoutesCheckCommand) Description() string {
	return "Check a URL string against the routes."
}

// BuildOptionParser defines the required `url` argument.
func (c *RoutesCheckCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description() + "\n\nWill output the routing parameters the route resolves to.").
		AddArgument(console.ArgumentConfig{
			Name:     "url",
			Help:     "The URL to check.",
			Required: true,
		})
}

// Execute parses the url argument and renders the result table.
func (c *RoutesCheckCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	rawURL, err := args.Argument("url")
	if err != nil {
		return console.CodeError, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		io.Warning(fmt.Sprintf("'%s' did not match any routes.", rawURL))
		io.Out()
		return console.CodeError, nil
	}
	req := cakehttp.NewServerRequest(httpReq)
	parsed, err := c.routes.ParseRequest(req)
	if err != nil {
		if redir, ok := errors.AsType[*routing.RedirectError](err); ok {
			out := [][]string{
				{"URI template", "Redirect"},
				{rawURL, redir.Location},
			}
			if tblErr := console.NewTableHelper(io).Output(out); tblErr != nil {
				return console.CodeError, tblErr
			}
			io.Out()
			return console.CodeSuccess, nil
		}
		io.Warning(fmt.Sprintf("'%s' did not match any routes.", rawURL))
		io.Out()
		return console.CodeError, nil
	}

	name := parsed.Named["_name"]
	if name == "" && parsed.Route != nil {
		name = parsed.Route.Name()
	}
	jsonStr, err := parsedParamsJSON(parsed)
	if err != nil {
		return console.CodeError, err
	}
	out := [][]string{
		{"Route name", "URI template", "Defaults"},
		{name, rawURL, jsonStr},
	}
	if err := console.NewTableHelper(io).Output(out); err != nil {
		return console.CodeError, err
	}
	io.Out()
	return console.CodeSuccess, nil
}

func parsedParamsJSON(p *routing.Params) (string, error) {
	m := map[string]any{}
	for k, v := range p.Named {
		m[k] = v
	}
	if p.Controller != "" {
		m["controller"] = p.Controller
	}
	if p.Action != "" {
		m["action"] = p.Action
	}
	if p.Plugin != "" {
		m["plugin"] = p.Plugin
	} else {
		m["plugin"] = nil
	}
	if p.Prefix != "" {
		m["prefix"] = p.Prefix
	}
	if p.Ext != "" {
		m["_ext"] = p.Ext
	}
	if len(p.Middleware) > 0 {
		m["_middleware"] = p.Middleware
	}
	pass := p.Pass
	if pass == nil {
		pass = []string{}
	}
	m["pass"] = pass

	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// RoutesGenerateCommand reverse-routes key:value CLI arguments against a
// RouteCollection (`cake routes generate controller:Articles action:view 2`),
// porting CakePHP's RoutesGenerateCommand.
type RoutesGenerateCommand struct {
	Command
	routes *routing.RouteCollection
}

// NewRoutesGenerateCommand returns a RoutesGenerateCommand generating URLs from routes.
func NewRoutesGenerateCommand(routes *routing.RouteCollection) *RoutesGenerateCommand {
	return &RoutesGenerateCommand{routes: routes}
}

// Description describes the command in the help listing.
func (c *RoutesGenerateCommand) Description() string {
	return "Check a routing array against the routes."
}

// BuildOptionParser sets the command description and usage notes.
func (c *RoutesGenerateCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(
		c.Description() + "\n\n" +
			"Will output the URL if there is a match.\n\n" +
			"Routing parameters should be supplied in a key:value format. " +
			"For example `controller:Articles action:view 2`",
	)
}

// Execute builds a routing.URLArray from positional key:value arguments and
// prints the generated URL.
func (c *RoutesGenerateCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	urlArr := splitRouteArgs(args.Arguments())
	generated, err := c.routes.URL(urlArr, routing.MatchContext{})
	if err != nil {
		io.Warning("The provided parameters do not match any routes.")
		io.Out()
		return console.CodeError, nil
	}
	io.Out("> " + generated)
	io.Out()
	return console.CodeSuccess, nil
}

func splitRouteArgs(raw []any) routing.URLArray {
	var u routing.URLArray
	for _, item := range raw {
		arg, ok := item.(string)
		if !ok {
			arg = fmt.Sprint(item)
		}
		key, val, hasColon := strings.Cut(arg, ":")
		if !hasColon {
			u.Pass = append(u.Pass, arg)
			continue
		}
		switch key {
		case "controller":
			u.Controller = val
		case "action":
			u.Action = val
		case "plugin":
			if val == "false" || val == "" {
				u.NoPlugin = true
			} else {
				u.Plugin = val
			}
		case "prefix":
			if val == "false" || val == "" {
				u.NoPrefix = true
			} else {
				u.Prefix = val
			}
		case "_name":
			u.Name = val
		case "_ext":
			u.Ext = val
		case "_host":
			u.Host = val
		case "_scheme":
			u.Scheme = val
		case "_port":
			if port, err := strconv.Atoi(val); err == nil {
				u.Port = port
			}
		case "_base":
			if val == "false" {
				u.NoBase = true
			} else {
				u.Base = val
			}
		case "_https":
			b := val == "true"
			u.HTTPS = &b
		case "_full":
			u.Full = val == "true"
		case "_method":
			u.Methods = append(u.Methods, val)
		case "#":
			u.Fragment = val
		default:
			if u.Named == nil {
				u.Named = map[string]string{}
			}
			u.Named[key] = val
		}
	}
	return u
}

// routeRow is a route's name, template, plugin, prefix, controller, action
// and methods.
func routeRow(r routing.RouteParser) []string {
	d := r.Defaults()
	return []string{
		r.Name(), r.Template(), d["plugin"], d["prefix"], d["controller"], d["action"],
		strings.Join(r.Methods(), ", "),
	}
}

// routeMethods are the methods a route is restricted to, or [""] for a
// route that accepts any method.
func routeMethods(r routing.RouteParser) []string {
	if m := r.Methods(); len(m) > 0 {
		return m
	}
	return []string{""}
}

// defaultsJSON is a route's defaults as CakePHP prints them: keys sorted,
// the methods under `_method`, and an empty plugin as null.
func defaultsJSON(r routing.RouteParser) (string, error) {
	defaults := map[string]any{}
	for k, v := range r.Defaults() {
		defaults[k] = v
	}
	if p, ok := defaults["plugin"]; !ok || p == "" {
		defaults["plugin"] = nil
	}
	switch m := r.Methods(); len(m) {
	case 0:
	case 1:
		defaults["_method"] = m[0]
	default:
		defaults["_method"] = m
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(defaults); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// sortRowsByName orders rows by their first cell, ignoring ASCII case
// (PHP's strcasecmp), keeping equal names in their order.
func sortRowsByName(rows [][]string) {
	slices.SortStableFunc(rows, func(a, b []string) int {
		return strings.Compare(asciiLower(a[0]), asciiLower(b[0]))
	})
}

// asciiLower lower-cases the ASCII letters of s only, as strcasecmp does.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}
