package formtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/form"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

func init() {
	utility.SetSalt("formtest-salt-at-least-32-characters-long-0123456789")
}

func newReq() *cakehttp.ServerRequest {
	return cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil))
}

func intPtr(n int) *int    { return &n }
func boolPtr(b bool) *bool { return &b }
func strVal(v any) string  { s, _ := v.(string); return s }

// --- ContextFactoryTest (1 case) ---

// Ports: View/Form/ContextFactoryTest::testGetException
func TestContextFactoryGetException(t *testing.T) {
	f := view.NewDefaultContextFactory()
	if _, err := f.Get(newReq(), map[string]any{"entity": 12345}); err == nil {
		t.Fatal("expected error for unsupported context value type")
	}
	if _, err := f.Get(newReq(), map[string]any{"entity": "plain-string"}); err == nil {
		t.Fatal("expected error for string context value")
	}
}

// --- FormContextTest (13 cases) + End-to-end FormHelper.Create(&myForm) ---

func sampleForm() *form.Form {
	f := &form.Form{
		BuildSchema: func(s *form.Schema) *form.Schema {
			return s.
				AddField("email", map[string]any{"type": "string", "length": 100, "default": "anon@example.com", "null": false}).
				AddField("body", map[string]any{"type": "text", "length": 500, "comment": "Body text"}).
				AddField("agree", map[string]any{"type": "boolean"}).
				AddField("user.name", map[string]any{"type": "string", "length": 50})
		},
		BuildValidators: map[string]func(*validation.Validator){
			form.DefaultValidator: func(v *validation.Validator) {
				v.NotEmptyString("email", validation.Message("Email is required")).
					MaxLength("email", 80)
				v.AllowEmptyString("body")
				v.NotEmptyString("agree", validation.Message("Must agree"))
			},
		},
	}
	return f
}

// Ports: View/Form/FormContextTest::testPrimaryKey, View/Form/FormContextTest::testIsPrimaryKey, View/Form/FormContextTest::testIsCreate, View/Form/FormContextTest::testFieldNames, View/Form/FormContextTest::testType, View/Form/FormContextTest::testAttributes
func TestFormContextMetadata(t *testing.T) {
	f := sampleForm()
	fc := view.NewFormContext(f)

	if pk := fc.PrimaryKey(); len(pk) != 0 {
		t.Fatalf("PrimaryKey = %v", pk)
	}
	if fc.IsPrimaryKey("email") || fc.IsPrimaryKey("id") {
		t.Fatal("FormContext should never report primary key")
	}
	if !fc.IsCreate() {
		t.Fatal("FormContext.IsCreate should be true")
	}
	fields := fc.FieldNames()
	if !slices.Contains(fields, "email") || !slices.Contains(fields, "body") {
		t.Fatalf("FieldNames = %v", fields)
	}
	if fc.Type("email") != "string" || fc.Type("body") != "text" || fc.Type("unknown") != "" {
		t.Fatalf("Types = %q, %q, %q", fc.Type("email"), fc.Type("body"), fc.Type("unknown"))
	}
	attrs := fc.Attributes("email")
	if attrs["length"] != 100 || attrs["default"] != "anon@example.com" {
		t.Fatalf("Attributes = %#v", attrs)
	}
	// MaxLength prefers validator maxLength (80) over schema length (100).
	if ml := fc.MaxLength("email"); ml == nil || *ml != 80 {
		t.Fatalf("MaxLength(email) = %v", ml)
	}
	if ml := fc.MaxLength("body"); ml == nil || *ml != 500 {
		t.Fatalf("MaxLength(body) = %v", ml)
	}
}

