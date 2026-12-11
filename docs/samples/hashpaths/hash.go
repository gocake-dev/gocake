// Package hashpaths is the sample of the Hash section of the documentation's
// utility page: reading a nested setting and selecting from decoded JSON.
package hashpaths

import "github.com/gocake-dev/gocake/utility/cakehash"

// MailHost reads a nested setting, with a default when it is missing.
func MailHost(config map[string]any) string {
	host, _ := cakehash.Get(config, "Email.default.host", "localhost").(string)
	return host
}

// ActiveNames returns the name of every active member of a
// team, as decoded from a JSON document.
func ActiveNames(team map[string]any) []any {
	names, _ := cakehash.Extract(team, "members.{n}[active=true].name").([]any)
	return names
}

// MarkAllRead sets read on every message of an inbox and drops their
// drafts. The inbox passed in is left as it was.
func MarkAllRead(inbox map[string]any) (any, error) {
	marked, err := cakehash.Insert(inbox, "messages.{n}.read", true)
	if err != nil {
		return nil, err
	}
	return cakehash.Remove(marked, "messages.{n}.draft")
}

// CityOptions maps each city's id to its "name (country)" label,
// grouped by region, as a grouped select box wants them.
func CityOptions(cities []any) (map[string]any, error) {
	return cakehash.Combine(cities,
		cakehash.Path("{n}.id"),
		cakehash.Formatted("%s (%s)", "{n}.name", "{n}.country"),
		"{n}.region")
}

// Settings layers an application's settings over the defaults: nested
// maps merge key by key, a value set by the application wins.
func Settings(defaults, app map[string]any) any {
	return cakehash.Merge(defaults, app)
}

// FormFields turns nested data into the dotted field names an HTML form
// posts, and Nested turns such fields back into nested data.
func FormFields(record map[string]any) map[string]any {
	return cakehash.Flatten(record, ".")
}

// Nested is the inverse of FormFields.
func Nested(fields map[string]any) (any, error) {
	return cakehash.Expand(fields, ".")
}

// Thread turns comment rows, each naming the comment it replies to,
// into a tree of replies.
func Thread(rows []any) ([]any, error) {
	return cakehash.Nest(rows, cakehash.NestOptions{
		IDPath:     "{n}.id",
		ParentPath: "{n}.reply_to",
		Children:   "replies",
	})
}

// MenuByWeight orders menu entries, keyed by name, by their weight. The
// result keeps the names, in the new order.
func MenuByWeight(menus map[string]any) *cakehash.Ordered {
	sorted, _ := cakehash.Sort(menus, "{s}.weight", cakehash.Asc, cakehash.SortType{Kind: cakehash.SortNumeric}).(*cakehash.Ordered)
	return sorted
}

// ByFilename lists uploads in the order a person expects, "img2" before
// "img10", ignoring case.
func ByFilename(uploads []any) []any {
	sorted, _ := cakehash.Sort(uploads, "{n}.file", cakehash.Asc, cakehash.SortType{Kind: cakehash.SortNatural, IgnoreCase: true}).([]any)
	return sorted
}
