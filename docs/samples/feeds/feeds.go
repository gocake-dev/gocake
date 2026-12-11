// Package feeds is the sample of the XML section of the documentation's
// utility page: writing a feed from data and reading a reply.
package feeds

import (
	"errors"

	"github.com/gocake-dev/gocake/utility/cakehash"
	"github.com/gocake-dev/gocake/utility/cakexml"
)

// Item is one entry of a feed.
type Item struct {
	Title string
	Link  string
}

// Feed writes an RSS document for items, indented for people to read.
func Feed(title string, items []Item) (string, error) {
	entries := make([]any, 0, len(items))
	for _, it := range items {
		entries = append(entries, map[string]any{"title": it.Title, "link": it.Link})
	}
	doc, err := cakexml.FromArray(map[string]any{
		"rss": map[string]any{
			"@version": "2.0",
			"channel":  map[string]any{"title": title, "item": entries},
		},
	}, cakexml.ArrayOptions{Pretty: true})
	if err != nil {
		return "", err
	}
	return doc.XML(), nil
}

// OrderStatus reads the status of an order from a supplier's XML reply,
// such as <reply><order id="7" status="shipped"/></reply>.
func OrderStatus(body string) (string, error) {
	doc, err := cakexml.Build(body, cakexml.BuildOptions{})
	if err != nil {
		return "", err
	}
	data, err := cakexml.ToArray(doc.Root())
	if err != nil {
		return "", err
	}
	status, ok := cakehash.Get(data, "reply.order.@status", nil).(string)
	if !ok {
		return "", errors.New("feeds: the reply has no order status")
	}
	return status, nil
}

// PageTitle reads the title of an HTML page, which may leave out the
// html, head and body tags HTML lets a page omit.
func PageTitle(page string) (string, error) {
	doc, err := cakexml.LoadHTML(page, cakexml.HTMLOptions{})
	if err != nil {
		return "", err
	}
	title := doc.Root().Child("head").Child("title")
	if title == nil {
		return "", errors.New("feeds: the page has no title")
	}
	return title.Text(), nil
}
