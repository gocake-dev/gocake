package paging_test

import (
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/datasource/paging"
)

// articlesRepo stands for the Articles fixture table of
// NumericPaginatorSortFieldTest: its alias and columns.
var articlesRepo = posts{alias: "Articles", fields: []string{"id", "author_id", "title", "body", "published"}}

// sortCase is one paginate call and the sort it must produce: the sort
// key and direction reported to the view ("-" for none) and the order
// the query was given.
type sortCase struct {
	query     string
	sort      string
	direction string
	order     []paging.Order
}

// checkSorts paginates repo with settings once per case and compares the
// sort parameters and the order the query received.
func checkSorts(t *testing.T, repo posts, settings paging.Settings, cases ...sortCase) {
	t.Helper()
	for _, c := range cases {
		p, q := mustPaginate(t, repo, 3, c.query, settings)
		if c.sort != "-" && p.Sort != c.sort {
			t.Errorf("%q: sort = %q, want %q", c.query, p.Sort, c.sort)
		}
		if c.direction != "-" && p.Direction != c.direction {
			t.Errorf("%q: direction = %q, want %q", c.query, p.Direction, c.direction)
		}
		if !reflect.DeepEqual(p.CompleteSort, c.order) || !reflect.DeepEqual(q.order, c.order) {
			t.Errorf("%q: completeSort %v, query order %v, want %v", c.query, p.CompleteSort, q.order, c.order)
		}
	}
}

// ord builds an order from field, direction pairs.
func ord(pairs ...string) []paging.Order {
	var out []paging.Order
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, paging.Order{Field: pairs[i], Direction: pairs[i+1]})
	}
	return out
}

// Ports: Datasource/Paging/NumericPaginatorSortFieldTest::testPaginateWithSortFieldAscending, Datasource/Paging/NumericPaginatorSortFieldTest::testPaginateWithSortFieldExplicitDirection, Datasource/Paging/NumericPaginatorSortFieldTest::testPaginateWithLockedSortField, Datasource/Paging/NumericPaginatorSortFieldTest::testPaginateWithMixedSortFieldAndStrings
// A key's fields take their own default directions when the request names
// none; a named direction is followed by plain fields, toggles descending
// defaults and leaves locked fields alone. This is what lets one link
// ("newest") sort several columns in a fixed relation to each other.
func TestPaginateWithSortFields(t *testing.T) {
	newest := paging.Settings{SortableFields: paging.NewSortableFields().
		Add("newest", paging.SortAsc("title"), paging.SortDesc("published"))}
	checkSorts(t, articlesRepo, newest,
		sortCase{"sort=newest", "newest", "-", ord("Articles.title", "asc", "Articles.published", "desc")},
		sortCase{"sort=newest&direction=desc", "newest", "desc", ord("Articles.title", "desc", "Articles.published", "asc")},
		sortCase{"sort=newest&direction=asc", "newest", "asc", ord("Articles.title", "asc", "Articles.published", "desc")},
	)
	popular := paging.Settings{SortableFields: paging.NewSortableFields().
		Add("popular", paging.SortDesc("published").Lock(), paging.SortAsc("title"))}
	checkSorts(t, articlesRepo, popular,
		sortCase{"sort=popular&direction=asc", "popular", "asc", ord("Articles.published", "desc", "Articles.title", "asc")},
		sortCase{"sort=popular&direction=desc", "popular", "desc", ord("Articles.published", "desc", "Articles.title", "desc")},
	)
	mixed := paging.Settings{SortableFields: paging.NewSortableFields().
		Add("mixed", paging.SortDesc("published"), paging.SortBy("author_id"), paging.SortAsc("title").Lock())}
	checkSorts(t, articlesRepo, mixed,
		sortCase{"sort=mixed&direction=desc", "-", "-", ord("Articles.published", "asc", "Articles.author_id", "desc", "Articles.title", "asc")},
		sortCase{"sort=mixed&direction=asc", "-", "-", ord("Articles.published", "desc", "Articles.author_id", "asc", "Articles.title", "asc")},
	)
}

