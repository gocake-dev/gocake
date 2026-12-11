package typetest

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/i18n"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// The test enums of CakePHP's test_app, as Go enums.

type articleStatus string

const (
	statusPublished   articleStatus = "Y"
	statusUnpublished articleStatus = "N"
)

func (articleStatus) EnumCases() []database.EnumCase[articleStatus] {
	return []database.EnumCase[articleStatus]{
		{Name: "Published", Value: statusPublished},
		{Name: "Unpublished", Value: statusUnpublished},
	}
}

type priority int

const (
	priorityLow priority = iota + 1
	priorityMedium
	priorityHigh
)

func (priority) EnumCases() []database.EnumCase[priority] {
	return []database.EnumCase[priority]{
		{Name: "Low", Value: priorityLow}, {Name: "Medium", Value: priorityMedium}, {Name: "High", Value: priorityHigh},
	}
}

type gender string

func (gender) EnumCases() []database.EnumCase[gender] {
	return []database.EnumCase[gender]{{Name: "NoSelection", Value: ""}, {Name: "Male", Value: "Male"}, {Name: "Female", Value: "Female"}}
}

type twice uint8

func (twice) EnumCases() []database.EnumCase[twice] {
	return []database.EnumCase[twice]{{Name: "One", Value: 1}, {Name: "Uno", Value: 1}}
}

// enumTypes registers the two enum types as EnumType::from does in the
// PHP test's setUp, restoring the type map afterwards.
func enumTypes(t *testing.T) (str, integer database.Type) {
	t.Helper()
	dbtest.KeepTypeMap(t)
	sName, err := database.EnumTypeFrom[articleStatus]()
	if err != nil {
		t.Fatal(err)
	}
	iName, err := database.EnumTypeFrom[priority]()
	if err != nil {
		t.Fatal(err)
	}
	return database.BuildType(sName), database.BuildType(iName)
}

// EnumTypeFrom names the type after the enum's Go type and registers it,
// so a column can name it; the type reports the enum it stores.
//
// Ports: Database/Type/EnumTypeTest::testGetEnumClassString
func TestEnumTypeFromAndGoType(t *testing.T) {
	str, integer := enumTypes(t)
	if !strings.HasPrefix(str.Name(), "enum-github-com-gocake-dev-gocake-database-typetest-articlestatus") {
		t.Errorf("name = %q", str.Name())
	}
	if got := str.(*database.EnumType).EnumGoType(); got != reflect.TypeFor[articleStatus]() {
		t.Errorf("EnumGoType = %v", got)
	}
	if got := integer.(*database.EnumType).EnumGoType(); got != reflect.TypeFor[priority]() {
		t.Errorf("EnumGoType = %v", got)
	}
}

// A case, or a plain value naming one, is written as its backing value;
// numeric text names a case of an int-backed enum.
//
// Ports: Database/Type/EnumTypeTest::testToDatabaseEnum, Database/Type/EnumTypeTest::testToDatabaseValidValue
func TestEnumTypeToDatabase(t *testing.T) {
	str, integer := enumTypes(t)
	checkToDatabase(t, str, []conversion{{nil, nil}, {statusPublished, "Y"}, {"Y", "Y"}})
	checkToDatabase(t, integer, []conversion{{priorityHigh, int64(3)}, {3, int64(3)}, {"3", int64(3)}, {uint8(2), int64(2)}})
}

// Writing a value that is not a case must fail rather than store a value
// the application cannot read back; the message says which check failed.
//
// Ports: Database/Type/EnumTypeTest::testToDatabaseInValidValue, Database/Type/EnumTypeTest::testToDatabaseInValidValueType
func TestEnumTypeToDatabaseInvalid(t *testing.T) {
	str, integer := enumTypes(t)
	d := sqliteDriver(t)
	cases := []struct {
		typ  database.Type
		in   any
		want string
	}{
		{str, "invalid", "`invalid` is not a valid value for `typetest.articleStatus`"},
		{str, 1, "given value `1` of type `int` does not match associated `string` backed enum in `typetest.articleStatus`"},
		{str, articleStatus("Z"), "`Z` is not a valid value"},
		{str, gender("Y"), "does not match associated `string` backed enum"},
		{integer, "03", "given value `03` of type `string` does not match associated `int` backed enum"},
		{integer, 1.0, "of type `float64` does not match"},
		{integer, 10, "`10` is not a valid value for `typetest.priority`"},
	}
	for _, c := range cases {
		_, err := c.typ.ToDatabase(c.in, d)
		if !errors.Is(err, database.ErrTypeConversion) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s ToDatabase(%#v) error = %v, want %q", c.typ.Name(), c.in, err, c.want)
		}
	}
}

