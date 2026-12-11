package events

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// TestPostsTableEvents saves and deletes posts through the callbacks the
// page shows.
func TestPostsTableEvents(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := "events_sample_" + kind
		config, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if err := datasource.SetConfig(name, config); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(name) })
		c, err := datasource.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		if _, err := c.(*database.Connection).Execute(ctx, "CREATE TABLE posts (id "+pk+", title VARCHAR(50), slug VARCHAR(50), locked BOOLEAN NOT NULL DEFAULT FALSE, modified TIMESTAMP NULL)"); err != nil {
			t.Fatal(err)
		}
		posts := NewPostsTable(name)
		clock := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
		posts.Timestamp.Now = func() time.Time { return clock }
		hello := &Post{Title: "Hello World"}
		locked := &Post{Title: "House Rules", Locked: true}
		for _, p := range []*Post{hello, locked} {
			if ok, err := posts.Save(ctx, p); !ok || err != nil {
				t.Fatal(ok, err)
			}
		}
		if hello.Modified == nil || !hello.Modified.Equal(clock) {
			t.Errorf("modified after insert = %v, want %v", hello.Modified, clock)
		}
		clock = clock.Add(time.Hour)
		if err := posts.Bump(ctx, hello); err != nil {
			t.Fatal(err)
		}
		if bumped, err := posts.Get(ctx, hello.ID); err != nil || bumped.Modified == nil || !bumped.Modified.Equal(clock) {
			t.Errorf("bumped post = %+v, %v; want modified %v", bumped, err, clock)
		}
		if visible, err := posts.Find().All(ctx); err != nil || len(visible) != 1 || visible[0].ID != hello.ID {
			t.Errorf("visible posts = %v, %v; want only %d", visible, err, hello.ID)
		}
		titled, err := posts.Find().Find("titled", "Hello World").All(ctx)
		if err != nil || len(titled) != 1 || titled[0].ID != hello.ID {
			t.Errorf("titled = %v, %v; want %d", titled, err, hello.ID)
		}
		if _, err := posts.Find().Find("titled").All(ctx); err == nil {
			t.Error("the titled finder without a title should fail")
		}
		if _, err := posts.Find().Find("untitled").All(ctx); !errors.Is(err, orm.ErrUnknownFinder) {
			t.Errorf("unknown finder: %v", err)
		}
		draft, err := posts.NewEntity(ctx, map[string]any{"title": "  Draft  "})
		if err != nil || draft.Title != "Draft" || draft.HasErrors() {
			t.Errorf("draft = %q (errors %v), %v", draft.Title, draft.Errors(), err)
		}
		blank, err := posts.NewEntity(ctx, map[string]any{"title": "   "})
		if err != nil || len(blank.FieldErrors("title")) == 0 {
			t.Errorf("a blank title should fail validation: %v, %v", blank.Errors(), err)
		}
		unchecked, err := posts.NewEntity(ctx, map[string]any{"title": "   ", "draft": "1"})
		if err != nil || unchecked.HasErrors() {
			t.Errorf("a draft is not validated: %v, %v", unchecked.Errors(), err)
		}
		if hello.Slug != "hello-world" || !slices.Equal(posts.Outbox, []string{"published hello-world", "published house-rules"}) {
			t.Errorf("slug %q, outbox %q", hello.Slug, posts.Outbox)
		}
		if ok, err := posts.Delete(ctx, locked); ok || err != nil {
			t.Errorf("deleting a locked post: %v, %v", ok, err)
		}
		if ok, err := posts.Retract(ctx, hello, "duplicate"); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if fmt.Sprint(posts.History.Deleted) != fmt.Sprint([]any{hello.ID}) || !slices.Equal(posts.History.Reasons, []string{"duplicate"}) {
			t.Errorf("history = %v (reasons %q), want [%d] (duplicate)", posts.History.Deleted, posts.History.Reasons, hello.ID)
		}
		scratch := &Post{Title: "Scratch"}
		if ok, err := posts.Save(ctx, scratch); !ok || err != nil {
			t.Fatal(ok, err)
		}
		err = posts.WithoutHistory(func() error {
			_, err := posts.Delete(ctx, scratch)
			return err
		})
		if err != nil || !posts.HasBehavior("History") || fmt.Sprint(posts.History.Deleted) != fmt.Sprint([]any{hello.ID}) {
			t.Errorf("WithoutHistory: %v; History loaded %v, history = %v", err, posts.HasBehavior("History"), posts.History.Deleted)
		}
		// The locked post is left, hidden by beforeFind.
		if n, err := posts.Find().Count(ctx); err != nil || n != 0 {
			t.Errorf("%d visible posts left, %v", n, err)
		}
		withLocked := posts.Find().ApplyOptions(orm.FindOptions{Custom: map[string]any{"withLocked": true}})
		if n, err := withLocked.Count(ctx); err != nil || n != 1 {
			t.Errorf("withLocked finds %d posts, %v; want the locked one", n, err)
		}
	})
}
