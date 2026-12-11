package events

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Post is a row of the posts table.
type Post struct {
	orm.Entity
	ID       int
	Title    string
	Slug     string
	Locked   bool
	Modified *time.Time
}

// PostsTable is the posts table with its callbacks.
type PostsTable struct {
	*orm.Table[Post]
	// Outbox holds the notices sent once a save is committed.
	Outbox []string
	// History is the behavior recording deletes.
	History *History
	// Timestamp keeps the modified column.
	Timestamp *orm.TimestampBehavior
}

// NewPostsTable returns the posts table of connection.
func NewPostsTable(connection string) *PostsTable {
	t := &PostsTable{Table: orm.NewTable[Post](orm.TableConfig{Alias: "Posts", Connection: connection}), History: &History{}, Timestamp: &orm.TimestampBehavior{}}
	t.AddBehavior("Timestamp", t.Timestamp)
	t.AddBehavior("History", t.History)
	t.AddBehavior("Titles", Titles{})
	t.OnBeforeSave(t.beforeSave)
	t.OnAfterSaveCommit(t.afterSaveCommit)
	t.OnBeforeDelete(t.beforeDelete)
	t.OnBeforeMarshal(t.beforeMarshal)
	t.OnBeforeFind(t.beforeFind)
	t.EventManager().Subscribe(orm.Hooks(t))
	return t
}

// beforeMarshal trims the title a form sends, before it is validated and
// set on the entity; a draft (draft=1) is not validated.
func (t *PostsTable) beforeMarshal(_ context.Context, _ *event.Event, data map[string]any, options *orm.MarshalEventOptions) error {
	if data["draft"] == "1" {
		options.Validate = false
	}
	if title, ok := data["title"].(string); ok {
		data["title"] = strings.TrimSpace(title)
	}
	return nil
}

// beforeFind hides locked posts from every find on the table unless the
// find was given the custom option withLocked; a query loading posts as a
// contained association (primary false) is left alone.
func (t *PostsTable) beforeFind(_ context.Context, _ *event.Event, q *orm.Query[Post], primary bool) error {
	if primary && q.Options()["withLocked"] != true {
		q.Where(map[string]any{t.AliasField("locked"): false})
	}
	return nil
}

// BuildValidator is a hook method, subscribed by orm.Hooks: it adds the
// title's rules to the default validator the first time it is used.
func (t *PostsTable) BuildValidator(_ context.Context, _ *event.Event, v *validation.Validator, name string) error {
	if name == orm.DefaultValidator {
		v.NotBlank("title").MaxLength("title", 50)
	}
	return nil
}

// beforeSave gives a new post a slug made from its title.
func (t *PostsTable) beforeSave(_ context.Context, _ *event.Event, p *Post, isNew bool) error {
	if isNew && p.Slug == "" {
		p.Slug = strings.ToLower(strings.ReplaceAll(p.Title, " ", "-"))
	}
	return nil
}

// afterSaveCommit sends a notice once the new post is committed.
func (t *PostsTable) afterSaveCommit(_ context.Context, _ *event.Event, p *Post, isNew bool) error {
	if isNew {
		t.Outbox = append(t.Outbox, "published "+p.Slug)
	}
	return nil
}

// beforeDelete keeps locked posts: stopping the event makes Delete
// return false without deleting.
func (t *PostsTable) beforeDelete(_ context.Context, ev *event.Event, p *Post) error {
	if p.Locked {
		ev.StopPropagation()
	}
	return nil
}

// History is a behavior that records what any table it is attached to
// deleted, through the AfterDelete hook.
type History struct {
	mu      sync.Mutex
	Deleted []any
	// Reasons holds the "reason" option of the deletes given one.
	Reasons []string
}

// AfterDelete records the id of the deleted entity, and the reason the
// delete was given as a custom option.
func (h *History) AfterDelete(_ context.Context, ev *event.Event, entity any) error {
	id, _ := orm.ColumnValue(entity, "id")
	h.mu.Lock()
	defer h.mu.Unlock()
	h.Deleted = append(h.Deleted, id)
	if reason, ok := orm.OptionsOf(ev)["reason"].(string); ok {
		h.Reasons = append(h.Reasons, reason)
	}
	return nil
}

// Retract deletes the post, giving its listeners the reason as the
// custom option "reason".
func (t *PostsTable) Retract(ctx context.Context, p *Post, reason string) (bool, error) {
	return t.Delete(ctx, p, orm.WithOption("reason", reason))
}

// WithoutHistory runs fn with the History behavior unloaded, so the
// deletes fn makes are not recorded, and loads it again afterwards.
func (t *PostsTable) WithoutHistory(fn func() error) error {
	if err := t.Behaviors().Unload("History"); err != nil {
		return err
	}
	err := fn()
	return errors.Join(err, t.Behaviors().Load("History", t.History))
}

// Titles is a behavior with a finder: any table it is attached to can
// find its rows by title with Find("titled", title).
type Titles struct{}

// FindTitled narrows the query to the rows whose title is its argument.
func (Titles) FindTitled(q orm.AnyQuery, args ...any) (orm.AnyQuery, error) {
	if len(args) != 1 {
		return nil, errors.New("titled: give one title")
	}
	return q.Where(map[string]any{q.Table().Alias() + ".title": args[0]}), nil
}

// Bump moves the post's modified time to now and saves it, though none of
// its fields changed: Touch sets the Timestamp behavior's update columns
// and marks them dirty, so the save writes them.
func (t *PostsTable) Bump(ctx context.Context, p *Post) error {
	if _, err := t.Timestamp.Touch(p, orm.EventBeforeSave); err != nil {
		return err
	}
	_, err := t.Save(ctx, p)
	return err
}