// Column values read as the enum's cases, whatever form the driver
// returns them in (int64, text, bytes).
//
// Ports: Database/Type/EnumTypeTest::testToPHPStringEnum, Database/Type/EnumTypeTest::testToPHPIntEnum
func TestEnumTypeToGo(t *testing.T) {
	str, integer := enumTypes(t)
	checkToGo(t, str, []conversion{{nil, nil}, {"Y", statusPublished}, {[]byte("N"), statusUnpublished}})
	checkToGo(t, integer, []conversion{{nil, nil}, {int64(3), priorityHigh}, {"3", priorityHigh}, {[]byte("1"), priorityLow}})
}

// A stored value that is no case is an error, not a silent zero value.
//
// Ports: Database/Type/EnumTypeTest::testToPHPInvalidEnumValue
func TestEnumTypeToGoInvalid(t *testing.T) {
	str, _ := enumTypes(t)
	if _, err := str.ToGo("Z", sqliteDriver(t)); !errors.Is(err, database.ErrTypeConversion) {
		t.Errorf("ToGo(Z) error = %v", err)
	}
}

// Request data becomes a case or nil, never an error: a form posting an
// unknown value leaves the field empty for validation to report.
//
// Ports: Database/Type/EnumTypeTest::testMarshalString, Database/Type/EnumTypeTest::testMarshalInteger
func TestEnumTypeMarshal(t *testing.T) {
	str, integer := enumTypes(t)
	checkMarshal(t, str, []conversion{
		{nil, nil}, {"", nil}, {"Y", statusPublished}, {statusPublished, statusPublished}, {"X", nil}, {1, nil},
	})
	name, err := database.EnumTypeFrom[gender]()
	if err != nil {
		t.Fatal(err)
	}
	checkMarshal(t, database.BuildType(name), []conversion{{"", gender("")}})
	checkMarshal(t, integer, []conversion{
		{nil, nil}, {"", nil}, {1, priorityLow}, {"1", priorityLow}, {"1.5", priorityLow}, {priorityMedium, priorityMedium},
		{10, nil}, {"Y", nil}, {true, nil}, {priority(9), nil},
	})
}

// Two cases with one value cannot both be read back, so such an enum is
// refused when the type is built.
func TestEnumTypeDuplicateValues(t *testing.T) {
	if _, err := database.NewEnumType[twice]("twice"); !errors.Is(err, database.ErrInvalidEnum) {
		t.Errorf("error = %v, want ErrInvalidEnum", err)
	}
}

type labelledStatus string

const (
	labelledPublished   labelledStatus = "Y"
	labelledUnpublished labelledStatus = "N"
	labelledPending     labelledStatus = "P"
	labelledDraft       labelledStatus = "D"
)

func (labelledStatus) EnumCases() []database.EnumCase[labelledStatus] {
	return []database.EnumCase[labelledStatus]{
		{Name: "Published", Value: labelledPublished, Label: "Article is published"},
		{Name: "Unpublished", Value: labelledUnpublished, Label: "Article is not published"},
		{Name: "PendingReview", Value: labelledPending},
		{Name: "Draft", Value: labelledDraft, Label: "Article is a draft", Context: "ArticleStatus"},
	}
}

func (s labelledStatus) Label() string { return database.EnumLabel(s) }

type plainStatus string

func (plainStatus) EnumCases() []database.EnumCase[plainStatus] {
	return []database.EnumCase[plainStatus]{{Name: "Published", Value: "Y"}, {Name: "Unpublished", Value: "N"}, {Name: "PendingReview", Value: "P"}}
}

func (s plainStatus) Label() string { return database.EnumLabel(s) }

var _ database.EnumLabeler = plainStatus("Y")

