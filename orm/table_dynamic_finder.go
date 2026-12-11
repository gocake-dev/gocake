package orm

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/utility"
)

// ErrDynamicFinder is the error of a dynamic finder that cannot be built,
// CakePHP's BadMethodCallException from Table::_dynamicFinder: a method
// name that is not find…By…, fewer arguments than fields, or "And"
// mixed with "Or".
var ErrDynamicFinder = errors.New("orm: dynamic finder")

var (
	dynamicFinderName = regexp.MustCompile(`^find(?:\w+)?By`)
	dynamicFinderType = regexp.MustCompile(`^find_(\w+)_by_`)
	// dynamicFinderField is what a field part of the name must be once
	// underscored: a plain column of this table. PHP's method name is a
	// source identifier and cannot hold an operator, a dot or a call; a
	// Go string can, so anything else is refused before a query is built.
	dynamicFinderField = regexp.MustCompile(`^[a-z0-9_]+$`)
)

// FindBy starts a query from the name of one of CakePHP's magic finder
// methods, Table::__call routed to _dynamicFinder: Go has no __call, so
// the method name is a string. "findByUsername" finds through "all" with
// the condition Alias.username = args[0]; "findPublishedByAuthorId" goes
// through the finder named between find and By ("published"); fields
// joined by "And" are all required, fields joined by "Or" are
// alternatives, one argument per field in order. Arguments past the
// fields are ignored, as in CakePHP.
//
//	q := users.FindBy("findByUsernameOrEmail", login, login)
//
// The method name must come from code, never from request input: it names
// columns. Each field must underscore to a plain column name
// ([a-z0-9_]+), so operators, other tables' columns and function calls
// are refused. find('list') and find('threaded') are Query.List and
// Query.Threaded in gocake, not finders, so "findListBy…" and
// "findThreadedBy…" are refused too: write FindBy("findBy…", …).List(…).
//
// A name that is not find…By…, a field that is not a plain column name,
// too few arguments, or a mix of And and Or make the query's All, First
// and Count return ErrDynamicFinder.
func (t *Table[E]) FindBy(method string, args ...any) *Query[E] {
	if !dynamicFinderName.MatchString(method) {
		q := t.query()
		q.err = fmt.Errorf("%w: unknown method `%s` called on `%s`", ErrDynamicFinder, method, t.alias)
		return q
	}
	name := utility.Underscore(method)
	findType := "all"
	var fields string
	if m := dynamicFinderType.FindStringSubmatch(name); m != nil {
		fields = name[len(m[0]):]
		findType = utility.Variable(m[1])
		if findType == "list" || findType == "threaded" {
			q := t.query()
			q.err = fmt.Errorf("%w: `%s` is not a finder in gocake; use FindBy(\"findBy…\", …) and Query.%s", ErrDynamicFinder, method, strings.ToUpper(findType[:1])+findType[1:])
			return q
		}
	} else {
		// find_by_ is 8 characters.
		fields = name[min(len(name), len("find_by_")):]
	}
	hasOr := strings.Contains(fields, "_or_")
	hasAnd := strings.Contains(fields, "_and_")
	if hasOr && hasAnd {
		q := t.query()
		q.err = fmt.Errorf(`%w: cannot mix "and" & "or" in a magic finder; use find() instead`, ErrDynamicFinder)
		return q
	}
	names := []string{fields}
	conjunction := "AND"
	switch {
	case hasOr:
		names = strings.Split(fields, "_or_")
		conjunction = "OR"
	case hasAnd:
		names = strings.Split(fields, "_and_")
	}
	for _, n := range names {
		if !dynamicFinderField.MatchString(n) {
			q := t.query()
			q.err = fmt.Errorf("%w: `%s` in `%s` is not a column name", ErrDynamicFinder, n, method)
			return q
		}
	}
	if len(args) < len(names) {
		q := t.query()
		q.err = fmt.Errorf("%w: not enough arguments for magic finder; got %d required %d", ErrDynamicFinder, len(args), len(names))
		return q
	}
	cols := make([]string, len(names))
	for i, n := range names {
		cols[i] = t.AliasField(n)
	}
	values := args[:len(names)]
	// The conditions are built in the method name's order (a map would be
	// sorted); "Or" fields form one OR group, as PHP's ['OR' => [...]].
	conditions := func(expr, _ *database.QueryExpression) any {
		group := expr
		if conjunction == "OR" {
			group = database.NewQueryExpression(nil, expr.TypeMap(), "OR")
		}
		for i, c := range cols {
			group.Add(map[string]any{c: values[i]}, nil)
		}
		if group != expr {
			expr.Add(group, nil)
		}
		return expr
	}
	return t.query().Find(findType).Where(conditions)
}
