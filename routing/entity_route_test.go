package routing

import (
	"errors"
	"strings"
	"testing"
)

type routeArticleStatus string
type routeArticlePriority int
type routeArticleLevel uint8

const (
	routePublished routeArticleStatus   = "Y"
	routeHigh      routeArticlePriority = 3
	routeAdvanced  routeArticleLevel    = 1
)

func (level routeArticleLevel) String() string {
	if level == routeAdvanced {
		return "Advanced"
	}
	return "Beginner"
}

type routeArticle struct {
	Category  int `orm:"category_id"`
	Slug      string
	Published routeArticleStatus
	Priority  routeArticlePriority `orm:"prio"`
	Level     routeArticleLevel
}

// Entity and map fields fill template placeholders, with explicit URL keys taking precedence.
//
// Ports: Routing/Route/EntityRouteTest::testMatchEntityObject, Routing/Route/EntityRouteTest::testMatchRouteKeyPrecedence, Routing/Route/EntityRouteTest::testMatchUnderscoreBetweenVar, Routing/Route/EntityRouteTest::testMatchingArray
func TestEntityRouteMatchFields(t *testing.T) {
	opts := RouteOptions{Name: "articlesView"}
	article := &routeArticle{Category: 2, Slug: "article-slug"}
	r := mustSpecialRoute(t, EntityRouteClass, "/articles/{category_id}/{slug}", nil, opts)
	assertMatchCases(t, r,
		m(URLArray{Name: opts.Name, Entity: article}, "/articles/2/article-slug"),
		m(URLArray{Name: opts.Name, Entity: article, Named: named("slug", "other-slug")}, "/articles/2/other-slug"),
		m(URLArray{Name: opts.Name, Entity: map[string]any{"category_id": 2, "slug": "article-slug"}}, "/articles/2/article-slug"),
	)
	r = mustSpecialRoute(t, EntityRouteClass, "/articles/{category_id}_{slug}", nil, opts)
	assertMatchCases(t, r, m(URLArray{Name: opts.Name, Entity: article}, "/articles/2_article-slug"))
}

// Enum fields contribute their stored scalar or symbolic name to a generated article URL.
//
// Ports: Routing/Route/EntityRouteTest::testMatchBackedEnum, Routing/Route/EntityRouteTest::testMatchBackedIntEnum, Routing/Route/EntityRouteTest::testMatchNonBackedEnum
func TestEntityRouteMatchEnums(t *testing.T) {
	opts := RouteOptions{Name: "articlesView"}
	article := &routeArticle{Category: 2, Published: routePublished, Priority: routeHigh, Level: routeAdvanced}
	for _, tc := range []struct{ field, want string }{
		{"published", "/articles/2/Y"},
		{"prio", "/articles/2/3"},
		{"level", "/articles/2/Advanced"},
	} {
		r := mustSpecialRoute(t, EntityRouteClass, "/articles/{category_id}/{"+tc.field+"}", nil, opts)
		assertMatchCases(t, r, m(URLArray{Name: opts.Name, Entity: article}, tc.want))
	}
}

// A malformed entity must report which route and entity value caused generation to fail.
//
// Ports: Routing/Route/EntityRouteTest::testInvalidEntityValueException
func TestEntityRouteInvalidEntity(t *testing.T) {
	r := mustSpecialRoute(t, EntityRouteClass, "/", nil, RouteOptions{})
	u := URLArray{Entity: "something-else"}
	func() {
		defer func() {
			rec := recover()
			err, ok := rec.(error)
			if !ok || !errors.Is(err, ErrInvalidRoute) {
				t.Fatalf("Match panic = %v, want ErrInvalidRoute", rec)
			}
		}()
		_, _ = r.Match(u, MatchContext{})
	}()
	_, ok, err := r.(*EntityRoute).MatchEntity(u, MatchContext{})
	if ok || err == nil {
		t.Fatalf("MatchEntity = ok %t, error %v", ok, err)
	}
	for _, fragment := range []string{"/", "_entity", "string"} {
		if !strings.Contains(err.Error(), fragment) {
			t.Errorf("MatchEntity error %q lacks %q", err, fragment)
		}
	}
}
