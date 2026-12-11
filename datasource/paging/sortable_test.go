package paging_test

import (
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/datasource/paging"
)

// checkDirections checks f.Direction for each (requested, specified) pair.
func checkDirections(t *testing.T, f paging.SortField, cases []struct {
	requested string
	specified bool
	want      string
}) {
	t.Helper()
	for _, c := range cases {
		if got := f.Direction(c.requested, c.specified); got != c.want {
			t.Errorf("%s.Direction(%q, %v) = %q, want %q", f.Field(), c.requested, c.specified, got, c.want)
		}
	}
}

type dirCase = struct {
	requested string
	specified bool
	want      string
}

// A sort field keeps its name and its lock: the paginator reads both to
// build the order and to tell the view which links may toggle.
//
// Ports: Datasource/Paging/SortFieldTest::testConstructorAndGetters
func TestSortFieldConstructorAndGetters(t *testing.T) {
	f := paging.NewSortField("created", paging.Desc, false)
	if f.Field() != "created" || f.IsLocked() || f.DefaultDirection() != paging.Desc {
		t.Errorf("got %q locked=%v default=%q", f.Field(), f.IsLocked(), f.DefaultDirection())
	}
	locked := paging.NewSortField("score", paging.Asc, true)
	if locked.Field() != "score" || !locked.IsLocked() {
		t.Errorf("got %q locked=%v", locked.Field(), locked.IsLocked())
	}
	if d := paging.NewSortField("x", "DESC", false).DefaultDirection(); d != paging.Desc {
		t.Errorf("an upper-case default reads %q, want desc", d)
	}
}

// An ascending field uses its default until the request names a
// direction, which it then follows.
//
// Ports: Datasource/Paging/SortFieldTest::testAscFactory, Datasource/Paging/SortFieldTest::testGetDirectionWithDefaultAsc
func TestSortFieldAsc(t *testing.T) {
	f := paging.SortAsc("title")
	if f.Field() != "title" || f.IsLocked() {
		t.Errorf("got %q locked=%v", f.Field(), f.IsLocked())
	}
	checkDirections(t, f, []dirCase{
		{paging.Desc, false, paging.Asc},
		{paging.Asc, false, paging.Asc},
		{paging.Desc, true, paging.Desc},
		{paging.Asc, true, paging.Asc},
	})
}

// A descending field is toggled by the request: asking for asc keeps it
// descending, asking for desc reverses it, so one link flips the whole
// "newest first" order.
//
// Ports: Datasource/Paging/SortFieldTest::testDescFactory, Datasource/Paging/SortFieldTest::testGetDirectionWithDefaultDesc
func TestSortFieldDesc(t *testing.T) {
	f := paging.SortDesc("created")
	if f.Field() != "created" || f.IsLocked() {
		t.Errorf("got %q locked=%v", f.Field(), f.IsLocked())
	}
	checkDirections(t, f, []dirCase{
		{paging.Asc, false, paging.Desc},
		{paging.Asc, true, paging.Desc},
		{paging.Desc, true, paging.Asc},
	})
}

// A locked field ignores the request, so a ranking can never be read
// upside down.
//
// Ports: Datasource/Paging/SortFieldTest::testAscFactoryLocked, Datasource/Paging/SortFieldTest::testDescFactoryLocked, Datasource/Paging/SortFieldTest::testLockedFieldBehavior
func TestSortFieldLocked(t *testing.T) {
	asc := paging.SortAsc("score").Lock()
	if asc.Field() != "score" || !asc.IsLocked() {
		t.Errorf("got %q locked=%v", asc.Field(), asc.IsLocked())
	}
	all := func(want string) []dirCase {
		return []dirCase{
			{paging.Desc, false, want}, {paging.Desc, true, want},
			{paging.Asc, false, want}, {paging.Asc, true, want},
		}
	}
	checkDirections(t, asc, all(paging.Asc))
	checkDirections(t, paging.NewSortField("priority", paging.Asc, true), all(paging.Asc))
	desc := paging.SortDesc("score").Lock()
	if !desc.IsLocked() {
		t.Error("SortDesc(...).Lock() is not locked")
	}
	checkDirections(t, desc, all(paging.Desc))
	// Locked without a default is ascending, SortField's `?? self::ASC`.
	checkDirections(t, paging.SortBy("name").Lock(), all(paging.Asc))
}

