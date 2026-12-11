package feeds

import (
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/utility/cakexml"
)

func TestFeed(t *testing.T) {
	got, err := Feed("News", []Item{{"One", "https://example.com/1"}, {"Two", "https://example.com/2"}})
	if err != nil {
		t.Fatal(err)
	}
	want := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0">
  <channel>
    <item>
      <link>https://example.com/1</link>
      <title>One</title>
    </item>
    <item>
      <link>https://example.com/2</link>
      <title>Two</title>
    </item>
    <title>News</title>
  </channel>
</rss>
`
	if got != want {
		t.Errorf("Feed =\n%s\nwant\n%s", got, want)
	}
}

func TestOrderStatus(t *testing.T) {
	got, err := OrderStatus(`<reply><order id="7" status="shipped"/></reply>`)
	if err != nil || got != "shipped" {
		t.Errorf("OrderStatus = %q, %v", got, err)
	}
	if _, err := OrderStatus("<reply>"); !errors.Is(err, cakexml.ErrXML) {
		t.Errorf("broken reply: %v", err)
	}
	if _, err := OrderStatus("<reply/>"); err == nil {
		t.Error("reply without an order gave no error")
	}
}

func TestPageTitle(t *testing.T) {
	got, err := PageTitle("<title>Shop</title><p>Hello")
	if err != nil || got != "Shop" {
		t.Errorf("PageTitle = %q, %v", got, err)
	}
	if _, err := PageTitle("<p>No title"); err == nil {
		t.Error("page without a title gave no error")
	}
	if _, err := PageTitle(""); !errors.Is(err, cakexml.ErrXML) {
		t.Errorf("empty page: %v", err)
	}
}
