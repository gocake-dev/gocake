// Package controller holds the blog's controllers.
package controller

import (
	"context"
	"fmt"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/view"

	"github.com/gocake-dev/gocake/examples/blog/model"
)

// ArticlesController shows and manages articles.
type ArticlesController struct {
	controller.BaseController
	Articles *model.ArticlesTable
}

// BeforeFilter lets anyone read articles; every other action needs a
// logged-in user, and a visitor is sent to the login page. Pages can be
// rendered as JSON (/articles.json) besides HTML.
func (c *ArticlesController) BeforeFilter(_ context.Context) error {
	c.AddViewClasses(view.JSONView)
	auth, err := authentication.NewComponent(c, authentication.ComponentConfig{})
	if err != nil {
		return err
	}
	return auth.AllowUnauthenticated("index", "view", "tags").CheckIdentity()
}

// Index lists the articles twenty to a page, newest first; the page,
// sort and direction query parameters choose the page and the order.
// Articles written in the same second keep the order they were added in.
func (c *ArticlesController) Index(ctx context.Context) error {
	articles, err := controller.Paginate(ctx, c, c.Articles.Find(), paging.Settings{
		Order: []paging.Order{
			{Field: "Articles.created", Direction: paging.Desc},
			{Field: "Articles.id", Direction: paging.Desc},
		},
	})
	if err != nil {
		return err
	}
	c.Set("articles", articles)
	c.ViewBuilder().SetOption("serialize", []string{"articles"})
	return nil
}

// View shows the article with the slug and its tags, or answers 404.
func (c *ArticlesController) View(ctx context.Context, slug string) error {
	article, err := c.Articles.Find().Contain("Tags").Where(map[string]any{c.Articles.AliasField("slug"): slug}).FirstOrFail(ctx)
	if err != nil {
		return err
	}
	c.Set("article", article)
	c.ViewBuilder().SetOption("serialize", []string{"article"})
	return nil
}

// Tags lists the articles that carry any of the tags in the URL
// (/articles/tagged/go/web), each once. The page is public. A URL naming
// more than model.MaxTags tags, the most an article may carry, answers
// 404, so the IN list of the query stays bounded.
func (c *ArticlesController) Tags(ctx context.Context, tags ...string) error {
	if len(tags) > model.MaxTags {
		return cakehttp.NewNotFoundError("Not Found")
	}
	articles, err := c.Articles.FindTagged(tags).All(ctx)
	if err != nil {
		return err
	}
	c.Set("articles", articles)
	c.Set("tags", tags)
	return nil
}

// Add shows the form for a new article and, on POST, saves it as the
// logged-in user's and goes back to the list. Invalid data shows the form
// again with the errors.
func (c *ArticlesController) Add(ctx context.Context) error {
	article := &model.Article{}
	if c.Request().IsMethod("post") {
		if err := c.Articles.PatchEntity(ctx, article, c.Request().ParsedBody()); err != nil {
			return err
		}
		userID, err := c.userID()
		if err != nil {
			return err
		}
		article.UserID = userID
		saved, err := c.Articles.Save(ctx, article)
		if err != nil {
			return err
		}
		if saved {
			c.Flash().Success("Your article has been saved.")
			return c.Redirect("/articles")
		}
		c.Flash().Error("Unable to add your article.")
	}
	c.Set("article", article)
	return nil
}

// Edit shows the article's form filled in and, on POST or PUT, saves the
// changes. The slug stays as it was, so links keep working. Only the
// author may edit; anybody else gets 403. The tags are edited as one
// comma-separated field; saving it replaces the article's tags.
func (c *ArticlesController) Edit(ctx context.Context, slug string) error {
	article, err := c.Articles.Find().Contain("Tags").Where(map[string]any{c.Articles.AliasField("slug"): slug}).FirstOrFail(ctx)
	if err != nil {
		return err
	}
	article.TagString = article.JoinedTags()
	if err := c.mustOwn(article); err != nil {
		return err
	}
	if c.Request().IsMethod("post", "put", "patch") {
		if err := c.Articles.PatchEntity(ctx, article, c.Request().ParsedBody()); err != nil {
			return err
		}
		saved, err := c.Articles.Save(ctx, article)
		if err != nil {
			return err
		}
		if saved {
			c.Flash().Success("Your article has been updated.")
			return c.Redirect("/articles")
		}
		c.Flash().Error("Unable to update your article.")
	}
	c.Set("article", article)
	return nil
}

// Delete removes the article, by POST (the index's delete links) or by
// DELETE, and goes back to the list. GET is refused with 405, so a
// crawler or a prefetch cannot delete anything. Only the author may
// delete; anybody else gets 403.
func (c *ArticlesController) Delete(ctx context.Context, slug string) error {
	if err := c.Request().AllowMethod("post", "delete"); err != nil {
		return err
	}
	article, err := c.Articles.Find().Where(map[string]any{c.Articles.AliasField("slug"): slug}).FirstOrFail(ctx)
	if err != nil {
		return err
	}
	if err := c.mustOwn(article); err != nil {
		return err
	}
	deleted, err := c.Articles.Delete(ctx, article)
	if err != nil {
		return err
	}
	if deleted {
		c.Flash().Success(fmt.Sprintf("The %s article has been deleted.", article.Title))
	} else {
		c.Flash().Error(fmt.Sprintf("The %s article could not be deleted.", article.Title))
	}
	return c.Redirect("/articles")
}

// mustOwn answers 403 unless the logged-in user wrote the article.
func (c *ArticlesController) mustOwn(article *model.Article) error {
	userID, err := c.userID()
	if err != nil {
		return err
	}
	if article.UserID != userID {
		return cakehttp.NewForbiddenError("You are not allowed to change this article.")
	}
	return nil
}

// userID returns the id of the logged-in user. BeforeFilter has made sure
// there is one.
func (c *ArticlesController) userID() (int, error) {
	auth, err := authentication.NewComponent(c, authentication.ComponentConfig{})
	if err != nil {
		return 0, err
	}
	return authentication.IdentifierInt(auth.Identity())
}
