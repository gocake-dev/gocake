package views

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
)

func TestViewsSamples(t *testing.T) {
	fsys := fstest.MapFS{
		"layout/default.html": {Data: []byte(`<html><body>{{fetch "content"}}</body></html>`)},
		"element/badge.html":  {Data: []byte(`<span class="badge">{{.label}}</span>`)},
		"Articles/view.html":  {Data: []byte(`<h1>{{.title}}</h1>{{element "badge" "label" "New"}}<p>{{.body}}</p>`)},
	}
	out, err := RenderArticle(context.Background(), fsys, "GoCake", "Views work.")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<h1>GoCake</h1>", `<span class="badge">New</span>`, "<p>Views work.</p>"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
}