// A field without a default simply follows the request.
//
// Ports: Datasource/Paging/SortFieldTest::testGetDirectionNoDefault
func TestSortFieldNoDefault(t *testing.T) {
	for _, f := range []paging.SortField{paging.NewSortField("name", "", false), paging.SortBy("name")} {
		checkDirections(t, f, []dirCase{
			{paging.Asc, false, paging.Asc},
			{paging.Desc, false, paging.Desc},
			{paging.Asc, true, paging.Asc},
			{paging.Desc, true, paging.Desc},
		})
	}
}

// The documented "newest" and "popular" keys behave as described: newest
// toggles both fields, popular keeps its score descending and lets the
// author follow the request.
//
// Ports: Datasource/Paging/SortFieldTest::testUsageExamples
func TestSortFieldUsageExamples(t *testing.T) {
	s := paging.NewSortableFields().
		Add("newest", paging.SortDesc("created"), paging.SortAsc("title")).
		Add("popular", paging.SortDesc("score").Lock(), paging.SortBy("author"))
	newest, _ := s.Fields("newest")
	checkDirections(t, newest[0], []dirCase{
		{paging.Asc, false, paging.Desc}, {paging.Asc, true, paging.Desc}, {paging.Desc, true, paging.Asc},
	})
	checkDirections(t, newest[1], []dirCase{
		{paging.Desc, false, paging.Asc}, {paging.Desc, true, paging.Desc},
	})
	popular, _ := s.Fields("popular")
	if popular[0].Field() != "score" || !popular[0].IsLocked() || popular[0].Direction(paging.Asc, true) != paging.Desc {
		t.Errorf("popular[0] = %+v", popular[0])
	}
	if popular[1] != paging.SortBy("author") {
		t.Errorf("popular[1] = %+v, want a plain author field", popular[1])
	}
}

// Add maps a key to one or several fields, keeping them in order.
//
// Ports: Datasource/Paging/SortableFieldsBuilderTest::testAdd, Datasource/Paging/SortableFieldsBuilderTest::testAddMultipleFields, Datasource/Paging/SortableFieldsBuilderTest::testAddStringFields, Datasource/Paging/SortableFieldsBuilderTest::testFromArrayWithSortFieldObject
func TestSortableFieldsAdd(t *testing.T) {
	s := paging.NewSortableFields().
		Add("newest", paging.SortDesc("created")).
		Add("relevance", paging.SortDesc("score"), paging.SortAsc("title")).
		Add("simple", paging.SortBy("title"), paging.SortBy("created"))
	want := map[string][]paging.SortField{
		"newest":    {paging.SortDesc("created")},
		"relevance": {paging.SortDesc("score"), paging.SortAsc("title")},
		"simple":    {paging.SortBy("title"), paging.SortBy("created")},
	}
	for key, w := range want {
		got, ok := s.Fields(key)
		if !ok || !reflect.DeepEqual(got, w) {
			t.Errorf("Fields(%q) = %+v, %v; want %+v", key, got, ok, w)
		}
	}
	if got := s.Keys(); !reflect.DeepEqual(got, []string{"newest", "relevance", "simple"}) {
		t.Errorf("Keys() = %v", got)
	}
}

// A key added without fields sorts the field of its own name, which is
// how the simple list of sortable columns works.
//
// Ports: Datasource/Paging/SortableFieldsBuilderTest::testAddShorthand, Datasource/Paging/SortableFieldsBuilderTest::testResolveWithEmptyArray
func TestSortableFieldsAddShorthand(t *testing.T) {
	s := paging.NewSortableFields().Add("title")
	if got, _ := s.Fields("title"); !reflect.DeepEqual(got, []paging.SortField{paging.SortBy("title")}) {
		t.Errorf("Fields(title) = %+v", got)
	}
	if got, ok := s.Resolve("title", paging.Asc, true); !ok || !reflect.DeepEqual(got, []paging.Order{{Field: "title", Direction: paging.Asc}}) {
		t.Errorf("Resolve(title) = %+v, %v", got, ok)
	}
}

