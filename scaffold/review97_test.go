package scaffold_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/scaffold"
)

func TestReview97AssociationIDsRespectBeforeScaffold(t *testing.T) {
	for _, allow := range []bool{false, true} {
		t.Run(map[bool]string{false: "removed", true: "allowed"}[allow], func(t *testing.T) {
			table := associatedFixture(t)
			fields := []string{"title"}
			if allow {
				fields = append(fields, "tags")
			}
			s := newHookedSite(t, table, &hooks{fields: fields}, nil)
			for _, target := range []string{"/scaffold-mock/update/1", "/scaffold-mock/add"} {
				resp, _, err := s.do(t, http.MethodGet, target, nil)
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.Contains(string(resp.Body()), `name="tags[_ids][]"`); got != allow {
					t.Fatalf("%s: association control present=%v, want %v", target, got, allow)
				}
				resp, _, err = s.do(t, http.MethodPost, target, url.Values{"title": {"Review97"}, "tags[_ids][]": {"2"}})
				if err != nil || resp.StatusCode() != http.StatusFound {
					t.Fatalf("%s: %v, %v", target, resp, err)
				}
			}
			rows, err := table.Find().Where(map[string]any{"title": "Review97"}).OrderBy("id").Contain("ScaffoldTags").All(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 2 {
				t.Fatalf("saved rows=%d", len(rows))
			}
			// Fixture row 1 starts with tags 1 and 3; additions start with no tags.
			for i, row := range rows {
				if allow {
					if len(row.Tags) != 1 || row.Tags[0].ID != 2 {
						t.Errorf("row %d: tags=%+v", i, row.Tags)
					}
				} else if i == 0 {
					if len(row.Tags) != 2 || row.Tags[0].ID != 1 || row.Tags[1].ID != 3 {
						t.Errorf("removed association changed: %+v", row.Tags)
					}
				} else if len(row.Tags) != 0 {
					t.Errorf("removed association added: %+v", row.Tags)
				}
			}
		})
	}
}

type wrongFieldsController struct {
	controller.BaseController
	*scaffold.Scaffold[ScaffoldMock]
}

func (c *wrongFieldsController) BeforeScaffold(context.Context, string) (bool, error) {
	c.Set("scaffoldFields", "title")
	return true, nil
}
func TestReview97WrongScaffoldFieldsType(t *testing.T) {
	table := fixture(t)
	s := newSiteWith(t, nil, func() controller.Controller {
		return &wrongFieldsController{Scaffold: opened(t, table, scaffold.New(table))}
	})
	for _, target := range []string{"/scaffold-mock", "/scaffold-mock/view/1", "/scaffold-mock/add", "/scaffold-mock/update/1"} {
		_, _, err := s.do(t, http.MethodGet, target, nil)
		if err == nil || !strings.Contains(err.Error(), "scaffoldFields must be []string") {
			t.Errorf("%s: %v", target, err)
		}
	}
}

type uuidMock struct {
	orm.Entity
	ID    string
	Title string
}
type uuidMockController struct {
	controller.BaseController
	*scaffold.Scaffold[uuidMock]
}

func TestReview97PostgresUncastableUUIDIsNotFound(t *testing.T) {
	config, err := datasource.ParseDSN(testdb.New(t, "postgres"))
	if err != nil {
		t.Fatal(err)
	}
	name := "scaffold_" + t.Name()
	if err := datasource.SetConfig(name, config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	conn, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"CREATE TABLE uuid_mocks (id UUID PRIMARY KEY, title VARCHAR(255) NOT NULL)",
		"INSERT INTO uuid_mocks VALUES ('48298a29-81c0-4c26-a7fb-413140cf8569','UUID record')",
	} {
		if _, err := conn.(*database.Connection).Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	table := orm.NewTable[uuidMock](orm.TableConfig{Alias: "UUIDMocks", Table: "uuid_mocks", Connection: name})
	s := newSiteWith(t, nil, func() controller.Controller {
		return &uuidMockController{Scaffold: opened(t, table, scaffold.New(table))}
	})
	for _, action := range []string{"view", "update", "delete"} {
		method := http.MethodGet
		if action == "delete" {
			method = http.MethodPost
		}
		for _, key := range []string{"not-a-uuid", "48298a29-81c0-4c26-a7fb-413140cf8570"} {
			_, _, err := s.do(t, method, "/scaffold-mock/"+action+"/"+key, nil)
			if status(err) != http.StatusNotFound {
				t.Errorf("%s/%s: %v", action, key, err)
			}
		}
	}
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock/view/48298a29-81c0-4c26-a7fb-413140cf8569", nil)
	if err != nil || !strings.Contains(string(resp.Body()), "UUID record") {
		t.Fatalf("valid UUID: %v, %v", resp, err)
	}
	// An unrelated database error must still reach the caller.
	if _, err := conn.(*database.Connection).Execute(context.Background(), "DROP TABLE uuid_mocks"); err != nil {
		t.Fatal(err)
	}
	_, _, err = s.do(t, http.MethodGet, "/scaffold-mock/view/48298a29-81c0-4c26-a7fb-413140cf8569", nil)
	if err == nil || status(err) == http.StatusNotFound {
		t.Fatalf("missing table should remain an error: %v", err)
	}
}

// The Plugin member exists even for an application association, matching
// CakePHP's assertArrayHasKey('plugin', ...), which permits a null value.
func TestReview97ApplicationAssociationPluginKey(t *testing.T) {
	s := newSite(t, associatedFixture(t), fstest.MapFS{
		"ScaffoldMock/scaffold.index.html": {Data: []byte(`{{range .associations.belongsTo}}[{{.Alias}}:{{printf "%q" .Plugin}}]{{end}}`)},
	})
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock", nil)
	if err != nil || !strings.Contains(string(resp.Body()), `[ScaffoldUsers:&#34;&#34;]`) {
		t.Fatalf("plugin member: %v, %v", resp, err)
	}
}
