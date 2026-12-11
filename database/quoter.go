package database

import (
	"regexp"
	"strings"
)

// IdentifierQuoter quotes table and column names for one SQL dialect. It
// understands the identifier shapes the query builder produces: "name",
// "Table.name", "Table.*", "FUNC(arg)", "x AS alias" and "Table.long name".
type IdentifierQuoter struct {
	start, end string
	alias      *regexp.Regexp
}

// The patterns of IdentifierQuoter::quoteIdentifier. PCRE's \w under /u
// matches any Unicode letter or digit, so those patterns spell it out; the
// function pattern has no /u in CakePHP and stays ASCII.
const uw = `\p{L}\p{N}_`

var (
	reWord          = regexp.MustCompile(`^[` + uw + `-]+$`)
	reWordDotted    = regexp.MustCompile(`^[` + uw + `-]+\.[^ *]*$`)
	reWordDotStar   = regexp.MustCompile(`^[` + uw + `-]+\.\*$`)
	reFunction      = regexp.MustCompile(`^([\w-]+)\((.*)\)$`)
	reDistinct      = regexp.MustCompile(`(?i)^DISTINCT\s+(.+)$`)
	reDottedSpaces  = regexp.MustCompile(`^([` + uw + `-]+\.[` + uw + `][` + uw + `\s-]*[` + uw + `])(.*)`)
	reLeadingWord   = regexp.MustCompile(`^[` + uw + `\s-]*[` + uw + `-]+`)
	reAliasTemplate = `(?i)^([` + uw + `-]+(\.[` + uw + `\s-]+|\(.*\))*)\s+AS\s*([` + uw + `-]+|%s[` + uw + `-]+%s)$`
)

// NewIdentifierQuoter returns a quoter that wraps identifiers in start and end.
func NewIdentifierQuoter(start, end string) *IdentifierQuoter {
	pattern := strings.Replace(reAliasTemplate, "%s", regexp.QuoteMeta(start), 1)
	pattern = strings.Replace(pattern, "%s", regexp.QuoteMeta(end), 1)
	return &IdentifierQuoter{start: start, end: end, alias: regexp.MustCompile(pattern)}
}

// QuoteIdentifier quotes an identifier. Anything that is not a recognisable
// identifier (an expression, a placeholder) is returned unchanged.
//
// Quoting protects names that are reserved words; it is not an escape for
// untrusted input. Request input never becomes an identifier.
func (q *IdentifierQuoter) QuoteIdentifier(identifier string) string {
	identifier = strings.TrimSpace(identifier)
	if identifier == "*" || identifier == "" {
		return identifier
	}
	if reWord.MatchString(identifier) {
		return q.start + identifier + q.end
	}
	if reWordDotted.MatchString(identifier) {
		items := strings.Split(q.escape(identifier), ".")
		return q.start + strings.Join(items, q.end+"."+q.start) + q.end
	}
	if reWordDotStar.MatchString(identifier) {
		return q.start + strings.Replace(identifier, ".*", q.end+".*", 1)
	}
	if m := reFunction.FindStringSubmatch(identifier); m != nil {
		if d := reDistinct.FindStringSubmatch(m[2]); d != nil {
			return m[1] + "(DISTINCT " + q.QuoteIdentifier(d[1]) + ")"
		}
		return m[1] + "(" + q.QuoteIdentifier(m[2]) + ")"
	}
	if m := q.alias.FindStringSubmatch(identifier); m != nil {
		return q.QuoteIdentifier(m[1]) + " AS " + q.QuoteIdentifier(m[3])
	}
	if m := reDottedSpaces.FindStringSubmatch(identifier); m != nil {
		field := strings.Join(strings.Split(m[1], "."), q.end+"."+q.start)
		return q.start + field + q.end + m[2]
	}
	if reLeadingWord.MatchString(identifier) {
		return q.start + q.escape(identifier) + q.end
	}
	return identifier
}

// escape doubles the closing quote inside a name about to be wrapped, as
// SQL reads a quote within a quoted identifier, so that the name cannot
// close its quotes early (id"or(1=1)or"id stays one name). CakePHP wraps
// such a name as it is; gocake deviates (specs/database.md).
func (q *IdentifierQuoter) escape(name string) string {
	return strings.ReplaceAll(name, q.end, q.end+q.end)
}

// quoteExpression quotes the names one node of an expression tree holds,
// in place, IdentifierQuoter::quoteExpression: the field of a comparison,
// a BETWEEN, a tuple comparison and an ORDER BY clause, the plain fields
// of an ORDER BY list and an identifier. Text that is not a recognisable
// identifier, already quoted names included, is left as it is.
func quoteExpression(d Driver, e Expression) {
	switch x := e.(type) {
	case *ComparisonExpression:
		x.field = quoteField(d, x.field)
	case *DistinctComparisonExpression:
		x.field = quoteField(d, x.field)
	case *BetweenExpression:
		x.field = quoteField(d, x.field)
	case *TupleComparison:
		for i, f := range x.fields {
			x.fields[i] = quoteField(d, f)
		}
	case *OrderClauseExpression:
		x.field = quoteField(d, x.field)
	case *OrderByExpression:
		for i, p := range x.parts {
			switch p := p.(type) {
			case string:
				if !strings.Contains(p, " ") {
					x.parts[i] = d.QuoteIdentifier(p)
				}
			case orderEntry:
				p.field = d.QuoteIdentifier(p.field)
				x.parts[i] = p
			}
		}
	case *IdentifierExpression:
		x.identifier = d.QuoteIdentifier(x.identifier)
	}
}

// quoteField quotes a field that is a name; an Expression is quoted when
// the traversal reaches it.
func quoteField(d Driver, field any) any {
	if s, ok := field.(string); ok {
		return d.QuoteIdentifier(s)
	}
	return field
}