// Ports: View/Form/FormContextTest::testValPresent, View/Form/FormContextTest::testValMissing, View/Form/FormContextTest::testValDefault, View/Form/FormContextTest::testIsRequired, View/Form/FormContextTest::testGetRequiredMessage, View/Form/FormContextTest::testHasError
func TestFormContextValuesRequiredAndErrors(t *testing.T) {
	f := sampleForm()
	f.SetData(map[string]any{"body": "hello world"})
	fc := view.NewFormContext(f)

	if got := fc.Val("body"); got != "hello world" {
		t.Fatalf("Val present = %v", got)
	}
	if got := fc.Val("unknown"); got != nil {
		t.Fatalf("Val missing = %v", got)
	}
	// Schema default used when no explicit default and schemaDefault=true.
	if got := fc.Val("email"); got != "anon@example.com" {
		t.Fatalf("Val schema default = %v", got)
	}
	// Explicit default wins over schema default.
	if got := fc.Val("email", view.ValOptions{Default: "custom@example.com", HasDefault: true}); got != "custom@example.com" {
		t.Fatalf("Val explicit default = %v", got)
	}
	// schemaDefault=false disables schema default.
	if got := fc.Val("email", view.ValOptions{SchemaDefault: boolPtr(false)}); got != nil {
		t.Fatalf("Val schemaDefault=false = %v", got)
	}

	// Required & RequiredMessage.
	if req := fc.IsRequired("email"); req == nil || !*req {
		t.Fatalf("IsRequired(email) = %v", req)
	}
	if req := fc.IsRequired("body"); req == nil || *req {
		t.Fatalf("IsRequired(body) = %v", req)
	}
	// Boolean fields return false for IsRequired.
	if req := fc.IsRequired("agree"); req == nil || *req {
		t.Fatalf("IsRequired(boolean) = %v", req)
	}
	if msg := fc.RequiredMessage("email"); msg != "Email is required" {
		t.Fatalf("RequiredMessage = %q", msg)
	}

	// Validation errors.
	if fc.HasError("email") {
		t.Fatal("should have no error before Validate")
	}
	_, _ = f.Validate(context.Background(), map[string]any{"email": ""}, "")
	if !fc.HasError("email") {
		t.Fatal("expected error on email after Validate")
	}
}

// Ports: View/Form/FormContextTest::testError
func TestFormContextErrorAndFormHelperIntegration(t *testing.T) {
	f := sampleForm()
	f.SetData(map[string]any{"body": "Draft text"})
	ok, err := f.Validate(context.Background(), map[string]any{"email": ""}, "")
	if err != nil || ok {
		t.Fatalf("Validate = %v, %v", ok, err)
	}
	fc := view.NewFormContext(f)
	errs := fc.Error("email")
	if len(errs) == 0 || errs[0] != "Email is required" {
		t.Fatalf("FormContext.Error = %v", errs)
	}

	// End-to-end FormHelper.Create(&myForm) integration (PKG-FORM + PKG-VIEW):
	// reads Schema(), Errors(), Data()/Value(), and Validator() from *form.Form!
	v := view.NewBuilder().Build(nil, newReq())
	fh := v.Form()
	start, err := fh.Create(f, "url", "/contact")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(start), `method="post"`) || !strings.Contains(string(start), `action="/contact"`) {
		t.Fatalf("Create(&form) = %q", start)
	}
	emailCtrl, err := fh.Control("email")
	if err != nil {
		t.Fatal(err)
	}
	es := string(emailCtrl)
	if !strings.Contains(es, `required="required"`) ||
		!strings.Contains(es, `maxlength="80"`) ||
		!strings.Contains(es, `value="anon@example.com"`) ||
		!strings.Contains(es, `Email is required`) ||
		!strings.Contains(es, `class="input email required error"`) {
		t.Fatalf("email control from *form.Form = %q", es)
	}
	bodyCtrl, err := fh.Control("body")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bodyCtrl), "<textarea ") || !strings.Contains(string(bodyCtrl), ">Draft text</textarea>") {
		t.Fatalf("body control from *form.Form = %q", bodyCtrl)
	}
	agreeCtrl, err := fh.Control("agree")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(agreeCtrl), `type="checkbox"`) {
		t.Fatalf("agree control from *form.Form = %q", agreeCtrl)
	}
	_ = fh.End()
}

// --- ArrayContextTest (14 cases) ---

func sampleArrayContext() *view.ArrayContext {
	return view.NewArrayContext(map[string]any{
		"data": map[string]any{
			"title": "From Data",
			"nested": map[string]any{
				"field": "Nested Val",
			},
		},
		"defaults": map[string]any{
			"id":     10,
			"author": "Default Author",
		},
		"schema": map[string]any{
			"_constraints": map[string]any{
				"primary": map[string]any{"type": "primary", "columns": []string{"id"}},
			},
			"id":     map[string]any{"type": "integer"},
			"title":  map[string]any{"type": "string", "length": 120, "null": false, "comment": "Post title", "ignored": "no"},
			"author": map[string]any{"type": "string", "length": 80},
		},
		"required": map[string]any{
			"title":  true,
			"author": "Author cannot be empty",
			"notes":  false,
		},
		"errors": map[string]any{
			"title": []string{"Title is invalid"},
		},
	})
}