// The simple list form makes each name a key standing for itself, and
// nothing else sortable.
//
// Ports: Datasource/Paging/SortableFieldsBuilderTest::testCreateFromSimpleArray, Datasource/Paging/SortableFieldsBuilderTest::testFromArrayWithSimpleFormat, Datasource/Paging/SortableFieldsBuilderTest::testResolveWithSimpleArray
func TestSortableFieldsOf(t *testing.T) {
	s := paging.SortableFieldsOf("title", "created", "author_id")
	if got := s.Keys(); !reflect.DeepEqual(got, []string{"title", "created", "author_id"}) {
		t.Errorf("Keys() = %v", got)
	}
	for _, k := range s.Keys() {
		if got, _ := s.Fields(k); !reflect.DeepEqual(got, []paging.SortField{paging.SortBy(k)}) {
			t.Errorf("Fields(%q) = %+v", k, got)
		}
	}
	if got, _ := s.Resolve("title", paging.Asc, true); !reflect.DeepEqual(got, []paging.Order{{Field: "title", Direction: paging.Asc}}) {
		t.Errorf("Resolve(title) = %+v", got)
	}
	if got, _ := s.Resolve("created", paging.Desc, true); !reflect.DeepEqual(got, []paging.Order{{Field: "created", Direction: paging.Desc}}) {
		t.Errorf("Resolve(created) = %+v", got)
	}
	if got, ok := s.Resolve("invalid", paging.Asc, true); ok || got != nil {
		t.Errorf("Resolve(invalid) = %+v, %v; want not sortable", got, ok)
	}
}

// Keys of the simple and the map form mix, keeping the order they were
// given in.
//
// Ports: Datasource/Paging/SortableFieldsBuilderTest::testCreateFromMap, Datasource/Paging/SortableFieldsBuilderTest::testFromArrayWithMapFormat, Datasource/Paging/SortableFieldsBuilderTest::testFromArrayWithMixedFormat
func TestSortableFieldsMapForm(t *testing.T) {
	s := paging.NewSortableFields().
		Add("title").
		Add("name", paging.SortBy("Users.name")).
		Add("created").
		Add("newest", paging.SortBy("created"), paging.SortBy("title")).
		Add("latest", paging.SortDesc("created"))
	if got := s.Keys(); !reflect.DeepEqual(got, []string{"title", "name", "created", "newest", "latest"}) {
		t.Errorf("Keys() = %v", got)
	}
	want := map[string][]paging.SortField{
		"title":  {paging.SortBy("title")},
		"name":   {paging.SortBy("Users.name")},
		"newest": {paging.SortBy("created"), paging.SortBy("title")},
		"latest": {paging.SortDesc("created")},
	}
	for key, w := range want {
		if got, _ := s.Fields(key); !reflect.DeepEqual(got, w) {
			t.Errorf("Fields(%q) = %+v, want %+v", key, got, w)
		}
	}
	// Adding a key again replaces its fields without moving it.
	s.Add("title", paging.SortDesc("title"))
	if got := s.Keys(); got[0] != "title" || len(got) != 5 {
		t.Errorf("Keys() after re-adding title = %v", got)
	}
}

// A key may name a field of another table; the request's direction
// reaches it unchanged, and a key nobody declared resolves to nothing, so
// request input never reaches the query as an identifier.
//
// Ports: Datasource/Paging/SortableFieldsBuilderTest::testResolveSimpleMapping, Datasource/Paging/SortableFieldsBuilderTest::testResolveInvalidKey
func TestSortableFieldsResolveMapping(t *testing.T) {
	s := paging.NewSortableFields().Add("name", paging.SortBy("Users.name"))
	for _, dir := range []string{paging.Asc, paging.Desc} {
		got, ok := s.Resolve("name", dir, true)
		if !ok || !reflect.DeepEqual(got, []paging.Order{{Field: "Users.name", Direction: dir}}) {
			t.Errorf("Resolve(name, %s) = %+v, %v", dir, got, ok)
		}
	}
	if got, ok := s.Resolve("invalid", paging.Asc, true); ok || got != nil {
		t.Errorf("Resolve(invalid) = %+v, %v; want not sortable", got, ok)
	}
}