// Ports: Datasource/Paging/NumericPaginatorSortFieldTest::testComplexRealWorldScenario, Datasource/Paging/NumericPaginatorSortFieldTest::testInvalidSortKeyWithSortField, Datasource/Paging/NumericPaginatorSortFieldTest::testPaginateWithFactoryPresets
// Several keys side by side each resolve to their own fields, and a key
// that is not among them sorts nothing at all: request input outside the
// declared keys never reaches the query.
func TestPaginateWithSortPresets(t *testing.T) {
	settings := paging.Settings{SortableFields: paging.NewSortableFields().
		Add("relevance", paging.SortDesc("published").Lock(), paging.SortDesc("author_id")).
		Add("newest", paging.SortDesc("published"), paging.SortAsc("title")).
		Add("oldest", paging.SortAsc("published")).
		Add("alphabetical", paging.SortAsc("title")).
		Add("author", paging.SortBy("author_id"), paging.SortAsc("title"))}
	checkSorts(t, articlesRepo, settings,
		sortCase{"sort=relevance&direction=asc", "relevance", "asc", ord("Articles.published", "desc", "Articles.author_id", "desc")},
		sortCase{"sort=relevance&direction=desc", "relevance", "desc", ord("Articles.published", "desc", "Articles.author_id", "asc")},
		sortCase{"sort=newest", "newest", "-", ord("Articles.published", "desc", "Articles.title", "asc")},
		sortCase{"sort=invalid_key&direction=asc", "", "", nil},
	)
}

// Ports: Datasource/Paging/NumericPaginatorSortFieldTest::testPaginateWithFactoryFluentInterface, Datasource/Paging/NumericPaginatorSortFieldTest::testPaginateWithFactoryBuildMap, Datasource/Paging/NumericPaginatorSortFieldTest::testSortsFactory, Datasource/Paging/NumericPaginatorSortFieldTest::testSortsFactoryShorthand, Datasource/Paging/NumericPaginatorSortFieldTest::testSortableFieldsBuilderInstance
// The sortable fields built with chained Add calls drive the paginator:
// a key alone sorts its own column, a mapped key sorts the field it names,
// and the direction reported back is the requested one even where a lock
// overrides it in the query.
func TestPaginateWithSortableFieldsBuilder(t *testing.T) {
	custom := paging.Settings{SortableFields: paging.NewSortableFields().
		Add("custom", paging.SortDesc("published"), paging.SortAsc("author_id").Lock(), paging.SortAsc("title"))}
	checkSorts(t, articlesRepo, custom,
		sortCase{"sort=custom&direction=asc", "custom", "asc", ord("Articles.published", "desc", "Articles.author_id", "asc", "Articles.title", "asc")},
		sortCase{"sort=custom&direction=desc", "custom", "desc", ord("Articles.published", "asc", "Articles.author_id", "asc", "Articles.title", "desc")},
	)
	presets := paging.Settings{SortableFields: paging.NewSortableFields().
		Add("newest", paging.SortDesc("published"), paging.SortAsc("title")).
		Add("popular", paging.SortDesc("published").Lock(), paging.SortDesc("author_id")).
		Add("alphabetical", paging.SortAsc("title"))}
	checkSorts(t, articlesRepo, presets,
		sortCase{"sort=newest", "newest", "-", ord("Articles.published", "desc", "Articles.title", "asc")},
		sortCase{"sort=popular&direction=asc", "popular", "asc", ord("Articles.published", "desc", "Articles.author_id", "desc")},
		sortCase{"sort=popular&direction=desc", "popular", "-", ord("Articles.published", "desc", "Articles.author_id", "asc")},
	)
	shorthand := paging.Settings{SortableFields: paging.NewSortableFields().Add("title").Add("published").Add("author_id")}
	checkSorts(t, articlesRepo, shorthand,
		sortCase{"sort=title&direction=desc", "title", "desc", ord("Articles.title", "desc")},
		sortCase{"sort=published&direction=asc", "published", "asc", ord("Articles.published", "asc")},
	)
	instance := paging.Settings{SortableFields: paging.NewSortableFields().
		Add("name", paging.SortBy("Articles.title")).
		Add("newest", paging.SortDesc("Articles.published"))}
	checkSorts(t, articlesRepo, instance,
		sortCase{"sort=name&direction=asc", "name", "asc", ord("Articles.title", "asc")},
		sortCase{"sort=newest", "newest", "asc", ord("Articles.published", "desc")},
		sortCase{"sort=newest&direction=desc", "newest", "desc", ord("Articles.published", "asc")},
	)
}

