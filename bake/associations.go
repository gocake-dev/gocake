package bake

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/utility"
)

var foreignKeyColumn = regexp.MustCompile(`^.+_id$`)

// associations finds the associations of the table m, ModelCommand's
// getAssociations: belongsTo, then hasOne, hasMany and belongsToMany,
// with aliases made unique.
func (s *Scanner) associations(ctx context.Context, m *Model, info *tableInfo, tables []string) ([]Association, error) {
	assocs := s.findBelongsTo(m, info, tables)
	others := map[string]*tableInfo{}
	for _, other := range tables {
		if isPossibleBelongsToManyRelation(m.Table, other, tables) {
			continue
		}
		oi, err := s.describe(ctx, other)
		if err != nil {
			return nil, err
		}
		others[other] = oi
	}
	assocs = append(assocs, findHasOne(m, tables, others)...)
	assocs = append(assocs, findHasMany(m, tables, others)...)
	assocs = append(assocs, findBelongsToMany(m, tables)...)
	assocs = ensureAliasUniqueness(assocs)
	for i := range assocs {
		a := &assocs[i]
		a.Self = a.Target == m.Alias
		entity := utility.Singularize(a.Target)
		switch a.Kind {
		case BelongsTo, HasOne:
			a.Property = utility.Underscore(utility.Singularize(a.Alias))
			a.GoType = "*" + entity
		default:
			a.Property = utility.Underscore(a.Alias)
			a.GoType = "[]" + entity
		}
		a.Field = entityField(a.Property)
	}
	return assocs, nil
}

// findBelongsTo is ModelCommand::findBelongsTo: a column named *_id (not
// the whole primary key) belongs to the table its name gives, if that
// table exists, or else to the table a foreign key constraint names;
// parent_id belongs to the table itself.
func (s *Scanner) findBelongsTo(m *Model, info *tableInfo, tables []string) []Association {
	var out []Association
	for _, c := range info.columns {
		field := c.Name
		if !foreignKeyColumn.MatchString(field) || m.PrimaryKey == field {
			continue
		}
		if field == "parent_id" {
			out = append(out, Association{Kind: BelongsTo, Alias: "Parent" + m.Alias, Target: m.Alias, ForeignKey: field})
			continue
		}
		alias := modelNameFromKey(field)
		if alias == m.Alias && info.referencedBy(field) == "" {
			continue
		}
		target := alias
		if !slices.Contains(tables, utility.Tableize(alias)) {
			found := info.referencedBy(field)
			if found == "" {
				continue
			}
			target = utility.Camelize(found, "_")
		}
		out = append(out, Association{Kind: BelongsTo, Alias: alias, Target: target, ForeignKey: field})
	}
	return out
}

// isPossibleBelongsToManyRelation reports whether target is a join table
// between source and another table, ModelCommand's method of that name.
func isPossibleBelongsToManyRelation(source, target string, tables []string) bool {
	pattern := regexp.MustCompile("^" + regexp.QuoteMeta(source) + "_|_" + regexp.QuoteMeta(source) + "$")
	if !pattern.MatchString(target) {
		return false
	}
	return slices.Contains(tables, pattern.ReplaceAllString(target, ""))
}

// findHasOne is ModelCommand::findHasOne: another table whose column
// <singular table>_id has a unique constraint of its own.
func findHasOne(m *Model, tables []string, others map[string]*tableInfo) []Association {
	key := modelKey(m.Table)
	var out []Association
	for _, other := range tables {
		oi, ok := others[other]
		if !ok || other == m.Table {
			continue
		}
		for _, c := range oi.columns {
			if c.Name == key && c.Name != m.PrimaryKey && oi.hasUniqueConstraintFor(c.Name) {
				alias := utility.Camelize(other, "_")
				out = append(out, Association{Kind: HasOne, Alias: alias, Target: alias, ForeignKey: c.Name})
			}
		}
	}
	return out
}

// findHasMany is ModelCommand::findHasMany: another table with a column
// <singular table>_id that is not unique, and the table's own parent_id
// (ChildX).
func findHasMany(m *Model, tables []string, others map[string]*tableInfo) []Association {
	key := modelKey(m.Table)
	var out []Association
	for _, other := range tables {
		oi, ok := others[other]
		if !ok {
			continue
		}
		for _, c := range oi.columns {
			switch {
			case other != m.Table && c.Name != m.PrimaryKey && c.Name == key && !oi.hasUniqueConstraintFor(c.Name):
				alias := utility.Camelize(other, "_")
				out = append(out, Association{Kind: HasMany, Alias: alias, Target: alias, ForeignKey: c.Name})
			case other == m.Table && c.Name == "parent_id":
				out = append(out, Association{Kind: HasMany, Alias: "Child" + m.Alias, Target: m.Alias, ForeignKey: c.Name})
			}
		}
	}
	return out
}

// findBelongsToMany is ModelCommand::findBelongsToMany: a table named
// <table>_<other> or <other>_<table>, where <other> is a table too, joins
// the two.
func findBelongsToMany(m *Model, tables []string) []Association {
	key := modelKey(m.Table)
	var out []Association
	for _, other := range tables {
		var assocTable string
		if strings.Contains(other, m.Table+"_") {
			// PHP takes the rest after the length of "<table>_", wherever
			// the name was found.
			assocTable = other[len(m.Table+"_"):]
		} else if i := strings.Index(other, "_"+m.Table); i >= 0 {
			assocTable = other[:i]
		}
		if assocTable == "" || !slices.Contains(tables, assocTable) {
			continue
		}
		alias := utility.Camelize(assocTable, "_")
		out = append(out, Association{
			Kind: BelongsToMany, Alias: alias, Target: alias,
			ForeignKey: key, TargetForeignKey: modelKey(alias), JoinTable: other,
		})
	}
	return out
}

