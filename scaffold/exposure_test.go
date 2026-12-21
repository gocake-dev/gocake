package scaffold_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/scaffold"
)

// OpenUser is a scaffold_users row whose entity accepts every field and
// hides its password from JSON, as a baked users entity does.
type OpenUser struct {
	orm.Entity
	ID       int
	User     string
	Password string `json:"-"`
}

// OpenProfile is the hasOne side of AssocMock, with a hidden token.
type OpenProfile struct {
	orm.Entity
	ID             int
	ScaffoldMockID int
	Bio            string
	Token          string `json:"-"`
}

// AssocMock is a scaffold_mocks row with every association kind and no
// Accessible map, so the marshaller takes whatever data it is given.
type AssocMock struct {
	orm.Entity
	ID        int
	UserID    *int
	Title     string
	Body      *string
	Published *string
	Created   *time.Time
	Updated   *time.Time
	User      *OpenUser
	Profile   *OpenProfile
	Comments  []ScaffoldComment
	Tags      []ScaffoldTag
}

type assocMockController struct {
	controller.BaseController
	*scaffold.Scaffold[AssocMock]
}

type openUserController struct {
	controller.BaseController
	*scaffold.Scaffold[OpenUser]
}

// titleOnlyController's BeforeScaffold narrows the pages to the title.
type titleOnlyController struct {
	controller.BaseController
	*scaffold.Scaffold[OpenMock]
}

func (c *titleOnlyController) BeforeScaffold(context.Context, string) (bool, error) {
	c.Set("scaffoldFields", []string{"title"})
	return true, nil
}

// assocTables are associatedFixture's tables, plus scaffold_profiles
// (profile 1 belongs to mock 2), seen through entities that accept every
// field.
type assocTables struct {
	mocks    *orm.Table[AssocMock]
	users    *orm.Table[OpenUser]
	profiles *orm.Table[OpenProfile]
	tags     *orm.Table[ScaffoldTag]
	comments *orm.Table[ScaffoldComment]
}