// Ports: Datasource/Paging/NumericPaginatorSortFieldTest::testDefaultOrderResolvesCombinedKey, Datasource/Paging/NumericPaginatorSortFieldTest::testDefaultOrderResolvesUppercaseDirection, Datasource/Paging/NumericPaginatorSortFieldTest::testDefaultOrderResolvesLockedSortField, Datasource/Paging/NumericPaginatorSortFieldTest::testDefaultOrderResolvesMixedSortFieldAndString, Datasource/Paging/NumericPaginatorSortFieldTest::testDefaultOrderAliasIsHighlightedWithoutQueryString
// The default order may name a sort key: it resolves as if the request
// had asked for it in that direction (in any case), and the key is
// reported as the sort in effect, so the page without a query string
// highlights the same link and sorts the same way as clicking it.
func TestDefaultOrderResolvesSortKey(t *testing.T) {
	newest := paging.NewSortableFields().Add("newest", paging.SortAsc("title"), paging.SortDesc("published"))
	checkSorts(t, articlesRepo, paging.Settings{SortableFields: newest, Order: ord("newest", "asc")},
		sortCase{"", "newest", "asc", ord("Articles.title", "asc", "Articles.published", "desc")},
		sortCase{"sort=newest&direction=asc", "newest", "-", ord("Articles.title", "asc", "Articles.published", "desc")},
	)
	checkSorts(t, articlesRepo, paging.Settings{SortableFields: newest, Order: ord("newest", "desc")},
		sortCase{"", "newest", "desc", ord("Articles.title", "desc", "Articles.published", "asc")},
	)
	checkSorts(t, articlesRepo, paging.Settings{SortableFields: newest, Order: ord("newest", "DESC")},
		sortCase{"", "newest", "desc", ord("Articles.title", "desc", "Articles.published", "asc")},
	)
	popular := paging.NewSortableFields().Add("popular", paging.SortDesc("published").Lock(), paging.SortAsc("title"))
	checkSorts(t, articlesRepo, paging.Settings{SortableFields: popular, Order: ord("popular", "desc")},
		sortCase{"", "popular", "-", ord("Articles.published", "desc", "Articles.title", "desc")},
	)
	mixed := paging.NewSortableFields().
		Add("mixed", paging.SortDesc("published"), paging.SortBy("author_id"), paging.SortAsc("title").Lock())
	checkSorts(t, articlesRepo, paging.Settings{SortableFields: mixed, Order: ord("mixed", "desc")},
		sortCase{"", "mixed", "desc", ord("Articles.published", "asc", "Articles.author_id", "desc", "Articles.title", "asc")},
	)
}

// Ports: Datasource/Paging/NumericPaginatorSortFieldTest::testDefaultOrderPlainColumnPassesThrough, Datasource/Paging/NumericPaginatorSortFieldTest::testDefaultOrderPlainFieldBeforeAliasKeepsPrimarySort, Datasource/Paging/NumericPaginatorSortFieldTest::testDefaultOrderAliasNotAdvertisedWhenOverridden
// A default-order field that is not a sort key passes through as written,
// and a key is reported as the sort only when it leads the order and no
// later entry changed what it produced; otherwise the first field is the
// sort, so the highlighted link never claims an order the page lacks.
func TestDefaultOrderPlainFields(t *testing.T) {
	newest := paging.NewSortableFields().Add("newest", paging.SortAsc("title"), paging.SortDesc("published"))
	checkSorts(t, articlesRepo, paging.Settings{
		SortableFields: paging.NewSortableFields().Add("newest", paging.SortAsc("title")),
		Order:          ord("id", "desc"),
	}, sortCase{"", "id", "desc", ord("Articles.id", "desc")})
	checkSorts(t, articlesRepo, paging.Settings{SortableFields: newest, Order: ord("id", "desc", "newest", "asc")},
		sortCase{"", "id", "desc", ord("Articles.id", "desc", "Articles.title", "asc", "Articles.published", "desc")},
	)
	checkSorts(t, articlesRepo, paging.Settings{SortableFields: newest, Order: ord("newest", "asc", "published", "asc")},
		sortCase{"", "title", "-", ord("Articles.title", "asc", "Articles.published", "asc")},
	)
}

// Ports: Datasource/Paging/NumericPaginatorSortFieldTest::testDefaultOrderAppendedAfterUserSort, Datasource/Paging/NumericPaginatorSortFieldTest::testDefaultOrderUserSortWinsWithInconsistentPrefixing
// A requested sort comes first and the resolved default order follows
// it, minus the fields the request already sorts, prefixed or not, so the
// default can never override the direction the user asked for.
func TestDefaultOrderAfterRequestedSort(t *testing.T) {
	checkSorts(t, articlesRepo, paging.Settings{
		SortableFields: paging.NewSortableFields().
			Add("author_id").
			Add("newest", paging.SortAsc("title"), paging.SortDesc("published")),
		Order: ord("newest", "asc"),
	}, sortCase{"sort=author_id&direction=desc", "author_id", "desc",
		ord("Articles.author_id", "desc", "Articles.title", "asc", "Articles.published", "desc")})
	checkSorts(t, articlesRepo, paging.Settings{
		SortableFields: paging.NewSortableFields().
			Add("newest", paging.SortAsc("title")).
			Add("title", paging.SortAsc("Articles.title")),
		Order: ord("newest", "asc"),
	}, sortCase{"sort=title&direction=desc", "title", "desc", ord("Articles.title", "desc")})
}

