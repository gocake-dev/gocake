package controller

import (
	"context"
	"fmt"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"

	"github.com/gocake-dev/gocake/examples/blog/model"
)

// The logged-in user comes back from the session with its id as a JSON
// number; an author whose id is 1000000 must still be recognised as the
// owner of their articles (REV-5: the id was formatted as "1e+06").
func TestUserIDFromSession(t *testing.T) {
	req, err := cakehttp.NewServerRequestFromConfig(cakehttp.ServerRequestConfig{URL: "/articles/edit/1"})
	if err != nil {
		t.Fatal(err)
	}
	req.Session().Write("Auth", map[string]any{"id": float64(1000000), "email": "a@example.com"})
	service := authentication.NewService(authentication.ServiceConfig{}).
		AddAuthenticator(authentication.NewSessionAuthenticator(nil, authentication.SessionAuthenticatorConfig{}))
	result, err := service.Authenticate(req)
	if err != nil || !result.IsValid() {
		t.Fatalf("authenticate: %v %v", result, err)
	}
	req = req.WithAttribute(authentication.ServiceAttribute, service).
		WithAttribute("identity", service.BuildIdentity(result.Data()))
	c := &ArticlesController{}
	c.SetRequest(req)
	c.SetResponse(cakehttp.NewResponse())
	id, err := c.userID()
	if err != nil || id != 1000000 {
		t.Errorf("userID = %d, %v; want 1000000", id, err)
	}
}

// A tag page URL is a list of path segments with no limit of its own;
// each segment becomes a value of the query's IN list, which SQLite
// refuses past 32766 values (a 500). More segments than an article may
// carry tags answer 404 before any query is built.
func TestTagsRefusesTooManyTags(t *testing.T) {
	c := &ArticlesController{}
	tags := make([]string, model.MaxTags+1)
	for i := range tags {
		tags[i] = fmt.Sprintf("tag%d", i)
	}
	err := c.Tags(context.Background(), tags...)
	if cakehttp.ErrorStatus(err) != 404 {
		t.Errorf("Tags with %d tags: %v, want a 404", len(tags), err)
	}
}