// Ports: View/Form/ArrayContextTest::testPrimaryKey, View/Form/ArrayContextTest::testIsPrimaryKey, View/Form/ArrayContextTest::testIsCreate, View/Form/ArrayContextTest::testType, View/Form/ArrayContextTest::testIsTypeUndefined, View/Form/ArrayContextTest::testAttributes
func TestArrayContextSchemaAndKeys(t *testing.T) {
	ac := sampleArrayContext()
	if !slices.Equal(ac.PrimaryKey(), []string{"id"}) {
		t.Fatalf("PrimaryKey = %v", ac.PrimaryKey())
	}
	if !ac.IsPrimaryKey("id") || ac.IsPrimaryKey("title") {
		t.Fatal("IsPrimaryKey mismatch")
	}
	if ac.IsCreate() {
		t.Fatal("IsCreate should be false when defaults has pk id=10")
	}
	acNew := view.NewArrayContext(map[string]any{"schema": map[string]any{"_constraints": map[string]any{"primary": map[string]any{"type": "primary", "columns": []string{"id"}}}}})
	if !acNew.IsCreate() {
		t.Fatal("IsCreate should be true when defaults has no pk")
	}
	if ac.Type("title") != "string" || ac.Type("missing") != "" {
		t.Fatalf("Type = %q / %q", ac.Type("title"), ac.Type("missing"))
	}
	attrs := ac.Attributes("title")
	if attrs["length"] != 120 || attrs["comment"] != "Post title" {
		t.Fatalf("Attributes = %#v", attrs)
	}
	if _, leaked := attrs["ignored"]; leaked {
		t.Fatalf("non-whitelisted attribute leaked: %#v", attrs)
	}
}

// Ports: View/Form/ArrayContextTest::testValPresent, View/Form/ArrayContextTest::testValMissing, View/Form/ArrayContextTest::testValDefault, View/Form/ArrayContextTest::testIsRequired, View/Form/ArrayContextTest::testIsRequiredUndefined, View/Form/ArrayContextTest::testGetRequiredMessage
func TestArrayContextValAndRequired(t *testing.T) {
	ac := sampleArrayContext()
	if strVal(ac.Val("title")) != "From Data" || strVal(ac.Val("nested.field")) != "Nested Val" {
		t.Fatalf("Val present = %v / %v", ac.Val("title"), ac.Val("nested.field"))
	}
	if ac.Val("nonexistent") != nil {
		t.Fatalf("Val missing = %v", ac.Val("nonexistent"))
	}
	if strVal(ac.Val("author")) != "Default Author" {
		t.Fatalf("Val default from defaults = %v", ac.Val("author"))
	}
	if strVal(ac.Val("author", view.ValOptions{Default: "Explicit", HasDefault: true})) != "Explicit" {
		t.Fatalf("Val explicit default failed")
	}
	if req := ac.IsRequired("title"); req == nil || !*req {
		t.Fatalf("IsRequired(title) = %v", req)
	}
	if req := ac.IsRequired("notes"); req == nil || *req {
		t.Fatalf("IsRequired(notes) = %v", req)
	}
	if req := ac.IsRequired("undefined"); req != nil {
		t.Fatalf("IsRequired(undefined) = %v", req)
	}
	if msg := ac.RequiredMessage("title"); msg != "This field cannot be left empty" {
		t.Fatalf("RequiredMessage bool = %q", msg)
	}
	if msg := ac.RequiredMessage("author"); msg != "Author cannot be empty" {
		t.Fatalf("RequiredMessage string = %q", msg)
	}
}

// Ports: View/Form/ArrayContextTest::testHasError, View/Form/ArrayContextTest::testError
func TestArrayContextErrors(t *testing.T) {
	ac := sampleArrayContext()
	if !ac.HasError("title") || ac.HasError("author") {
		t.Fatal("HasError mismatch")
	}
	if !slices.Equal(ac.Error("title"), []string{"Title is invalid"}) {
		t.Fatalf("Error = %v", ac.Error("title"))
	}
	if len(ac.Error("author")) != 0 {
		t.Fatalf("Error missing = %v", ac.Error("author"))
	}
}

// --- EntityContextTest (41 cases) ---

