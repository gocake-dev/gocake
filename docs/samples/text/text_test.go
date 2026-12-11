package text

import (
	"reflect"
	"testing"
)

func TestGreeting(t *testing.T) {
	for _, c := range []struct{ name, team, want string }{
		{"Ana", "Blue", "Welcome Ana and Blue!"},
		{"Ana", "", "Welcome Ana!"},
	} {
		if got, err := Greeting(c.name, c.team); err != nil || got != c.want {
			t.Errorf("Greeting(%q, %q) = %q, %v; want %q", c.name, c.team, got, err, c.want)
		}
	}
}

func TestTags(t *testing.T) {
	want := []string{"go", `"web framework"`, "orm"}
	if got := Tags(`go "web framework" orm`); !reflect.DeepEqual(got, want) {
		t.Errorf("Tags = %q, want %q", got, want)
	}
}

func TestHideCards(t *testing.T) {
	got, err := HideCards("paid with 4242424242424242 today")
	if err != nil || got != "paid with ************4242 today" {
		t.Errorf("HideCards = %q, %v", got, err)
	}
}

func TestUploadLimit(t *testing.T) {
	if got := UploadLimit("1.5MB"); got != 1572864 {
		t.Errorf("UploadLimit(1.5MB) = %d", got)
	}
	if got := UploadLimit("lots"); got != 2<<20 {
		t.Errorf("UploadLimit(lots) = %d", got)
	}
}

func TestOwners(t *testing.T) {
	if got := Owners([]string{"Ana", "Ben", "Cy"}); got != "Ana, Ben and Cy" {
		t.Errorf("Owners = %q", got)
	}
}

func TestTeaser(t *testing.T) {
	body := "<p>The <em>first</em> release of the framework is out. It routes requests, renders templates, " +
		"talks to three databases and comes with a tutorial that builds a blog.</p>"
	want := "<p>The <em>first</em> release of the framework is out. It routes requests, renders templates, " +
		"talks to three databases and comes…</p>"
	if got := Teaser(body); got != want {
		t.Errorf("Teaser = %q, want %q", got, want)
	}
	if got := Teaser("<p>Short.</p>"); got != "<p>Short.</p>" {
		t.Errorf("short teaser = %q", got)
	}
}

func TestColumnTitle(t *testing.T) {
	if got := ColumnTitle("はしこい茶色の狐はのろまな犬"); got != "はしこい茶色の狐..." {
		t.Errorf("ColumnTitle(Japanese) = %q", got)
	}
	if got := ColumnTitle("The quick brown fox jumps"); got != "The quick brown f..." {
		t.Errorf("ColumnTitle(English) = %q", got)
	}
}

func TestShortPath(t *testing.T) {
	got := ShortPath("examples/blog/templates/Articles/view.html")
	if got != "…/templates/Articles/view.html" {
		t.Errorf("ShortPath = %q", got)
	}
}

func TestSearchResult(t *testing.T) {
	text := "Routing maps URLs to controllers. A route can carry <named> elements, and routing " +
		"also builds URLs back from them, so templates never write URLs by hand."
	got, err := SearchResult(text, "routing")
	want := "<mark>Routing</mark> maps URLs to controllers. A route can carry &lt;named&gt; elements, and <mark>routing</mark> also …"
	if err != nil || got != want {
		t.Errorf("SearchResult = %q, %v\nwant %q", got, err, want)
	}
}

func TestURLSlug(t *testing.T) {
	if got := URLSlug("Crème Brûlée: 10 tips & tricks!"); got != "creme-brulee-10-tips-tricks" {
		t.Errorf("URLSlug = %q", got)
	}
}

func TestHelpParagraph(t *testing.T) {
	got := HelpParagraph("The number of articles to show on each page of the listing, from 1 to 100.")
	want := "    The number of articles to show on\n    each page of the listing, from 1 to\n    100."
	if got != want {
		t.Errorf("HelpParagraph = %q, want %q", got, want)
	}
}
