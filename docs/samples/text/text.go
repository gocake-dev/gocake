// Package text is the sample of the text section of the documentation's
// utility page: filling a message template, splitting a tag list, masking
// a card number, reading an upload limit, naming a list, shortening text,
// marking search results, making slugs and wrapping help text.
package text

import (
	"html"
	"regexp"
	"strings"

	"github.com/gocake-dev/gocake/utility"
)

// Greeting fills a message template; a placeholder with no value is
// removed with the "and" that joined it to the rest.
func Greeting(name, team string) (string, error) {
	data := map[string]any{"name": name}
	if team != "" {
		data["team"] = team
	}
	return utility.Insert("Welcome :name and :team!", data,
		utility.InsertClean(utility.Clean{Method: utility.CleanText}))
}

// Tags splits a tag list at spaces, keeping quoted tags whole.
func Tags(input string) []string {
	return utility.Tokenize(input, " ", `"`, `"`)
}

var cardNumber = regexp.MustCompile(`\b\d{12,19}\b`)

// HideCards masks every card number in a text but its last four digits.
func HideCards(s string) (string, error) {
	return utility.MaskPartialRegex(s, []*regexp.Regexp{cardNumber}, 0, 4, "*")
}

// UploadLimit reads a size such as "2MB" from configuration, with a
// fallback for a value with no known unit.
func UploadLimit(setting string) int64 {
	n, err := utility.ParseFileSize(setting)
	if err != nil {
		return 2 << 20
	}
	return n
}

// Owners names the owners of a record in a sentence.
func Owners(names []string) string {
	return utility.ToList(names, "", "")
}

// Teaser shortens an HTML post body for a listing page: at most 120
// characters of text, cut between words, with the elements it leaves open
// closed again.
func Teaser(body string) string {
	return utility.Truncate(body, 120,
		utility.TruncateHTML(true), utility.TruncateExact(false))
}

// ColumnTitle fits a title into a fixed-width column, where Japanese or
// Chinese characters take two columns each.
func ColumnTitle(title string) string {
	return utility.TruncateByWidth(title, 20, utility.TruncateEllipsis("..."))
}

// ShortPath keeps the end of a long file path, which is the part that
// tells files apart.
func ShortPath(path string) string {
	return utility.Tail(path, 30)
}

// SearchResult shows the text around the first match of a search term,
// with every occurrence of the term marked.
func SearchResult(text, term string) (string, error) {
	excerpt := html.EscapeString(utility.Excerpt(text, term, 80, utility.Ellipsis))
	return utility.Highlight(excerpt, []string{html.EscapeString(term)},
		utility.HighlightFormat(`<mark>\1</mark>`), utility.HighlightHTML(true))
}

// URLSlug turns a title into the lower-case slug of an article's address.
func URLSlug(title string) string {
	return strings.ToLower(utility.Slug(title))
}

// HelpParagraph wraps a paragraph of command help to 40 columns, indented
// under its option name.
func HelpParagraph(text string) string {
	return utility.WrapBlock(text, utility.WrapOptions{Width: 40, Indent: "    "})
}