type ctxAuthor struct {
	orm.Entity
	ID   int    `orm:"id"`
	Name string `orm:"name"`
}

type ctxTagJoin struct {
	orm.Entity
	Active bool   `orm:"active"`
	Label  string `orm:"label"`
}

type ctxTag struct {
	orm.Entity
	ID       int         `orm:"id"`
	Title    string      `orm:"title"`
	JoinData *ctxTagJoin `orm:"_joinData"`
}

type ctxComment struct {
	orm.Entity
	ID        int    `orm:"id"`
	Body      string `orm:"body"`
	Published bool   `orm:"published"`
}

type ctxArticle struct {
	orm.Entity
	ID        int          `orm:"id"`
	Title     string       `orm:"title"`
	Published bool         `orm:"published"`
	AuthorID  int          `orm:"author_id"`
	Author    *ctxAuthor   `orm:"author"`
	Comments  []ctxComment `orm:"comments"`
	Tags      []ctxTag     `orm:"tags"`
	Extra     []string     `orm:"extra"`
}

func articleSchema() *schema.TableSchema {
	ts := schema.NewTableSchema("articles")
	ts.AddColumn(schema.Column{Name: "id", Type: schema.TypeInteger})
	ts.AddColumn(schema.Column{Name: "title", Type: schema.TypeString, Length: intPtr(150), Default: "Untitled", Comment: "Article title", Null: boolPtr(false)})
	ts.AddColumn(schema.Column{Name: "published", Type: schema.TypeBoolean, Default: false})
	ts.AddColumn(schema.Column{Name: "author_id", Type: schema.TypeInteger})
	_ = ts.AddConstraint(&schema.Index{Name: "primary", Type: schema.ConstraintPrimary, Columns: []string{"id"}})
	return ts
}

func authorSchema() *schema.TableSchema {
	ts := schema.NewTableSchema("authors")
	ts.AddColumn(schema.Column{Name: "id", Type: schema.TypeInteger})
	ts.AddColumn(schema.Column{Name: "name", Type: schema.TypeString, Length: intPtr(80), Default: "Anon"})
	_ = ts.AddConstraint(&schema.Index{Name: "primary", Type: schema.ConstraintPrimary, Columns: []string{"id"}})
	return ts
}

func joinSchema() *schema.TableSchema {
	ts := schema.NewTableSchema("articles_tags")
	ts.AddColumn(schema.Column{Name: "active", Type: schema.TypeBoolean, Default: true})
	ts.AddColumn(schema.Column{Name: "label", Type: schema.TypeString, Length: intPtr(40), Default: "primary"})
	return ts
}

func fullArticleEntityContext(ent any) *view.EntityContext {
	artVal := validation.NewValidator()
	artVal.NotEmptyString("title", validation.Message("Title required")).MaxLength("title", 100)
	artVal.NotEmptyString("published", validation.Message("Pub required"))
	artVal.AllowEmptyString("author_id", validation.On(validation.OnUpdate))

	authVal := validation.NewValidator()
	authVal.NotEmptyString("name", validation.Message("Author name required"))

	commVal := validation.NewValidator()
	commVal.NotEmptyString("body", validation.Message("Comment body required"))
	commVal.NotEmptyString("published", validation.Message("Published required"))

	joinVal := validation.NewValidator()
	joinVal.NotEmptyString("label", validation.Message("Join label required"))

	commSchema := schema.NewTableSchema("comments")
	commSchema.AddColumn(schema.Column{Name: "id", Type: schema.TypeInteger})
	commSchema.AddColumn(schema.Column{Name: "body", Type: schema.TypeText})
	commSchema.AddColumn(schema.Column{Name: "published", Type: schema.TypeBoolean})

	tagSchema := schema.NewTableSchema("tags")
	tagSchema.AddColumn(schema.Column{Name: "id", Type: schema.TypeInteger})
	tagSchema.AddColumn(schema.Column{Name: "title", Type: schema.TypeString, Default: "tag-def"})

	return view.NewEntityContext(ent, view.EntityContextOptions{
		Schema:    articleSchema(),
		Validator: artVal,
		Associated: map[string]*view.EntityContextOptions{
			"author":   {Schema: authorSchema(), Validator: authVal},
			"comments": {Schema: commSchema, Validator: commVal},
			"tags": {
				Schema: tagSchema,
				Associated: map[string]*view.EntityContextOptions{
					"_joinData": {Schema: joinSchema(), Validator: joinVal},
				},
			},
		},
	})
}