// A case without a label reads as its humanized name, so forms can list
// an enum's cases without the application writing a label for each.
//
// Ports: Database/Type/EnumLabelTraitTest::testLabelWithoutAttribute, Database/Type/EnumLabelTraitTest::testLabelIsCached
func TestEnumLabelWithoutLabel(t *testing.T) {
	for in, want := range map[plainStatus]string{"Y": "Published", "N": "Unpublished", "P": "Pending Review"} {
		if got := in.Label(); got != want {
			t.Errorf("%q.Label() = %q, want %q", in, got, want)
		}
		if again := in.Label(); again != want {
			t.Errorf("second %q.Label() = %q", in, again)
		}
	}
	if got := database.EnumLabel(plainStatus("Z")); got != "" {
		t.Errorf("label of a non-case = %q", got)
	}
}

// A case's own label wins; the other cases of the same enum still fall
// back to their names.
//
// Ports: Database/Type/EnumLabelTraitTest::testLabelWithAttribute, Database/Type/EnumLabelTraitTest::testLabelFallbackWithoutAttributeInMixedEnum, Database/Type/EnumLabelTraitTest::testLabelWithAttributeIsCached
func TestEnumLabelWithLabel(t *testing.T) {
	cases := map[labelledStatus]string{
		labelledPublished: "Article is published", labelledUnpublished: "Article is not published", labelledPending: "Pending Review",
	}
	for in, want := range cases {
		if got := in.Label(); got != want {
			t.Errorf("%q.Label() = %q, want %q", in, got, want)
		}
		if again := in.Label(); again != want {
			t.Errorf("second %q.Label() = %q", in, again)
		}
	}
}

// Labels belong to the enum, not to the case name: two enums with a
// case named alike keep their own labels.
//
// Ports: Database/Type/EnumLabelTraitTest::testDifferentEnumsWithSameValueHaveIndependentLabels
func TestEnumLabelIndependentEnums(t *testing.T) {
	for range 2 {
		if got := plainStatus("Y").Label(); got != "Published" {
			t.Errorf("plain = %q", got)
		}
		if got := labelledPublished.Label(); got != "Article is published" {
			t.Errorf("labelled = %q", got)
		}
	}
}

type domainStatus string

const (
	domainPublished   domainStatus = "Y"
	domainUnpublished domainStatus = "N"
)

func (domainStatus) EnumCases() []database.EnumCase[domainStatus] {
	return []database.EnumCase[domainStatus]{
		{Name: "Published", Value: domainPublished, Label: "Article is published in the news domain", Context: "Article", Domain: "news"},
		{Name: "Unpublished", Value: domainUnpublished, Label: "Article is unpublished in the news domain", Domain: "news"},
	}
}

func (s domainStatus) Label() string { return database.EnumLabel(s) }

func resetEnumI18n(t *testing.T) {
	t.Helper()
	origLocale := i18n.GetLocale()
	t.Cleanup(func() {
		i18n.Clear()
		i18n.SetLocale(origLocale)
	})
	i18n.Clear()
}

// Both humanized fallback labels and explicit labels pass through i18n translation.
//
// Ports: Database/Type/EnumLabelTraitTest::testLabelPassesThroughI18nTranslation
func TestEnumLabelPassesThroughI18nTranslation(t *testing.T) {
	resetEnumI18n(t)
	i18n.SetTranslator("default", func(context.Context) (*i18n.Package, error) {
		pkg := i18n.NewPackage(i18n.DefaultFormatterName, "", nil)
		pkg.SetMessages(map[string]i18n.MessageEntry{
			"Published":            {Singular: "Publié"},
			"Pending Review":       {Singular: "En attente de révision"},
			"Article is published": {Singular: "L'article est publié"},
		})
		return pkg, nil
	}, "fr_FR")
	i18n.SetLocale("fr_FR")

	if got := plainStatus("Y").Label(); got != "Publié" {
		t.Errorf("plainStatus Published = %q, want Publié", got)
	}
	if got := plainStatus("P").Label(); got != "En attente de révision" {
		t.Errorf("plainStatus PendingReview = %q, want En attente de révision", got)
	}
	if got := labelledPublished.Label(); got != "L'article est publié" {
		t.Errorf("labelledStatus Published = %q, want L'article est publié", got)
	}
}

