package controller

import (
	"context"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/form"
	"github.com/gocake-dev/gocake/routing"
)

// FormProtectionFailureCallback handles a FormProtectionComponent validation
// failure. Returning a non-nil Response sets it on the event result; returning
// an error aborts the startup event with that error.
type FormProtectionFailureCallback func(err *FormProtectionError) (*cakehttp.Response, error)

// FormProtectionComponent protects controller actions against form tampering
// using form.FormProtector, CakePHP's FormProtectionComponent.
type FormProtectionComponent struct {
	BaseComponent
}

// NewFormProtectionComponent creates a FormProtectionComponent with CakePHP's
// default configuration merged with config.
func NewFormProtectionComponent(registry *ComponentRegistry, config map[string]any) (*FormProtectionComponent, error) {
	defaults := map[string]any{
		"validate":                  true,
		"unlockedFields":            []string{},
		"unlockedActions":           []string{},
		"validationFailureCallback": nil,
	}
	c := &FormProtectionComponent{}
	if err := c.Init(c, registry, defaults, config, nil); err != nil {
		return nil, err
	}
	return c, nil
}

// ImplementedEvents returns the Controller.startup listener binding.
func (c *FormProtectionComponent) ImplementedEvents() []event.Binding {
	return []event.Binding{
		event.Bind("Controller.startup", event.Func(c.Startup)),
	}
}

// UnlockActions adds actions to the unlockedActions config list (merging by
// default, or replacing when merge is false), FormProtectionComponent::unlockActions.
func (c *FormProtectionComponent) UnlockActions(actions []string, merge ...bool) *FormProtectionComponent {
	doMerge := true
	if len(merge) > 0 {
		doMerge = merge[0]
	}
	updated := slices.Clone(actions)
	if doMerge {
		updated = append(stringSliceConfig(c.GetConfig("unlockedActions")), updated...)
	}
	_ = c.ReplaceConfig(map[string]any{"unlockedActions": updated})
	return c
}

// UnlockFields adds field names to the unlockedFields config list (merging by
// default, or replacing when merge is false), FormProtectionComponent::unlockFields.
func (c *FormProtectionComponent) UnlockFields(fields []string, merge ...bool) *FormProtectionComponent {
	doMerge := true
	if len(merge) > 0 {
		doMerge = merge[0]
	}
	updated := slices.Clone(fields)
	if doMerge {
		updated = append(stringSliceConfig(c.GetConfig("unlockedFields")), updated...)
	}
	_ = c.ReplaceConfig(map[string]any{"unlockedFields": updated})
	return c
}

// Startup validates the submitted _Token on Controller.startup, attaches the
// formTokenData request attribute, and strips _Token from the request's parsed
// body, CakePHP's FormProtectionComponent::startup.
func (c *FormProtectionComponent) Startup(_ context.Context, e *event.Event) error {
	ctrl := c.Controller()
	if ctrl == nil {
		if sub, ok := e.Subject().(Controller); ok {
			ctrl = sub
		}
	}
	if ctrl == nil {
		return nil
	}
	b := ctrl.baseController()
	req := b.Request()
	if req == nil {
		return nil
	}

	data := req.ParsedBody()
	hasData := len(data) > 0 || req.IsMethod("PUT", "POST", "DELETE", "PATCH")

	action := ""
	if p, ok := routing.RequestParams(req); ok && p != nil {
		action = p.Action
	}

	validate := true
	if v, ok := c.GetConfig("validate").(bool); ok {
		validate = v
	}
	unlockedActions := stringSliceConfig(c.GetConfig("unlockedActions"))
	unlockedFields := stringSliceConfig(c.GetConfig("unlockedFields"))

	if !slices.Contains(unlockedActions, action) && hasData && validate {
		sessionID := ""
		if sess := req.Session(); sess != nil {
			_ = sess.Start()
			sessionID = sess.ID()
		}
		target := requestActionURL(req)
		debug := formProtectionDebug(c)

		protector := form.NewFormProtector(debug, unlockedFields...)
		if !protector.Validate(data, target, sessionID) {
			resp, err := c.validationFailure(protector, debug)
			if err != nil {
				return err
			}
			if resp != nil {
				e.SetResult(resp)
			}
			return nil
		}
	}

	tokenUnlocked := unlockedFields
	if tokenUnlocked == nil {
		tokenUnlocked = []string{}
	}
	req = req.WithAttribute("formTokenData", map[string]any{
		"unlockedFields": slices.Clone(tokenUnlocked),
	})
	if _, hasToken := data["_Token"]; hasToken {
		req = req.WithoutData("_Token")
	}
	b.SetRequest(req)
	return nil
}

func (c *FormProtectionComponent) validationFailure(protector *form.FormProtector, debug bool) (*cakehttp.Response, error) {
	msg := FormProtectionDefaultMessage
	if debug {
		if errMsg := protector.GetError(); errMsg != "" {
			msg = errMsg
		}
	}
	fpErr := NewFormProtectionError(msg)

	if raw := c.GetConfig("validationFailureCallback"); raw != nil {
		switch cb := raw.(type) {
		case FormProtectionFailureCallback:
			if cb != nil {
				return cb(fpErr)
			}
		case func(*FormProtectionError) (*cakehttp.Response, error):
			if cb != nil {
				return cb(fpErr)
			}
		}
	}
	return nil, fpErr
}

func formProtectionDebug(c *FormProtectionComponent) bool {
	if v, ok := c.GetConfig("debug").(bool); ok {
		return v
	}
	if v, ok := core.AppConfig().Read("debug").(bool); ok {
		return v
	}
	return false
}

func requestActionURL(req *cakehttp.ServerRequest) string {
	target := req.RequestTarget()
	if target == "" {
		target = "/"
	}
	if base, ok := req.Attribute(routing.BaseAttribute); ok {
		if bs, ok := base.(string); ok && bs != "" && bs != "/" {
			return strings.TrimRight(bs, "/") + "/" + strings.TrimLeft(target, "/")
		}
	}
	return target
}

func stringSliceConfig(v any) []string {
	switch s := v.(type) {
	case nil:
		return []string{}
	case []string:
		return slices.Clone(s)
	case string:
		if s == "" {
			return []string{}
		}
		return []string{s}
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if str, ok := item.(string); ok {
				out = append(out, str)
			}
		}
		return out
	default:
		return []string{}
	}
}