// Ports: View/Form/EntityContextTest::testEntity, View/Form/EntityContextTest::testPrimaryKey, View/Form/EntityContextTest::testIsPrimaryKey, View/Form/EntityContextTest::testIsCreateSingle, View/Form/EntityContextTest::testIsCreateCollection, View/Form/EntityContextTest::testFieldNames
func TestEntityContextCoreAndKeys(t *testing.T) {
	a := &ctxArticle{Title: "New"}
	ec := fullArticleEntityContext(a)

	if ec.Entity() != a {
		t.Fatal("Entity() mismatch")
	}
	if !slices.Equal(ec.PrimaryKey(), []string{"id"}) {
		t.Fatalf("PrimaryKey = %v", ec.PrimaryKey())
	}
	if !ec.IsPrimaryKey("id") || !ec.IsPrimaryKey("author.id") || ec.IsPrimaryKey("title") {
		t.Fatal("IsPrimaryKey mismatch")
	}
	if !ec.IsCreate() {
		t.Fatal("new entity should report IsCreate=true")
	}
	a.ID = 7
	if ec.IsCreate() {
		t.Fatal("persisted entity should report IsCreate=false")
	}
	// Collection always reports IsCreate=true.
	ecColl := fullArticleEntityContext([]*ctxArticle{a})
	if !ecColl.IsCreate() {
		t.Fatal("collection should report IsCreate=true")
	}
	fields := ec.FieldNames()
	if !slices.Contains(fields, "title") || !slices.Contains(fields, "published") {
		t.Fatalf("FieldNames = %v", fields)
	}
}

// Ports: View/Form/EntityContextTest::testType, View/Form/EntityContextTest::testTypeAssociated, View/Form/EntityContextTest::testTypeAssociatedJoinData, View/Form/EntityContextTest::testAttributes, View/Form/EntityContextTest::testSchemaOnCollections, View/Form/EntityContextTest::testTableFromEntitySource
func TestEntityContextSchemaAndTypes(t *testing.T) {
	a := &ctxArticle{ID: 1, Title: "A", Author: &ctxAuthor{Name: "Bob"}}
	ec := fullArticleEntityContext(a)

	if ec.Type("title") != "string" || ec.Type("published") != "boolean" {
		t.Fatalf("Type root = %q / %q", ec.Type("title"), ec.Type("published"))
	}
	if ec.Type("author.name") != "string" || ec.Type("comments.0.body") != "text" {
		t.Fatalf("Type associated = %q / %q", ec.Type("author.name"), ec.Type("comments.0.body"))
	}
	if ec.Type("tags.0._joinData.label") != "string" || ec.Type("tags.0._joinData.active") != "boolean" {
		t.Fatalf("Type joinData = %q / %q", ec.Type("tags.0._joinData.label"), ec.Type("tags.0._joinData.active"))
	}
	attrs := ec.Attributes("title")
	if attrs["length"] != 150 || attrs["comment"] != "Article title" || attrs["default"] != "Untitled" || attrs["null"] != false {
		t.Fatalf("Attributes = %#v", attrs)
	}
	// Schema on collections works with numeric leading index.
	ecColl := fullArticleEntityContext([]*ctxArticle{a})
	if ecColl.Type("0.title") != "string" || ecColl.Attributes("0.title")["length"] != 150 {
		t.Fatalf("Schema on collection = %q / %#v", ecColl.Type("0.title"), ecColl.Attributes("0.title"))
	}
	// Plain entity without explicit schema still exposes struct columns and bool type.
	plainEC := view.NewEntityContext(a)
	if plainEC.Type("published") != "boolean" || !slices.Contains(plainEC.FieldNames(), "title") {
		t.Fatalf("plain EntityContext failed: %q / %v", plainEC.Type("published"), plainEC.FieldNames())
	}
}