// Ports: Datasource/Paging/NumericPaginatorTest::testSortMapSimpleMapping, Datasource/Paging/NumericPaginatorTest::testSortMapShorthandSyntax, Datasource/Paging/NumericPaginatorTest::testSortMapMultiColumnSorting, Datasource/Paging/NumericPaginatorTest::testSortMapRejectsUnmappedKeys, Datasource/Paging/NumericPaginatorTest::testSortMapWithAssociations
// A key can stand for a differently named field, for several fields, or
// for a field of an associated table (kept with its own alias); keys
// outside the map clear the sort. This is how a page exposes friendly
// sort names without exposing its column names.
func TestSortMap(t *testing.T) {
	checkSorts(t, postsRepo, paging.Settings{SortableFields: paging.NewSortableFields().
		Add("name", paging.SortBy("PaginatorPosts.title")).
		Add("content", paging.SortBy("PaginatorPosts.body"))},
		sortCase{"sort=name&direction=asc", "name", "asc", ord("PaginatorPosts.title", "asc")},
		sortCase{"sort=content&direction=desc", "content", "desc", ord("PaginatorPosts.body", "desc")},
		sortCase{"sort=body&direction=asc", "", "", nil},
	)
	checkSorts(t, postsRepo, paging.Settings{SortableFields: paging.NewSortableFields().
		Add("title").Add("body").Add("name", paging.SortBy("PaginatorPosts.title"))},
		sortCase{"sort=title&direction=asc", "title", "asc", ord("PaginatorPosts.title", "asc")},
		sortCase{"sort=body&direction=desc", "body", "desc", ord("PaginatorPosts.body", "desc")},
		sortCase{"sort=name&direction=asc", "name", "asc", ord("PaginatorPosts.title", "asc")},
	)
	checkSorts(t, postsRepo, paging.Settings{SortableFields: paging.NewSortableFields().
		Add("titleauthor", paging.SortBy("PaginatorPosts.title"), paging.SortBy("PaginatorPosts.author_id")).
		Add("relevance", paging.SortBy("PaginatorPosts.id"), paging.SortBy("PaginatorPosts.body"))},
		sortCase{"sort=titleauthor&direction=desc", "titleauthor", "desc", ord("PaginatorPosts.title", "desc", "PaginatorPosts.author_id", "desc")},
		sortCase{"sort=relevance&direction=asc", "relevance", "asc", ord("PaginatorPosts.id", "asc", "PaginatorPosts.body", "asc")},
	)
	checkSorts(t, articlesRepo, paging.Settings{SortableFields: paging.NewSortableFields().
		Add("author", paging.SortBy("Authors.name")).
		Add("author_article", paging.SortBy("Authors.name"), paging.SortBy("Articles.title"))},
		sortCase{"sort=author&direction=asc", "author", "asc", ord("Authors.name", "asc")},
		sortCase{"sort=author_article&direction=desc", "author_article", "desc", ord("Authors.name", "desc", "Articles.title", "desc")},
	)
}