// ensureAliasUniqueness renames an association whose alias is taken
// after its foreign key, ModelCommand::ensureAliasUniqueness.
func ensureAliasUniqueness(assocs []Association) []Association {
	var existing []string
	for i := range assocs {
		alias := assocs[i].Alias
		if slices.Contains(existing, alias) {
			alias = modelNameFromKey(assocs[i].ForeignKey)
		}
		existing = append(existing, alias)
		assocs[i].Alias = alias
	}
	return assocs
}

// validation is ModelCommand::getValidation: the rules of each column but
// the primary key, from fieldValidation.
func validation(info *tableInfo, m *Model) []FieldValidation {
	var out []FieldValidation
	for _, c := range m.Columns {
		if c.Name == m.PrimaryKey {
			continue
		}
		if rules := fieldValidation(c); len(rules) > 0 {
			out = append(out, FieldValidation{Field: c.Name, Rules: rules})
		}
	}
	return out
}

// fieldValidation derives Validator rules from schema metadata: email,
// integer/float/decimal (enforcing column scale via MaxDecimalPlaces when
// known), boolean, date, time, datetime/timestamp, uuid, and string max
// length. NOT NULL columns without a default (including foreign keys)
// require presence on create and are non-empty; nullable columns allow
// empty strings so forms can clear them to NULL.
func fieldValidation(c Column) []ValidationRule {
	if slices.Contains([]string{"lft", "rght", "created", "modified", "updated"}, c.Name) {
		return nil
	}
	var rules []ValidationRule
	add := func(method string, args ...string) { rules = append(rules, ValidationRule{Method: method, Args: args}) }
	switch {
	case c.Name == "email":
		add("Email")
	case slices.Contains([]string{schema.TypeTinyInteger, schema.TypeSmallInteger, schema.TypeInteger, schema.TypeBigInteger}, c.Type):
		add("Integer")
		if c.Unsigned {
			add("GreaterThanOrEqual", "0")
		}
	case c.Type == schema.TypeFloat:
		add("Numeric")
		if c.Unsigned {
			add("GreaterThanOrEqual", "0")
		}
	case c.Type == schema.TypeDecimal:
		if c.Precision != nil && *c.Precision > 0 {
			add("MaxDecimalPlaces", strconv.Itoa(*c.Precision))
		} else {
			add("Decimal", "validation.AnyPlaces")
		}
		if c.Unsigned {
			add("GreaterThanOrEqual", "0")
		}
	case c.Type == schema.TypeBoolean:
		add("Boolean")
	case c.Type == schema.TypeDate:
		add("Date", "nil")
	case c.Type == schema.TypeTime:
		add("Time")
	case slices.Contains([]string{
		schema.TypeDatetime, schema.TypeDatetimeFractional,
		schema.TypeTimestamp, schema.TypeTimestampFractional, schema.TypeTimestampTimezone,
	}, c.Type):
		add("DateTime", "[]string{validation.DateTimeISO8601}")
	case c.Type == schema.TypeUUID:
		add("UUID")
	case slices.Contains([]string{schema.TypeChar, schema.TypeString, schema.TypeText}, c.Type):
		if c.Length != nil && *c.Length > 0 {
			add("MaxLength", strconv.Itoa(*c.Length))
		}
	}
	if c.Null != nil && *c.Null {
		add("AllowEmptyString")
	} else {
		if c.Default == nil || c.Default == false {
			add("RequirePresence", "validation.On(validation.OnCreate)")
		}
		add("NotEmptyString")
	}
	return rules
}

// rules is ModelCommand::getRules: isUnique for username and login (and
// email on Users and Accounts) without a unique constraint, then one per
// unique constraint, then existsIn per belongsTo. gocake's isUnique always
// allows several nulls, as CakePHP's does on every driver but SQL Server.
func rules(info *tableInfo, m *Model) []Rule {
	var unique []Rule
	var uniqueColumns []string
	for _, ix := range info.indexes {
		if ix.Type != schema.ConstraintUnique {
			continue
		}
		uniqueColumns = append(uniqueColumns, ix.Columns...)
		r := Rule{Name: "isUnique", Fields: ix.Columns}
		if n := len(ix.Columns); n > 1 {
			r.Message = "This combination of " + strings.Join(ix.Columns[:n-1], ", ") + " and " + ix.Columns[n-1] + " already exists"
		}
		unique = append(unique, r)
	}
	possiblyUnique := []string{"username", "login"}
	if m.Alias == "Users" || m.Alias == "Accounts" {
		possiblyUnique = append(possiblyUnique, "email")
	}
	var out []Rule
	for _, c := range info.columns {
		if !slices.Contains(uniqueColumns, c.Name) && slices.Contains(possiblyUnique, c.Name) {
			out = append(out, Rule{Name: "isUnique", Fields: []string{c.Name}})
		}
	}
	out = append(out, unique...)
	for _, a := range m.Associations {
		if a.Kind == BelongsTo {
			out = append(out, Rule{Name: "existsIn", Fields: []string{a.ForeignKey}, Association: a.Alias})
		}
	}
	return out
}

// behaviors is ModelCommand::getBehaviors: Timestamp for a created or
// modified column. Tree and CounterCache are not ported yet.
func behaviors(info *tableInfo) []string {
	for _, c := range info.columns {
		if c.Name == "created" || c.Name == "modified" {
			return []string{"Timestamp"}
		}
	}
	return nil
}