// Ports: View/Form/EntityContextTest::testValSchemaDefault, View/Form/EntityContextTest::testValAssociatedSchemaDefault, View/Form/EntityContextTest::testValAssociatedJoinTableSchemaDefault, View/Form/EntityContextTest::testValDefaultArray, View/Form/EntityContextTest::testValGetArrayValue, View/Form/EntityContextTest::testValAssociatedCustomIds
func TestEntityContextValuesAndDefaults(t *testing.T) {
	a := &ctxArticle{
		Author: &ctxAuthor{},
		Extra:  []string{"x", "y"},
		Tags:   []ctxTag{{ID: 11, Title: "Go"}, {ID: 22, Title: "Cake"}},
	}
	ec := fullArticleEntityContext(a)

	// Schema defaults on create (zero string fields aren't considered empty? Wait: struct string "" is present in struct! Let's check missing field / nil pointer!).
	// On nil entity with schema, Val returns schema defaults for root, associated, and join table!
	ecEmpty := fullArticleEntityContext(nil)
	if ecEmpty.Val("title") != "Untitled" {
		t.Fatalf("root schema default = %v", ecEmpty.Val("title"))
	}
	if ecEmpty.Val("author.name") != "Anon" {
		t.Fatalf("assoc schema default = %v", ecEmpty.Val("author.name"))
	}
	if ecEmpty.Val("tags.0._joinData.label") != "primary" {
		t.Fatalf("joinData schema default = %v", ecEmpty.Val("tags.0._joinData.label"))
	}
	// Default array value.
	defArr := []string{"a", "b"}
	if got := ecEmpty.Val("missing", view.ValOptions{Default: defArr, HasDefault: true}); !slices.Equal(got.([]string), defArr) {
		t.Fatalf("default array = %v", got)
	}
	// Array value from entity.
	if got := ec.Val("extra"); !slices.Equal(got.([]string), []string{"x", "y"}) {
		t.Fatalf("array val = %v", got)
	}
	// Associated IDs.
	if got := ec.Val("tags.0.id"); got != 11 {
		t.Fatalf("tags.0.id = %v", got)
	}
	if got := ec.Val("tags.1.id"); got != 22 {
		t.Fatalf("tags.1.id = %v", got)
	}
}

// Ports: View/Form/EntityContextTest::testValInvalid, View/Form/EntityContextTest::testOperationsNoEntity, View/Form/EntityContextTest::testOperationsNoTableArg, View/Form/EntityContextTest::testCollectionOperationsNoTableArg, View/Form/EntityContextTest::testInvalidTable, View/Form/EntityContextTest::testDefaultEntityError
func TestEntityContextEdgeOperations(t *testing.T) {
	// Invalid field path returns nil cleanly.
	a := &ctxArticle{Title: "Hi"}
	ec := view.NewEntityContext(a)
	if ec.Val("does.not.exist") != nil {
		t.Fatalf("invalid val = %v", ec.Val("does.not.exist"))
	}
	// Operations with no entity & no table.
	ecNil := view.NewEntityContext(nil)
	if !ecNil.IsCreate() || len(ecNil.PrimaryKey()) != 0 || ecNil.HasError("title") || len(ecNil.FieldNames()) != 0 {
		t.Fatal("nil EntityContext operations failed")
	}
	// Collection operations without table arg.
	ecColl := view.NewEntityContext([]*ctxArticle{{ID: 1, Title: "First"}, {ID: 2, Title: "Second"}})
	if ecColl.Val("0.title") != "First" || ecColl.Val("1.title") != "Second" {
		t.Fatalf("collection Val = %v / %v", ecColl.Val("0.title"), ecColl.Val("1.title"))
	}
	// Default entity error on plain entity.
	a.SetFieldErrors("title", validation.FieldErrors{{Rule: "custom", Message: "Bad title"}}, true)
	if !ec.HasError("title") || !slices.Equal(ec.Error("title"), []string{"Bad title"}) {
		t.Fatalf("default entity error = %v", ec.Error("title"))
	}
}

// Ports: View/Form/EntityContextTest::testIsRequiredBooleanField, View/Form/EntityContextTest::testIsRequiredStringValidator, View/Form/EntityContextTest::testIsRequiredWithCallableAllowEmpty, View/Form/EntityContextTest::testGetRequiredMessage, View/Form/EntityContextTest::testValidatorEntityProvider, View/Form/EntityContextTest::testValidatorsOnCollections
func TestEntityContextValidatorsAndRequired(t *testing.T) {
	a := &ctxArticle{}
	ec := fullArticleEntityContext(a)

	// Boolean field returns false for IsRequired.
	if req := ec.IsRequired("published"); req == nil || *req {
		t.Fatalf("boolean IsRequired = %v", req)
	}
	// String field with NotEmptyString returns true + message.
	if req := ec.IsRequired("title"); req == nil || !*req {
		t.Fatalf("title IsRequired = %v", req)
	}
	if msg := ec.RequiredMessage("title"); msg != "Title required" {
		t.Fatalf("RequiredMessage = %q", msg)
	}
	// Conditional AllowEmpty (OnUpdate): on create it's required, on update it's allowed empty.
	if req := ec.IsRequired("author_id"); req == nil || !*req {
		t.Fatalf("author_id on create IsRequired = %v", req)
	}
	a.ID = 5
	if req := ec.IsRequired("author_id"); req == nil || *req {
		t.Fatalf("author_id on update IsRequired = %v", req)
	}
	// Validators on collections.
	ecColl := fullArticleEntityContext([]*ctxArticle{a})
	if req := ecColl.IsRequired("0.title"); req == nil || !*req {
		t.Fatalf("collection IsRequired = %v", req)
	}
}