// Enum cases specifying a translation Context look up contextual entries.
//
// Ports: Database/Type/EnumLabelTraitTest::testLabelWithAttributeContextUsesTranslationContext
func TestEnumLabelWithAttributeContextUsesTranslationContext(t *testing.T) {
	resetEnumI18n(t)
	i18n.SetTranslator("default", func(context.Context) (*i18n.Package, error) {
		pkg := i18n.NewPackage(i18n.DefaultFormatterName, "", nil)
		pkg.SetMessages(map[string]i18n.MessageEntry{
			"Article is a draft": {
				Contexts: map[string]i18n.ContextValue{
					"ArticleStatus": {Singular: "Article est un brouillon"},
				},
				ContextOrder: []string{"ArticleStatus"},
			},
		})
		return pkg, nil
	}, "fr_FR")
	i18n.SetLocale("fr_FR")

	if got := labelledDraft.Label(); got != "Article est un brouillon" {
		t.Errorf("labelledDraft.Label() = %q, want Article est un brouillon", got)
	}
}

// Enum cases specifying a translation Domain (with or without Context) query that domain.
//
// Ports: Database/Type/EnumLabelTraitTest::testLabelWithAttributeUsesDomain
func TestEnumLabelWithAttributeUsesDomain(t *testing.T) {
	resetEnumI18n(t)
	i18n.SetTranslator("news", func(context.Context) (*i18n.Package, error) {
		pkg := i18n.NewPackage(i18n.DefaultFormatterName, "", nil)
		pkg.SetMessages(map[string]i18n.MessageEntry{
			"Article is published in the news domain": {
				Contexts: map[string]i18n.ContextValue{
					"Article": {Singular: "Un article est publié dans la presse."},
				},
				ContextOrder: []string{"Article"},
			},
			"Article is unpublished in the news domain": {
				Singular: "Un article est non publié dans la presse.",
			},
		})
		return pkg, nil
	}, "fr_FR")
	i18n.SetLocale("fr_FR")

	if got := domainPublished.Label(); got != "Un article est publié dans la presse." {
		t.Errorf("domainPublished.Label() = %q", got)
	}
	if got := domainUnpublished.Label(); got != "Un article est non publié dans la presse." {
		t.Errorf("domainUnpublished.Label() = %q", got)
	}
}

type enumArticle struct {
	ID        int64         `db:"id,primaryKey"`
	AuthorID  int64         `db:"author_id"`
	Title     string        `db:"title"`
	Body      string        `db:"body"`
	Published articleStatus `db:"published"`
}

type enumFeaturedTag struct {
	TagID    int64    `db:"tag_id,primaryKey"`
	Priority priority `db:"priority"`
}

func setupEnumORMTables(t *testing.T, kind, dsn string) (*orm.Table[enumArticle], *orm.Table[enumFeaturedTag]) {
	t.Helper()
	dbtest.KeepTypeMap(t)

	conn, err := database.Open(kind, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	connName := "enum_orm_" + kind + "_" + strings.ReplaceAll(t.Name(), "/", "_")
	if err := datasource.SetConnection(connName, conn); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(connName) })

	pk := "INTEGER PRIMARY KEY AUTOINCREMENT"
	switch kind {
	case "postgres":
		pk = "SERIAL PRIMARY KEY"
	case "mysql":
		pk = "INTEGER AUTO_INCREMENT PRIMARY KEY"
	}

	ctx := context.Background()
	for _, stmt := range []string{
		"CREATE TABLE articles (id " + pk + ", author_id INTEGER, title VARCHAR(255), body TEXT, published VARCHAR(1))",
		"INSERT INTO articles (author_id, title, body, published) VALUES (1, 'First', 'Body 1', 'Y'), (3, 'Second', 'Body 2', 'Y'), (1, 'Third', 'Body 3', 'Y')",
		"CREATE TABLE featured_tags (tag_id INTEGER PRIMARY KEY, priority INTEGER)",
		"INSERT INTO featured_tags (tag_id, priority) VALUES (1, 1), (2, 2), (3, 3)",
	} {
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}

	strEnumName, err := database.EnumTypeFrom[articleStatus]()
	if err != nil {
		t.Fatal(err)
	}
	intEnumName, err := database.EnumTypeFrom[priority]()
	if err != nil {
		t.Fatal(err)
	}

	articles := orm.NewTable[enumArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
	s, err := articles.Schema(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetColumnType("published", strEnumName); err != nil {
		t.Fatal(err)
	}

	featuredTags := orm.NewTable[enumFeaturedTag](orm.TableConfig{Alias: "FeaturedTags", Table: "featured_tags", Connection: connName, PrimaryKey: []string{"tag_id"}})
	fs, err := featuredTags.Schema(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.SetColumnType("priority", intEnumName); err != nil {
		t.Fatal(err)
	}

	return articles, featuredTags
}

// String-backed enum fields marshal from either an enum value or its backing
// string, save to the database, and hydrate back as the enum type.
//
// Ports: Database/Type/EnumTypeTest::testDtringEnumField, Database/Type/EnumTypeTest::testStringEnumFieldWithBackingType
func TestEnumTypeORMStringField(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles, _ := setupEnumORMTables(t, kind, dsn)
		ctx := context.Background()

		for _, input := range []any{statusPublished, "Y"} {
			entity, err := articles.NewEntity(ctx, map[string]any{
				"author_id": 1,
				"title":     "My Title",
				"body":      "My post",
				"published": input,
			})
			if err != nil {
				t.Fatalf("NewEntity(%#v): %v", input, err)
			}
			if _, err := articles.Save(ctx, entity); err != nil {
				t.Fatalf("Save(%#v): %v", input, err)
			}
			if entity.Published != statusPublished {
				t.Errorf("saved entity.Published = %#v, want %#v", entity.Published, statusPublished)
			}
			got, err := articles.Get(ctx, entity.ID)
			if err != nil {
				t.Fatalf("Get(%d): %v", entity.ID, err)
			}
			if got.Published != statusPublished {
				t.Errorf("fetched Published = %#v, want %#v", got.Published, statusPublished)
			}
		}
	})
}