// Several plain fields all take the requested direction.
//
// Ports: Datasource/Paging/SortableFieldsBuilderTest::testResolveMultiColumn
func TestSortableFieldsResolveMultiColumn(t *testing.T) {
	s := paging.NewSortableFields().Add("newest", paging.SortBy("created"), paging.SortBy("title"))
	got, _ := s.Resolve("newest", paging.Desc, true)
	want := []paging.Order{{Field: "created", Direction: paging.Desc}, {Field: "title", Direction: paging.Desc}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Resolve(newest, desc) = %+v, want %+v", got, want)
	}
}

// Fields with defaults use them until the request asks for desc, which
// toggles every one of them: CakePHP's field => direction map form, which
// gocake writes with SortAsc and SortDesc.
//
// Ports: Datasource/Paging/SortableFieldsBuilderTest::testResolveWithSortFieldObjects, Datasource/Paging/SortableFieldsBuilderTest::testResolveWithDefaultDirections
func TestSortableFieldsResolveDefaults(t *testing.T) {
	popular := paging.NewSortableFields().Add("popular", paging.SortDesc("score"), paging.SortAsc("title"))
	custom := paging.NewSortableFields().Add("custom", paging.SortAsc("title"), paging.NewSortField("created", "DESC", false))
	o := func(f1, d1, f2, d2 string) []paging.Order {
		return []paging.Order{{Field: f1, Direction: d1}, {Field: f2, Direction: d2}}
	}
	cases := []struct {
		s         *paging.SortableFields
		key, dir  string
		specified bool
		want      []paging.Order
	}{
		{popular, "popular", paging.Asc, false, o("score", "desc", "title", "asc")},
		{popular, "popular", paging.Asc, true, o("score", "desc", "title", "asc")},
		{popular, "popular", paging.Desc, true, o("score", "asc", "title", "desc")},
		{custom, "custom", paging.Asc, false, o("title", "asc", "created", "desc")},
		{custom, "custom", paging.Asc, true, o("title", "asc", "created", "desc")},
		{custom, "custom", paging.Desc, true, o("title", "desc", "created", "asc")},
	}
	for _, c := range cases {
		if got, _ := c.s.Resolve(c.key, c.dir, c.specified); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Resolve(%s, %s, %v) = %+v, want %+v", c.key, c.dir, c.specified, got, c.want)
		}
	}
}

// A locked field stays put while its neighbours follow the request.
//
// Ports: Datasource/Paging/SortableFieldsBuilderTest::testResolveWithLockedSortField
func TestSortableFieldsResolveLocked(t *testing.T) {
	s := paging.NewSortableFields().Add("relevance", paging.SortDesc("score").Lock(), paging.SortAsc("title"))
	got, _ := s.Resolve("relevance", paging.Asc, true)
	want := []paging.Order{{Field: "score", Direction: paging.Desc}, {Field: "title", Direction: paging.Asc}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Resolve(relevance, asc) = %+v, want %+v", got, want)
	}
}

// A field named twice under one key is sorted once, in its first place,
// as a PHP array key assigned twice is.
func TestSortableFieldsResolveDuplicateField(t *testing.T) {
	s := paging.NewSortableFields().Add("k", paging.SortAsc("a"), paging.SortBy("b"), paging.SortDesc("a").Lock())
	got, _ := s.Resolve("k", paging.Asc, true)
	want := []paging.Order{{Field: "a", Direction: paging.Desc}, {Field: "b", Direction: paging.Asc}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Resolve(k) = %+v, want %+v", got, want)
	}
}