// Ports: Datasource/Paging/NumericPaginatorTest::testSortMapFixedDirectionSorting, Datasource/Paging/NumericPaginatorTest::testSortMapToggleableAndLockedDirections, Datasource/Paging/NumericPaginatorTest::testSortsWithCallableFactory
// Map values with a direction (CakePHP's 'field' => 'asc' entries, here
// SortAsc and SortDesc) are defaults the request toggles, locked ones
// never move, and plain fields follow the request.
func TestSortMapDirections(t *testing.T) {
	checkSorts(t, postsRepo, paging.Settings{SortableFields: paging.NewSortableFields().
		Add("fresh", paging.SortBy("PaginatorPosts.title"), paging.SortDesc("PaginatorPosts.body").Lock()).
		Add("popularity", paging.SortDesc("PaginatorPosts.id").Lock(), paging.SortAsc("PaginatorPosts.author_id").Lock())},
		sortCase{"sort=fresh&direction=asc", "fresh", "asc", ord("PaginatorPosts.title", "asc", "PaginatorPosts.body", "desc")},
		sortCase{"sort=popularity&direction=asc", "popularity", "-", ord("PaginatorPosts.id", "desc", "PaginatorPosts.author_id", "asc")},
	)
	checkSorts(t, postsRepo, paging.Settings{SortableFields: paging.NewSortableFields().
		Add("custom", paging.SortAsc("PaginatorPosts.title"), paging.SortDesc("PaginatorPosts.body")).
		Add("locked", paging.SortDesc("PaginatorPosts.id").Lock(), paging.SortAsc("PaginatorPosts.author_id"))},
		sortCase{"sort=custom", "custom", "-", ord("PaginatorPosts.title", "asc", "PaginatorPosts.body", "desc")},
		sortCase{"sort=custom&direction=asc", "-", "-", ord("PaginatorPosts.title", "asc", "PaginatorPosts.body", "desc")},
		sortCase{"sort=custom&direction=desc", "-", "-", ord("PaginatorPosts.title", "desc", "PaginatorPosts.body", "asc")},
		sortCase{"sort=locked&direction=asc", "-", "-", ord("PaginatorPosts.id", "desc", "PaginatorPosts.author_id", "asc")},
		sortCase{"sort=locked&direction=desc", "-", "-", ord("PaginatorPosts.id", "desc", "PaginatorPosts.author_id", "desc")},
	)
	checkSorts(t, postsRepo, paging.Settings{SortableFields: paging.NewSortableFields().
		Add("name", paging.SortAsc("PaginatorPosts.title")).
		Add("popularity", paging.SortDesc("PaginatorPosts.id").Lock(), paging.SortAsc("PaginatorPosts.title")).
		Add("newest", paging.SortDesc("PaginatorPosts.id")).
		Add("simple_author", paging.SortBy("PaginatorPosts.author_id"))},
		sortCase{"sort=name&direction=desc", "name", "desc", ord("PaginatorPosts.title", "desc")},
		sortCase{"sort=popularity&direction=asc", "popularity", "asc", ord("PaginatorPosts.id", "desc", "PaginatorPosts.title", "asc")},
		sortCase{"sort=simple_author&direction=desc", "simple_author", "desc", ord("PaginatorPosts.author_id", "desc")},
	)
}

// Ports: Datasource/Paging/NumericPaginatorTest::testCombinedSortFormatWithSortableFields
// The combined format ("name-desc") names a direction just as the
// direction parameter does: it toggles defaults, leaves locks alone, and
// an unmapped key in that format is still rejected.
func TestCombinedSortFormatWithSortableFields(t *testing.T) {
	checkSorts(t, postsRepo, paging.Settings{SortableFields: paging.NewSortableFields().
		Add("name", paging.SortBy("PaginatorPosts.title")).
		Add("content", paging.SortBy("PaginatorPosts.body")).
		Add("newest", paging.SortDesc("PaginatorPosts.id").Lock(), paging.SortBy("PaginatorPosts.title")).
		Add("custom", paging.SortAsc("PaginatorPosts.author_id"), paging.SortDesc("PaginatorPosts.body"))},
		sortCase{"sort=name-desc", "name", "desc", ord("PaginatorPosts.title", "desc")},
		sortCase{"sort=unmapped-asc", "", "", nil},
		sortCase{"sort=newest-asc", "newest", "-", ord("PaginatorPosts.id", "desc", "PaginatorPosts.title", "asc")},
		sortCase{"sort=custom-asc", "custom", "-", ord("PaginatorPosts.author_id", "asc", "PaginatorPosts.body", "desc")},
		sortCase{"sort=custom-desc", "custom", "-", ord("PaginatorPosts.author_id", "desc", "PaginatorPosts.body", "asc")},
	)
}

// The paging parameters carry a copy of the sortable fields, so that the
// view's sort links can take each key's default direction and lock
// (NumericPaginator::buildParams' sortableFields entry) without aliasing
// the caller's Settings.SortableFields.
func TestParamsCarrySortableFields(t *testing.T) {
	sortable := paging.NewSortableFields().Add("newest", paging.SortDesc("published"))
	p, _ := mustPaginate(t, articlesRepo, 3, "", paging.Settings{SortableFields: sortable})
	if p.SortableFields == nil || p.SortableFields == sortable {
		t.Fatalf("SortableFields = %p (want distinct copy of %p)", p.SortableFields, sortable)
	}
	gotFields, ok := p.SortableFields.Fields("newest")
	if !ok || !reflect.DeepEqual(gotFields, []paging.SortField{paging.SortDesc("published")}) {
		t.Errorf("SortableFields.Fields(newest) = %v, %v", gotFields, ok)
	}
	if p, _ := mustPaginate(t, articlesRepo, 3, "", paging.Settings{}); p.SortableFields != nil {
		t.Errorf("without sortable fields: %v", p.SortableFields)
	}
}
