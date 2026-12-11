package datasource_test

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// stubRepository is a repository known only by its alias.
type stubRepository struct{ alias string }

func (r *stubRepository) Alias() string              { return r.alias }
func (r *stubRepository) HasField(field string) bool { return false }

// stubFactory is TestApp\Datasource\StubFactory: a locator that holds
// what it was given and reports any other alias missing.
func stubFactory() *datasource.RepositoryLocator[struct{}] {
	return datasource.NewRepositoryLocator(func(alias string, _ struct{}) (datasource.Repository, error) {
		return nil, fmt.Errorf("Model class \"%s\" of type \"Test\" could not be found.", alias)
	})
}

// Ports: Datasource/FactoryLocatorTest::testGet
// Importing orm registers the "Table" type, so code that fetches a model
// by name finds tables without any setup.
func TestFactoryLocatorGetTable(t *testing.T) {
	f, err := datasource.FactoryLocator("Table")
	if err != nil {
		t.Fatal(err)
	}
	if f != datasource.Locator(orm.Tables()) {
		t.Errorf("Factory(Table) = %T, want orm.Tables()", f)
	}
}

// Ports: Datasource/FactoryLocatorTest::testGetNonExistent, Datasource/FactoryLocatorTest::testDrop
// A type nobody registered, or one that was dropped, is an error that
// says how to fix it rather than a nil locator.
func TestFactoryLocatorUnknownAndDropped(t *testing.T) {
	const want = "Unknown repository type `Test`. Make sure you register a type before trying to use it."
	_, err := datasource.FactoryLocator("Test")
	var unknown *datasource.UnknownRepositoryTypeError
	if !errors.As(err, &unknown) || err.Error() != want {
		t.Fatalf("Factory(Test) error = %v, want %q", err, want)
	}

	datasource.AddFactoryLocator("Test", stubFactory())
	if _, err := datasource.FactoryLocator("Test"); err != nil {
		t.Fatal(err)
	}
	datasource.DropFactoryLocator("Test")
	if _, err := datasource.FactoryLocator("Test"); err == nil || err.Error() != want {
		t.Errorf("after DropFactoryLocator, error = %v, want %q", err, want)
	}
	datasource.DropFactoryLocator("Test") // dropping again does nothing
}

// Ports: Datasource/FactoryLocatorTest::testAdd
// An application adds its own repository types next to tables.
func TestFactoryLocatorAdd(t *testing.T) {
	loc := stubFactory()
	datasource.AddFactoryLocator("MyType", loc)
	t.Cleanup(func() { datasource.DropFactoryLocator("MyType") })
	got, err := datasource.FactoryLocator("MyType")
	if err != nil {
		t.Fatal(err)
	}
	if got != datasource.Locator(loc) {
		t.Errorf("Factory(MyType) = %v, want the added locator", got)
	}
}

// RepositoryLocator (AbstractLocator) keeps one instance per alias and
// builds it once, even when many goroutines ask at the same time, so
// that every request shares the same table.
func TestRepositoryLocatorBuildsOnce(t *testing.T) {
	var mu sync.Mutex
	built := 0
	loc := datasource.NewRepositoryLocator(func(alias string, _ struct{}) (datasource.Repository, error) {
		mu.Lock()
		built++
		mu.Unlock()
		return &stubRepository{alias: alias}, nil
	})
	var wg sync.WaitGroup
	got := make([]datasource.Repository, 16)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := loc.Get("Articles")
			if err != nil {
				t.Error(err)
			}
			got[i] = r
		}()
	}
	wg.Wait()
	for _, r := range got {
		if r != got[0] {
			t.Fatal("goroutines got different instances")
		}
	}
	if !loc.Exists("Articles") {
		t.Error("Exists(Articles) = false after Get")
	}
	mu.Lock()
	b := built
	mu.Unlock()
	again, _ := loc.Get("Articles")
	mu.Lock()
	if built != b || again != got[0] {
		t.Error("a second Get built the repository again")
	}
	mu.Unlock()

	loc.Remove("Articles")
	if loc.Exists("Articles") {
		t.Error("Exists after Remove")
	}
	other := loc.Set("Comments", &stubRepository{alias: "Comments"})
	if r, _ := loc.Get("Comments"); r != other {
		t.Error("Get does not return the instance Set stored")
	}
	loc.Clear()
	if loc.Exists("Comments") {
		t.Error("Exists after Clear")
	}
}

// A CreateFunc's error is returned and nothing is stored, so a later Get
// tries again; a CreateFunc that finds nothing is a MissingModelError.
func TestRepositoryLocatorCreateErrors(t *testing.T) {
	fail := true
	loc := datasource.NewRepositoryLocator(func(alias string, _ struct{}) (datasource.Repository, error) {
		if fail {
			return nil, errors.New("connection refused")
		}
		return nil, nil
	})
	if _, err := loc.Get("Articles"); err == nil || err.Error() != "connection refused" {
		t.Fatalf("Get error = %v", err)
	}
	if loc.Exists("Articles") {
		t.Error("a failed build was stored")
	}
	fail = false
	_, err := loc.Get("Articles")
	var missing *datasource.MissingModelError
	if !errors.As(err, &missing) || err.Error() != "Model class `Articles` could not be found." {
		t.Errorf("Get error = %v, want MissingModelError", err)
	}
}

// AbstractLocator::get keeps the options an instance was built with:
// asking for it again with the same options, or none, returns it, while
// other options are an error rather than silently ignored.
func TestRepositoryLocatorOptionsConflict(t *testing.T) {
	type options struct{ Table string }
	loc := datasource.NewRepositoryLocator(func(alias string, o options) (datasource.Repository, error) {
		return &stubRepository{alias: alias + ":" + o.Table}, nil
	})
	first, err := loc.GetWith("Users", options{Table: "users"})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []options{{Table: "users"}, {}} {
		again, err := loc.GetWith("Users", o)
		if err != nil || again != first {
			t.Errorf("GetWith(%v) = %v, %v; want the first instance", o, again, err)
		}
	}
	_, err = loc.GetWith("Users", options{Table: "my_users"})
	var exists *datasource.RepositoryExistsError
	if !errors.As(err, &exists) || err.Error() != "You cannot configure `Users`, it already exists in the registry." {
		t.Errorf("GetWith(other options) error = %v", err)
	}

	set := loc.Set("Posts", &stubRepository{alias: "Posts"})
	if got, err := loc.GetWith("Posts", options{Table: "posts"}); err != nil || got != set {
		t.Errorf("GetWith on a Set instance = %v, %v; want the Set instance", got, err)
	}
	loc.Remove("Users")
	if _, err := loc.GetWith("Users", options{Table: "my_users"}); err != nil {
		t.Errorf("after Remove the options are forgotten: %v", err)
	}
}