// Int-backed enum fields marshal from either an enum value or its backing
// integer, save to the database, and hydrate back as the enum type.
//
// Ports: Database/Type/EnumTypeTest::testIntEnumField, Database/Type/EnumTypeTest::testIntEnumFieldWithBackingType
func TestEnumTypeORMIntField(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, featuredTags := setupEnumORMTables(t, kind, dsn)
		ctx := context.Background()

		cases := []struct {
			tagID int64
			input any
		}{
			{4, priorityMedium},
			{5, 2},
		}
		for _, tc := range cases {
			entity, err := featuredTags.NewEntity(ctx, map[string]any{
				"tag_id":   tc.tagID,
				"priority": tc.input,
			})
			if err != nil {
				t.Fatalf("NewEntity(%#v): %v", tc.input, err)
			}
			if _, err := featuredTags.Save(ctx, entity); err != nil {
				t.Fatalf("Save(%#v): %v", tc.input, err)
			}
			if entity.Priority != priorityMedium {
				t.Errorf("saved entity.Priority = %#v, want %#v", entity.Priority, priorityMedium)
			}
			got, err := featuredTags.Get(ctx, tc.tagID)
			if err != nil {
				t.Fatalf("Get(%d): %v", tc.tagID, err)
			}
			if got.Priority != priorityMedium {
				t.Errorf("fetched Priority = %#v, want %#v", got.Priority, priorityMedium)
			}
		}
	})
}

// Updating an existing entity's enum field persists the new backing value and
// reads back the updated enum case.
//
// Ports: Database/Type/EnumTypeTest::testUpdateEnumField
func TestEnumTypeORMUpdateField(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles, _ := setupEnumORMTables(t, kind, dsn)
		ctx := context.Background()

		entity, err := articles.Get(ctx, int64(1))
		if err != nil {
			t.Fatalf("Get(1): %v", err)
		}
		if entity.Published != statusPublished {
			t.Fatalf("initial Published = %#v, want %#v", entity.Published, statusPublished)
		}

		entity.Published = statusUnpublished
		if _, err := articles.Save(ctx, entity); err != nil {
			t.Fatalf("Save updated: %v", err)
		}
		if entity.Published != statusUnpublished {
			t.Errorf("after Save Published = %#v, want %#v", entity.Published, statusUnpublished)
		}

		refetched, err := articles.Get(ctx, int64(1))
		if err != nil {
			t.Fatalf("Get(1) after update: %v", err)
		}
		if refetched.Published != statusUnpublished {
			t.Errorf("refetched Published = %#v, want %#v", refetched.Published, statusUnpublished)
		}
	})
}