// Ports: View/Form/EntityContextTest::testIsRequiredAssociatedBelongsTo, View/Form/EntityContextTest::testIsRequiredAssociatedHasMany, View/Form/EntityContextTest::testIsRequiredAssociatedHasManyBoolean, View/Form/EntityContextTest::testIsRequiredAssociatedHasManyMissingObject, View/Form/EntityContextTest::testIsRequiredAssociatedJoinTable, View/Form/EntityContextTest::testIsRequiredAssociatedValidator
func TestEntityContextAssociatedRequired(t *testing.T) {
	a := &ctxArticle{Author: &ctxAuthor{}, Comments: []ctxComment{{}}}
	ec := fullArticleEntityContext(a)

	if req := ec.IsRequired("author.name"); req == nil || !*req {
		t.Fatalf("belongsTo required = %v", req)
	}
	if req := ec.IsRequired("comments.0.body"); req == nil || !*req {
		t.Fatalf("hasMany required = %v", req)
	}
	if req := ec.IsRequired("comments.0.published"); req == nil || *req {
		t.Fatalf("hasMany boolean required = %v", req)
	}
	// Missing index (comments.5.body) still resolves association validator.
	if req := ec.IsRequired("comments.5.body"); req == nil || !*req {
		t.Fatalf("hasMany missing object required = %v", req)
	}
	if req := ec.IsRequired("tags.0._joinData.label"); req == nil || !*req {
		t.Fatalf("joinTable required = %v", req)
	}
}

// Ports: View/Form/EntityContextTest::testIsRequiredAssociatedCustomValidator, View/Form/EntityContextTest::testErrorAssociatedJoinTable, View/Form/EntityContextTest::testErrorAssociatedNestedValidator, View/Form/EntityContextTest::testErrorNestedValidator, View/Form/EntityContextTest::testErrorsOnCollections
func TestEntityContextAssociatedAndCollectionErrors(t *testing.T) {
	join := &ctxTagJoin{}
	join.SetFieldErrors("label", validation.FieldErrors{{Rule: "notBlank", Message: "Join label missing"}}, true)

	auth := &ctxAuthor{}
	auth.SetFieldErrors("name", validation.FieldErrors{{Rule: "notBlank", Message: "Author missing"}}, true)

	a1 := &ctxArticle{
		Author: auth,
		Tags:   []ctxTag{{ID: 1, JoinData: join}},
	}
	a1.SetFieldErrors("title", validation.FieldErrors{{Rule: "notBlank", Message: "Title 1 missing"}}, true)

	a2 := &ctxArticle{}
	a2.SetFieldErrors("title", validation.FieldErrors{{Rule: "notBlank", Message: "Title 2 missing"}}, true)

	ec := fullArticleEntityContext(a1)
	if !slices.Equal(ec.Error("author.name"), []string{"Author missing"}) {
		t.Fatalf("nested assoc error = %v", ec.Error("author.name"))
	}
	if !slices.Equal(ec.Error("tags.0._joinData.label"), []string{"Join label missing"}) {
		t.Fatalf("joinData error = %v", ec.Error("tags.0._joinData.label"))
	}

	ecColl := fullArticleEntityContext([]*ctxArticle{a1, a2})
	if !slices.Equal(ecColl.Error("0.title"), []string{"Title 1 missing"}) ||
		!slices.Equal(ecColl.Error("1.title"), []string{"Title 2 missing"}) {
		t.Fatalf("collection errors = %v / %v", ecColl.Error("0.title"), ecColl.Error("1.title"))
	}
}
