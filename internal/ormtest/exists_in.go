package ormtest

import (
	"github.com/gocake-dev/gocake/orm"
)

// RuledArticle is a site_articles row that belongs to its site author.
type RuledArticle struct {
	orm.Entity
	ID         int
	AuthorID   *int
	SiteID     int
	Title      *string
	Body       *string
	SiteAuthor *SiteAuthor
}

// NullableRule is the ExistsInNullable rule object added by hand under
// the name _existsIn with an error field and message, as
// $rules->add(new ExistsInNullable(...), '_existsIn', [...]) does.
func NullableRule(message string) func(*orm.RulesChecker[RuledArticle], *orm.Table[SiteAuthor]) orm.RuleInvoker[RuledArticle] {
	return func(rules *orm.RulesChecker[RuledArticle], _ *orm.Table[SiteAuthor]) orm.RuleInvoker[RuledArticle] {
		return orm.RuleInvoker[RuledArticle]{
			Name: "_existsIn", ErrorField: "author_id", Message: message,
			Rule: rules.ExistsInRule([]string{"author_id", "site_id"}, orm.ExistsInConfig{Association: "SiteAuthors", AllowNullableNulls: true}),
		}
	}
}

func ExistsInNullable(message string) func(*orm.RulesChecker[RuledArticle], *orm.Table[SiteAuthor]) orm.RuleInvoker[RuledArticle] {
	return func(rules *orm.RulesChecker[RuledArticle], _ *orm.Table[SiteAuthor]) orm.RuleInvoker[RuledArticle] {
		return rules.ExistsInNullable([]string{"author_id", "site_id"}, "SiteAuthors", message)
	}
}
