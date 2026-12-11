package routes

import (
	"io/fs"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

// ArticleRoutes connects article pages whose URL is filled from an article
// itself: the EntityRoute class reads the missing placeholders from the
// entity's fields (by their column names).
func ArticleRoutes(routes *routing.RouteBuilder) {
	routes.Scope("/articles", nil, func(builder *routing.RouteBuilder) {
		builder.SetRouteClass(routing.EntityRouteClass)
		builder.Connect("/{category_id}/{slug}", map[string]string{"controller": "Articles", "action": "view"}, routing.RouteOptions{Name: "article"})
	})
}

// Article is the entity the article route reads.
type Article struct {
	CategoryID int `orm:"category_id"`
	Slug       string
}

// ArticleURL is the address of an article.
func ArticleURL(routes *routing.RouteCollection, a *Article) (string, error) {
	return routes.URL(routing.URLArray{Name: "article", Entity: a}, routing.MatchContext{})
}

// StylesheetURL is the URL of a stylesheet of the webroot, versioned with
// the file's modification time so that browsers fetch it again when it
// changes.
func StylesheetURL(webroot fs.FS, name string) string {
	assets := routing.Asset{Files: webroot}
	return assets.CSSURL(name, routing.AssetURLOptions{Timestamp: routing.TimestampForce})
}

// LocalisedRoutes connects pages under a language: /fr/pages/about. Links
// built from such a page keep its language (Persist), and links built
// anywhere else get English from the URL filter.
func LocalisedRoutes(collection *routing.RouteCollection) {
	builder := routing.NewRouteBuilder(collection, "/", nil)
	builder.Connect("/{lang}/pages/{page}", map[string]string{"controller": "Pages", "action": "display"}, routing.RouteOptions{
		Patterns: map[string]string{"lang": "en|fr"},
		Persist:  []string{"lang"},
	})
	collection.AddURLFilter(func(u routing.URLArray, req *cakehttp.ServerRequest) (routing.URLArray, error) {
		if params, ok := routing.RequestParams(req); u.Controller == "Pages" && u.Named["lang"] == "" && (!ok || params.Named["lang"] == "") {
			u.Named = map[string]string{"lang": "en", "page": u.Named["page"]}
		}
		return u, nil
	})
}

// StoreRoutes connects each store's front page on its own subdomain:
// acme.stores.example.com/ is the Acme store.
func StoreRoutes(routes *routing.RouteBuilder) {
	routes.Connect("/", map[string]string{"controller": "Stores", "action": "view"}, routing.RouteOptions{Host: "*.stores.example.com"})
}

// MountedServer serves app under a sub-path such as "/shop": incoming
// requests have the prefix stripped before routing, and reverse routing
// and redirects write it before every generated URL.
func MountedServer(app cakehttp.Application, basePath string) *cakehttp.Server {
	return cakehttp.NewServer(app, cakehttp.ServerConfig{BasePath: basePath}, nil)
}