func openAssocFixture(t *testing.T) assocTables {
	t.Helper()
	associatedFixture(t)
	name := "scaffold_" + strings.ReplaceAll(t.Name(), "/", "_")
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := c.(*database.Connection)
	for _, stmt := range []string{
		"CREATE TABLE scaffold_profiles (id INTEGER PRIMARY KEY AUTOINCREMENT, scaffold_mock_id INTEGER NOT NULL, bio TEXT NOT NULL, token VARCHAR(64) NOT NULL)",
		"INSERT INTO scaffold_profiles (scaffold_mock_id, bio, token) VALUES (2, 'Second bio', 'tok-secret')",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	tt := assocTables{
		mocks:    orm.NewTable[AssocMock](orm.TableConfig{Alias: "ScaffoldMock", Table: "scaffold_mocks", Connection: name}),
		users:    orm.NewTable[OpenUser](orm.TableConfig{Alias: "ScaffoldUsers", Connection: name, DisplayField: []string{"user"}}),
		profiles: orm.NewTable[OpenProfile](orm.TableConfig{Alias: "ScaffoldProfiles", Connection: name}),
		tags:     orm.NewTable[ScaffoldTag](orm.TableConfig{Alias: "ScaffoldTags", Connection: name, DisplayField: []string{"tag"}}),
		comments: orm.NewTable[ScaffoldComment](orm.TableConfig{Alias: "ScaffoldComments", Connection: name}),
	}
	orm.AddBelongsTo(tt.mocks, "ScaffoldUsers", tt.users, orm.BelongsToConfig{Property: "user", ForeignKey: []string{"user_id"}})
	orm.AddHasOne(tt.mocks, "ScaffoldProfiles", tt.profiles, orm.HasOneConfig{Property: "profile", ForeignKey: []string{"scaffold_mock_id"}})
	orm.AddHasMany(tt.mocks, "ScaffoldComments", tt.comments, orm.HasManyConfig{Property: "comments", ForeignKey: []string{"article_id"}})
	orm.AddBelongsToMany(tt.mocks, "ScaffoldTags", tt.tags, orm.BelongsToManyConfig{
		Property: "tags", ForeignKey: "scaffold_mock_id", TargetForeignKey: "scaffold_tag_id",
	})
	return tt
}

// A scaffold form has controls for the columns and the belongsToMany
// _ids only, so nested association data in a post is not marshalled:
// with an entity that accepts every field, user[id]=3 would save the
// posted user over row 3 of another table, and profile[id]=1 would move
// mock 2's profile to mock 1.
func TestScaffoldIgnoresNestedAssociationData(t *testing.T) {
	tt := openAssocFixture(t)
	s := newSiteWith(t, nil, func() controller.Controller {
		return &assocMockController{Scaffold: opened(t, tt.mocks, scaffold.New(tt.mocks))}
	})
	ctx := context.Background()
	for _, target := range []string{"/scaffold-mock/edit/1", "/scaffold-mock/add"} {
		resp, _, err := s.do(t, http.MethodPost, target, url.Values{
			"title":                   {"Posted"},
			"user_id":                 {"1"},
			"user[id]":                {"3"},
			"user[user]":              {"hijacked"},
			"profile[id]":             {"1"},
			"profile[bio]":            {"moved"},
			"comments[0][id]":         {"2"},
			"comments[0][article_id]": {"2"},
			"tags[0][id]":             {"2"},
			"tags[0][tag]":            {"renamed"},
			"tags[_ids][]":            {"2"},
		})
		if err != nil || resp.StatusCode() != http.StatusFound {
			t.Fatalf("%s: %v, %v", target, resp, err)
		}
		if u, err := tt.users.Get(ctx, 3); err != nil || u.User != "larry" {
			t.Errorf("%s: user 3 should be unchanged, is %+v, %v", target, u, err)
		}
		if p, err := tt.profiles.Get(ctx, 1); err != nil || p.ScaffoldMockID != 2 || p.Bio != "Second bio" {
			t.Errorf("%s: profile 1 should stay mock 2's, is %+v, %v", target, p, err)
		}
		if tag, err := tt.tags.Get(ctx, 2); err != nil || tag.Tag != "tag2" {
			t.Errorf("%s: tag 2 should be unchanged, is %+v, %v", target, tag, err)
		}
		if c, err := tt.comments.Get(ctx, 2); err != nil || c.ArticleID != 1 {
			t.Errorf("%s: comment 2 should stay article 1's, is %+v, %v", target, c, err)
		}
	}
	// What the form does send is saved: the title and the tag ids.
	mock, err := tt.mocks.Find().Where(map[string]any{"ScaffoldMock.id": 1}).Contain("ScaffoldTags").First(ctx)
	if err != nil || mock.Title != "Posted" || len(mock.Tags) != 1 || mock.Tags[0].ID != 2 {
		t.Errorf("mock 1 = %+v, %v; want the posted title and tag 2", mock, err)
	}
}

// Fields BeforeScaffold removes from the form are not written either:
// otherwise a field the page does not offer (a role, a published flag)
// could still be set by adding it to the post.
func TestScaffoldWritesOnlyTheFormsFields(t *testing.T) {
	fixture(t)
	table := orm.NewTable[OpenMock](orm.TableConfig{Alias: "ScaffoldMock", Table: "scaffold_mocks", Connection: "scaffold_" + t.Name()})
	s := newSiteWith(t, nil, func() controller.Controller {
		return &titleOnlyController{Scaffold: opened(t, table, scaffold.New(table))}
	})
	resp, _, err := s.do(t, http.MethodPost, "/scaffold-mock/edit/1", url.Values{"title": {"Edited"}, "body": {"Injected"}, "user_id": {"9"}})
	if err != nil || resp.StatusCode() != http.StatusFound {
		t.Fatalf("edit: %v, %v", resp, err)
	}
	first, err := table.Get(context.Background(), 1)
	if err != nil || first.Title != "Edited" || first.Body == nil || *first.Body != "First Article Body" || first.UserID == nil || *first.UserID != 1 {
		t.Errorf("row 1 = %+v, %v; want only the title changed", first, err)
	}
}

// Fields the entity hides from JSON (a password hash, a token) are
// hidden from the scaffold too: not listed, not shown on the view page
// or in Related tables, not pre-filled in the edit form.
func TestScaffoldHidesHiddenFields(t *testing.T) {
	tt := openAssocFixture(t)
	users := newSiteWith(t, nil, func() controller.Controller {
		return &openUserController{Scaffold: opened(t, tt.users, scaffold.New(tt.users))}
	})
	for _, target := range []string{"/scaffold-mock", "/scaffold-mock/view/1", "/scaffold-mock/edit/1"} {
		resp, _, err := users.do(t, http.MethodGet, target, nil)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		body := string(resp.Body())
		if !strings.Contains(body, "mariano") {
			t.Errorf("%s should show the user: %s", target, body)
		}
		if strings.Contains(body, "secret") || strings.Contains(body, "Password") || strings.Contains(body, `name="password"`) {
			t.Errorf("%s shows the hidden password: %s", target, body)
		}
	}
	mocks := newSiteWith(t, nil, func() controller.Controller {
		return &assocMockController{Scaffold: opened(t, tt.mocks, scaffold.New(tt.mocks))}
	})
	resp, _, err := mocks.do(t, http.MethodGet, "/scaffold-mock/view/2", nil)
	if err != nil {
		t.Fatal(err)
	}
	body := string(resp.Body())
	if !strings.Contains(body, "Second bio") {
		t.Errorf("the related profile should be shown: %s", body)
	}
	if strings.Contains(body, "tok-secret") || strings.Contains(body, "Token") {
		t.Errorf("the related profile's hidden token is shown: %s", body)
	}
}

// A hidden password has no control on the scaffold's form, and a posted
// one is ignored: the scaffold cannot hash it, so it never replaces the
// stored hash with a blank or a plain-text value.
func TestScaffoldNeverWritesHiddenPassword(t *testing.T) {
	tt := openAssocFixture(t)
	s := newSiteWith(t, nil, func() controller.Controller {
		return &openUserController{Scaffold: opened(t, tt.users, scaffold.New(tt.users))}
	})
	for _, password := range []string{"", "plain-text"} {
		resp, _, err := s.do(t, http.MethodPost, "/scaffold-mock/edit/1", url.Values{"user": {"renamed"}, "password": {password}})
		if err != nil || resp.StatusCode() != http.StatusFound {
			t.Fatalf("edit: %v, %v", resp, err)
		}
		u, err := tt.users.Get(context.Background(), 1)
		if err != nil || u.User != "renamed" || u.Password != "secret" {
			t.Errorf("posting password %q: user 1 = %+v, %v; want the name changed and the password kept", password, u, err)
		}
	}
}

// The index sorts only by the columns it shows: a request to sort by a
// hidden password is ignored, otherwise the order of the rows would leak
// how the password hashes compare (an ordering oracle on secrets).
func TestScaffoldIgnoresSortByHiddenField(t *testing.T) {
	tt := openAssocFixture(t)
	c, err := datasource.Get("scaffold_" + t.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{"UPDATE scaffold_users SET password = 'zzz' WHERE id = 1", "UPDATE scaffold_users SET password = 'aaa' WHERE id = 3"} {
		if _, err := c.(*database.Connection).Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	s := newSiteWith(t, nil, func() controller.Controller {
		return &openUserController{Scaffold: opened(t, tt.users, scaffold.New(tt.users))}
	})
	for _, direction := range []string{"asc", "desc"} {
		resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock?sort=password&direction="+direction, nil)
		if err != nil {
			t.Fatal(err)
		}
		body := string(resp.Body())
		if m, l := strings.Index(body, "mariano"), strings.Index(body, "larry"); m < 0 || l < 0 || m > l {
			t.Errorf("sort=password&direction=%s changed the default order: %s", direction, body)
		}
	}
	// A shown column still sorts.
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock?sort=user&direction=asc", nil)
	if err != nil {
		t.Fatal(err)
	}
	if body := string(resp.Body()); strings.Index(body, "larry") > strings.Index(body, "mariano") {
		t.Errorf("sort=user&direction=asc should put larry first: %s", body)
	}
}
