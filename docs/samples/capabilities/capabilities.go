// Package capabilitiessamples holds the compiled examples that `cake
// capabilities show <topic>` prints. The command's embedded reference is
// tested to quote this file, so an example that stops compiling fails here
// first.
package capabilitiessamples

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/cakehttp/client"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/validation"
)

// Item is the entity of the examples.
type Item struct {
	orm.Entity
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Done    bool   `json:"done"`
	OwnerID int    `json:"owner_id"`

	Created  time.Time `json:"created"`
	Modified time.Time `json:"modified"`
}

// User is the account the JWT flow signs in.
type User struct {
	orm.Entity
	ID           int    `json:"id"`
	Email        string `json:"email"`
	Password     string `json:"-"`
	Role         string `json:"role"`
	TokenVersion int    `json:"-"`
}

// ItemsScaffold is the scaffold topic's example: a strict JSON API whose
// rows belong to the signed-in user.
func ItemsScaffold(items *orm.Table[Item], policy *authorization.RolePermissionPolicy) *scaffold.Scaffold[Item] {
	s := scaffold.NewAPI(items)
	s.Writes = scaffold.AllowAllWrites
	s.FormFields = []string{"name", "done"}
	s.StrictJSON = true
	s.DeleteNoContent = true
	authorization.BindScaffold(s, policy, "items", "owner_id")
	return s
}

// ClearDone is the orm topic's example: a loaded entity saves an explicit
// zero value.
func ClearDone(ctx context.Context, items *orm.Table[Item], id any) error {
	item, err := items.Get(ctx, id)
	if err != nil {
		return err
	}
	item.Done = false
	return items.SaveOrFail(ctx, item)
}

// InsertNotDone writes an explicit zero value of an entity built in code.
func InsertNotDone(ctx context.Context, items *orm.Table[Item], name string) (*Item, error) {
	item := &Item{Name: name}
	err := items.SaveOrFail(ctx, item, orm.WriteZero("done"))
	return item, err
}

// AddItemRules is the orm topic's example of an application rule and of the
// timestamp behavior.
func AddItemRules(items *orm.Table[Item]) {
	items.OnBuildRules(func(_ context.Context, _ *event.Event, rules *orm.RulesChecker[Item]) error {
		rules.Add(rules.IsUnique([]string{"owner_id", "name"}, "is taken"))
		return nil
	})
	items.AddBehavior("Timestamp", &orm.TimestampBehavior{})
}

// NameValidator is the errors topic's example of a validator with a type rule.
func NameValidator() *validation.Validator {
	v := validation.NewValidator().
		RequirePresence("name", validation.On(validation.OnCreate)).
		Add("name", "type", validation.Rule{
			Message: "must be a string", Last: true,
			Func: func(value any, _ *validation.Context) (bool, string) {
				_, ok := value.(string)
				return ok, ""
			}}).
		NotBlank("name").MaxLength("name", 120)
	return v
}

// JWTOwnership is the auth topic's example: the JWT flow identifies the
// caller and the policy scopes the scaffold to the caller's rows.
func JWTOwnership(queue *cakehttp.MiddlewareQueue, users *orm.Table[User], secret []byte, s *scaffold.Scaffold[Item]) *authentication.JWTFlow[User] {
	flow := authentication.NewJWTFlow(users,
		authentication.JWTFlowConfig{Secret: secret})
	queue.Add(authentication.NewMiddleware(flow.ServiceProvider()))

	policy := authorization.NewRolePermissionPolicy(
		map[string]map[string]string{
			"user": {
				"items.index": "own", "items.view": "own",
				"items.add": "own", "items.edit": "own",
				"items.delete": "own",
			},
		})
	authorization.BindScaffold(s, policy, "items", "owner_id")
	return flow
}

// ItemsController enforces authentication: an anonymous request is a 401.
type ItemsController struct {
	authentication.RequireAuthController
	*scaffold.Scaffold[Item]
}

// CurrentUser returns the signed-in user of the request.
func (c *ItemsController) CurrentUser() (*User, bool) {
	user, ok := authentication.IdentityEntity[User](c.Request())
	return user, ok
}

// CreateItems is the migrations topic's example.
type CreateItems struct{ migrations.BaseMigration }

// Change creates the items table; rolling back drops it.
func (m *CreateItems) Change(ctx context.Context) error {
	return m.Table("items", nil).
		AddColumn("name", migrations.TypeString,
			migrations.Options{"limit": 120, "null": false}).
		AddColumn("done", migrations.TypeBoolean,
			migrations.Options{"default": false, "null": false}).
		AddTimestamps("created", "modified").
		Create(ctx)
}

// Source registers the migrations.
func Source() *migrations.Source {
	return migrations.NewSource().
		Add(20260101000000, &CreateItems{})
}

// SendWebhook is the client topic's example: an outbound request that may
// only reach public HTTPS hosts.
func SendWebhook(ctx context.Context, webhookURL string, req *http.Request) error {
	p := client.DefaultEgressPolicy()
	p.AllowedSchemes = []string{"https"}
	p.AllowedPorts = []int{443}

	if err := p.ValidateURL(webhookURL); err != nil {
		return err
	}
	hc := client.NewSafeHTTPClient(p,
		client.WithTimeout(5*time.Second))
	resp, err := hc.Do(req.WithContext(ctx)) //nolint:gosec // G704: the egress policy is the SSRF guard this sample shows
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck // nothing is read from the body
	return nil
}

// WebhookClient is the framework client under the same policy.
func WebhookClient() *client.Client {
	p := client.DefaultEgressPolicy()
	c := client.New(map[string]any{
		"egress_policy": &p,
		"timeout":       5 * time.Second,
	})
	return c
}

// IsEgressBlocked reports whether err is the policy's refusal.
func IsEgressBlocked(err error) bool {
	return errors.Is(err, client.ErrEgressBlocked)
}

// Welcome is the payload of the jobs topic's example.
type Welcome struct {
	Email string `json:"email"`
}

// EnqueueWelcome is the jobs topic's example.
func EnqueueWelcome(ctx context.Context, conn *database.Connection, sendWelcome func(context.Context, Welcome) error, payload Welcome) (*jobs.Registry, int64, error) {
	reg := jobs.NewRegistry()
	jobs.Register(reg, "email.welcome", sendWelcome)
	q := jobs.NewQueue(conn)
	id, err := q.Enqueue(ctx, "email.welcome", payload)
	return reg, id, err
}

// CreateItem is the request body of the errors topic's example.
type CreateItem struct {
	Name string `json:"name"`
}

// InputController is a controller with a hand-written JSON action.
type InputController struct{ controller.BaseController }

// Add is the errors topic's example: strict decoding, a 422 field error
// and a 201 answer.
func (c *InputController) Add(context.Context) error {
	input, err := cakehttp.BindJSON[CreateItem](
		c.Request(), cakehttp.WithDisallowUnknownFields())
	if err != nil {
		return err
	}
	if input.Name == "" {
		return validation.NewFieldError(
			"name", "required", "Name is required.")
	}
	return c.RespondJSON(http.StatusCreated, input)
}
