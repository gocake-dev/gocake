package orm

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gocake-dev/gocake/i18n"
	"github.com/gocake-dev/gocake/utility"
)

// LinkStatus is the link a LinkConstraint rule requires, CakePHP's
// LinkConstraint::STATUS_* constants.
type LinkStatus string

// The link statuses of LinkConstraintRule.
const (
	// LinkStatusLinked requires at least one associated row.
	LinkStatusLinked LinkStatus = "linked"
	// LinkStatusNotLinked requires no associated row.
	LinkStatusNotLinked LinkStatus = "notLinked"
)

// ErrLinkConstraint is returned by a link constraint rule that cannot
// count the links: the options of the check have no table under
// "repository", or the entity lacks a value of its primary key.
var ErrLinkConstraint = errors.New("orm: link constraint")

// IsLinkedTo returns the rule "_isLinkedTo": the entity's row has at least
// one row associated through the table's association named association,
// RulesChecker::isLinkedTo. A comments table can refuse to update a
// comment whose article is gone:
//
//	rules.AddUpdate(rules.IsLinkedTo("Articles", "", ""))
//
// The error goes on field, by default the association's property (the
// association's name underscored when the table has no such association
// yet), with message, by default "Cannot modify row: a constraint for the
// `Articles` association fails.". An association held as a value is
// named by its Name.
func (c *RulesChecker[E]) IsLinkedTo(association, field, message string) RuleInvoker[E] {
	return c.linkConstraint(association, field, message, LinkStatusLinked, "_isLinkedTo")
}

// IsNotLinkedTo returns the rule "_isNotLinkedTo": the entity's row has no
// row associated through the table's association named association,
// RulesChecker::isNotLinkedTo, typically a delete rule (an article with
// comments may not be deleted):
//
//	rules.AddDelete(rules.IsNotLinkedTo("Comments", "", ""))
//
// field and message are as for IsLinkedTo.
func (c *RulesChecker[E]) IsNotLinkedTo(association, field, message string) RuleInvoker[E] {
	return c.linkConstraint(association, field, message, LinkStatusNotLinked, "_isNotLinkedTo")
}

// linkConstraint is the RuleInvoker of IsLinkedTo and IsNotLinkedTo,
// RulesChecker::_addLinkConstraintRule.
func (c *RulesChecker[E]) linkConstraint(association, field, message string, status LinkStatus, name string) RuleInvoker[E] {
	rule := c.LinkConstraintRule(association, status)
	if field == "" {
		if a, err := c.table.association(association); err == nil {
			field = a.Property()
		} else {
			field = utility.Underscore(association)
		}
	}
	if message == "" {
		message = i18n.Td("cake", "Cannot modify row: a constraint for the `{0}` association fails.", association)
	}
	return RuleInvoker[E]{Name: name, ErrorField: field, Message: message, unkeyed: true, Rule: rule}
}

// LinkConstraintRule returns the rule function of a link check, CakePHP's
// LinkConstraint rule object, for a RuleInvoker of one's own: the
// entity's row must have (LinkStatusLinked) or must not have
// (LinkStatusNotLinked) a row associated through association, counted as
// the rows of the table Matching the association whose primary key is
// the entity's. The association's conditions and finder apply, so a
// "published comments" association counts only those. The association
// is looked up, when the rule runs, on the table the check's options
// hold under "repository" (the table checking its rules): a name it does
// not have fails the check with ErrUnknownAssociation, options without a
// table and an entity without a value of each primary key column fail it
// with ErrLinkConstraint. Another status is a programming error and
// panics.
func (c *RulesChecker[E]) LinkConstraintRule(association string, status LinkStatus) RuleFunc[E] {
	if status != LinkStatusLinked && status != LinkStatusNotLinked {
		panic("orm: the status of a link constraint is expected to be LinkStatusLinked or LinkStatusNotLinked")
	}
	return func(ctx context.Context, entity *E) (bool, error) {
		table, ok := RuleOptions(ctx)["repository"].(AnyTable)
		if !ok || table == nil {
			return false, fmt.Errorf("%w: the rule's options are expected to have a `repository` key that holds a table", ErrLinkConstraint)
		}
		a, err := table.GetAssociation(association)
		if err != nil {
			return false, err
		}
		count, err := countLinks(ctx, table, a.Name(), entity)
		if err != nil {
			return false, err
		}
		if status == LinkStatusLinked {
			return count > 0, nil
		}
		return count == 0, nil
	}
}

// countLinks counts the rows of source that are entity's and match its
// association named association, LinkConstraint::_countLinks. A key
// column without a value (nil, not loaded, or zero in an entity that
// IsNew counts as new, such as one built with ID 0) fails the count, as
// PHP's Entity::has over the key does: there is no row to count for.
func countLinks(ctx context.Context, source AnyTable, association string, entity any) (int, error) {
	key := source.PrimaryKey()
	values := make([]any, len(key))
	for i, column := range key {
		if v, ok := ColumnValue(entity, column); ok && columnLoaded(entity, column) {
			values[i] = v
		}
	}
	isNew := newByKey(entity, key, values)
	conditions := make(map[string]any, len(key))
	got := make([]string, len(key))
	complete := true
	for i, column := range key {
		v := values[i]
		if v == nil || (isNew && isZero(v)) {
			complete = false
			continue
		}
		got[i] = fmt.Sprint(v)
		conditions[source.AliasField(column)] = v
	}
	if !complete {
		//nolint:staticcheck // ST1005: CakePHP LinkConstraint.php:168-172 ends with '.'
		return 0, fmt.Errorf("%w: LinkConstraint rule on `%s` requires all primary key values for building the counting "+
			"conditions, expected values for `(%s)`, got `(%s)`.",
			ErrLinkConstraint, source.Alias(), strings.Join(key, ", "), strings.Join(got, ", "))
	}
	return source.FindAny("").Matching(association).Where(conditions).Count(ctx)
}
