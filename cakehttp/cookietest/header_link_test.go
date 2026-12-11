package cookietest

import (
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// Ports: Http/HeaderUtilityTest::testParseLinks
func TestHeaderUtilityParseLinks(t *testing.T) {
	got := cakehttp.ParseLinks([]string{"<http://example.com>"})
	want := []map[string]any{{"link": "http://example.com"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}

	got = cakehttp.ParseLinks([]string{"<http://example.com/苗条>"})
	want = []map[string]any{{"link": "http://example.com/苗条"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}

	got = cakehttp.ParseLinks([]string{`<http://example.com>; rel="prev"`})
	want = []map[string]any{{"link": "http://example.com", "rel": "prev"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}

	got = cakehttp.ParseLinks([]string{`<http://example.com>; rel="prev"; results="true"`})
	want = []map[string]any{{"link": "http://example.com", "rel": "prev", "results": "true"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}

	got = cakehttp.ParseLinks([]string{
		`<http://example.com/1>; rel="prev"`,
		`<http://example.com/3>; rel="next"`,
	})
	want = []map[string]any{
		{"link": "http://example.com/1", "rel": "prev"},
		{"link": "http://example.com/3", "rel": "next"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}

	encoded := `</extended-attr-example>; rel=start; title*=UTF-8'en'%E2%91%A0%E2%93%AB%E2%85%93%E3%8F%A8%E2%99%B3%F0%9D%84%9E%CE%BB`
	got = cakehttp.ParseLinks([]string{encoded})
	want = []map[string]any{
		{
			"link": "/extended-attr-example",
			"rel":  "start",
			"title*": map[string]string{
				"language": "en",
				"encoding": "UTF-8",
				"value":    "①⓫⅓㏨♳𝄞λ",
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

// Ports: Http/HeaderUtilityTest::testParseAccept
func TestHeaderUtilityParseAccept(t *testing.T) {
	got := cakehttp.ParseAccept("application/json;q=0.5,application/xml;q=0.6,application/pdf;q=0.3")
	want := []cakehttp.AcceptGroup{
		{Quality: "0.6", Values: []string{"application/xml"}},
		{Quality: "0.5", Values: []string{"application/json"}},
		{Quality: "0.3", Values: []string{"application/pdf"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

// Ports: Http/HeaderUtilityTest::testParseWwwAuthenticate, Http/HeaderUtilityTest::testWwwAuthenticateWithAlgo
func TestHeaderUtilityParseWwwAuthenticate(t *testing.T) {
	got := cakehttp.ParseWwwAuthenticate(`Digest realm="The batcave",nonce="4cded326c6c51"`)
	want := map[string]string{
		"realm": "The batcave",
		"nonce": "4cded326c6c51",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}

	got = cakehttp.ParseWwwAuthenticate(`Digest qop="auth", realm="shellyplus1pm-44179393e8a8", nonce="63f8c86f", algorithm=SHA-256`)
	want = map[string]string{
		"qop":       "auth",
		"realm":     "shellyplus1pm-44179393e8a8",
		"nonce":     "63f8c86f",
		"algorithm": "SHA-256",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

// Ports: Http/Link/LinkTest::testImplementsInterfaces, Http/Link/LinkTest::testGetHref, Http/Link/LinkTest::testGetRelsString, Http/Link/LinkTest::testGetRelsArray, Http/Link/LinkTest::testGetAttributes
func TestLinkBasics(t *testing.T) {
	l := cakehttp.NewLink("/api/users", nil, nil)
	var _ cakehttp.LinkInterface = l
	var _ cakehttp.EvolvableLinkInterface = l
	if l.Href() != "/api/users" {
		t.Fatalf("Href() = %q", l.Href())
	}

	lStr := cakehttp.NewRelLink("/api/users", "self", nil)
	if !reflect.DeepEqual(lStr.Rels(), []string{"self"}) {
		t.Fatalf("Rels() = %#v", lStr.Rels())
	}

	lArr := cakehttp.NewLink("/api/users", []string{"self", "collection"}, nil)
	if !reflect.DeepEqual(lArr.Rels(), []string{"self", "collection"}) {
		t.Fatalf("Rels() = %#v", lArr.Rels())
	}

	lAttr := cakehttp.NewRelLink("/api/users", "self", map[string]any{"type": "application/json"})
	if !reflect.DeepEqual(lAttr.Attributes(), map[string]any{"type": "application/json"}) {
		t.Fatalf("Attributes() = %#v", lAttr.Attributes())
	}
}

// Ports: Http/Link/LinkTest::testIsTemplatedFalse, Http/Link/LinkTest::testIsTemplatedTrue, Http/Link/LinkTest::testWithHref, Http/Link/LinkTest::testWithRel, Http/Link/LinkTest::testWithRelNoDuplicates, Http/Link/LinkTest::testWithoutRel
func TestLinkEvolutionAndTemplated(t *testing.T) {
	if cakehttp.NewLink("/api/users", nil, nil).IsTemplated() {
		t.Fatal("expected non-templated")
	}
	if !cakehttp.NewLink("/api/users/{id}", nil, nil).IsTemplated() {
		t.Fatal("expected templated")
	}

	orig := cakehttp.NewRelLink("/api/users", "self", nil)
	changed := orig.WithHref("/api/posts")
	if changed == orig || orig.Href() != "/api/users" || changed.Href() != "/api/posts" {
		t.Fatalf("WithHref did not preserve immutability")
	}

	added := orig.WithRel("collection")
	if added == orig || !reflect.DeepEqual(orig.Rels(), []string{"self"}) || !reflect.DeepEqual(added.Rels(), []string{"self", "collection"}) {
		t.Fatalf("WithRel failed: orig=%#v added=%#v", orig.Rels(), added.Rels())
	}

	dedup := orig.WithRel("self")
	if !reflect.DeepEqual(dedup.Rels(), []string{"self"}) {
		t.Fatalf("WithRel duplicated: %#v", dedup.Rels())
	}

	removed := added.WithoutRel("self")
	if removed == added || !reflect.DeepEqual(added.Rels(), []string{"self", "collection"}) || !reflect.DeepEqual(removed.Rels(), []string{"collection"}) {
		t.Fatalf("WithoutRel failed: %#v", removed.Rels())
	}
}

// Ports: Http/Link/LinkTest::testWithAttribute, Http/Link/LinkTest::testWithAttributeOverwrite, Http/Link/LinkTest::testWithoutAttribute
func TestLinkAttributes(t *testing.T) {
	orig := cakehttp.NewLink("/api/users", nil, nil)
	added := orig.WithAttribute("type", "application/json")
	if added == orig || len(orig.Attributes()) != 0 || added.Attributes()["type"] != "application/json" {
		t.Fatalf("WithAttribute failed")
	}

	over := cakehttp.NewLink("/api/users", nil, map[string]any{"type": "text/html"}).WithAttribute("type", "application/json")
	if over.Attributes()["type"] != "application/json" {
		t.Fatalf("WithAttribute overwrite failed: %#v", over.Attributes())
	}

	base := cakehttp.NewLink("/api/users", nil, map[string]any{"type": "application/json", "title": "Users"})
	rem := base.WithoutAttribute("type")
	if rem == base || len(base.Attributes()) != 2 || !reflect.DeepEqual(rem.Attributes(), map[string]any{"title": "Users"}) {
		t.Fatalf("WithoutAttribute failed: %#v", rem.Attributes())
	}
}

// Ports: Http/Link/LinkProviderTest::testImplementsInterfaces, Http/Link/LinkProviderTest::testGetLinksEmpty, Http/Link/LinkProviderTest::testGetLinksWithInitial, Http/Link/LinkProviderTest::testGetLinksByRel, Http/Link/LinkProviderTest::testGetLinksByRelNoMatches
func TestLinkProviderGetters(t *testing.T) {
	p := cakehttp.NewLinkProvider()
	var _ cakehttp.LinkProviderInterface = p
	var _ cakehttp.EvolvableLinkProviderInterface = p
	if len(p.Links()) != 0 {
		t.Fatalf("expected empty links")
	}

	l1 := cakehttp.NewRelLink("/api/users", "self", nil)
	l2 := cakehttp.NewRelLink("/api/users?page=2", "next", nil)
	l3 := cakehttp.NewRelLink("/api", "self", nil)

	p2 := cakehttp.NewLinkProvider(l1, l2)
	if len(p2.Links()) != 2 || p2.Links()[0] != l1 || p2.Links()[1] != l2 {
		t.Fatalf("unexpected initial links")
	}

	p3 := cakehttp.NewLinkProvider(l1, l2, l3)
	selfLinks := p3.LinksByRel("self")
	if len(selfLinks) != 2 || selfLinks[0] != l1 || selfLinks[1] != l3 {
		t.Fatalf("LinksByRel(self) = %#v", selfLinks)
	}
	if len(p3.LinksByRel("prev")) != 0 {
		t.Fatalf("expected no prev links")
	}
}

// Ports: Http/Link/LinkProviderTest::testWithLink, Http/Link/LinkProviderTest::testWithLinkNoDuplicates, Http/Link/LinkProviderTest::testWithoutLink, Http/Link/LinkProviderTest::testWithoutLinkNotFound
func TestLinkProviderEvolution(t *testing.T) {
	l1 := cakehttp.NewRelLink("/api/users", "self", nil)
	l2 := cakehttp.NewRelLink("/api/users?page=2", "next", nil)

	empty := cakehttp.NewLinkProvider()
	added := empty.WithLink(l1)
	if added == empty || len(empty.Links()) != 0 || len(added.Links()) != 1 || added.Links()[0] != l1 {
		t.Fatalf("WithLink failed")
	}

	dedup := added.WithLink(l1)
	if len(dedup.Links()) != 1 {
		t.Fatalf("WithLink duplicated link")
	}

	both := cakehttp.NewLinkProvider(l1, l2)
	rem := both.WithoutLink(l1)
	if rem == both || len(both.Links()) != 2 || len(rem.Links()) != 1 || rem.Links()[0] != l2 {
		t.Fatalf("WithoutLink failed")
	}

	notFound := added.WithoutLink(l2)
	if len(notFound.Links()) != 1 || notFound.Links()[0] != l1 {
		t.Fatalf("WithoutLink not found failed")
	}
}
