// Package settings is the sample of the documentation's configuration
// page: an application's settings loaded from JSON files with
// core.Configure and read by dotted paths.
package settings

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/gocake-dev/gocake/core"
)

// Load reads config/app.json, then config/app_local.json over it when
// the deployment has one: nested settings of the second file are merged
// into those of the first.
func Load(ctx context.Context, dir string) (*core.Configure, error) {
	config := core.NewConfigure()
	config.SetEngine("files", core.NewJSONConfig(dir))
	if err := config.Load(ctx, "app", "files", true); err != nil {
		return nil, err
	}
	if err := config.Load(ctx, "app_local", "files", true); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return config, nil
}

// LoadLayered starts from defaults compiled into the program and lays
// the INI file site.ini over them when the deployment has one. A file
// that is there but does not parse is an error, not a silent default.
func LoadLayered(ctx context.Context, dir string) (*core.Configure, error) {
	defaults := core.NewGoConfig(dir, "settings")
	defaults.Add("defaults", func() map[string]any {
		return map[string]any{
			"App":   map[string]any{"name": "Blog", "pageSize": int64(20)},
			"Email": map[string]any{"default": map[string]any{"from": "noreply@example.com"}},
		}
	})
	config := core.NewConfigure()
	config.SetEngine("defaults", defaults)
	config.SetEngine("ini", core.NewIniConfig(dir, ""))
	if err := config.Load(ctx, "defaults", "defaults", false); err != nil {
		return nil, err
	}
	if err := config.Load(ctx, "site", "ini", true); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return config, nil
}

// MailFrom returns the sender of the application's e-mail, a setting the
// application cannot run without.
func MailFrom(config *core.Configure) (string, error) {
	from, err := config.ReadOrFail("Email.default.from")
	if err != nil {
		return "", err
	}
	return fmt.Sprint(from), nil
}

// PageSize returns how many rows a listing shows: "App.pageSize", or 20
// when it is not set or not a positive whole number. JSON gives the
// setting as a number and INI as a string; core.ToInt takes both.
func PageSize(config *core.Configure) int {
	n, ok := core.ToInt(config.Read("App.pageSize"))
	if !ok || n < 1 || n > 1000 {
		return 20
	}
	return int(n)
}

// ApplyEnvironment lets the deployment's environment override settings:
// DEBUG ("1" or "0") switches debug mode, and an unset variable leaves the
// setting as the files gave it.
func ApplyEnvironment(config *core.Configure) error {
	raw, ok := core.Env("DEBUG")
	if !ok {
		return nil
	}
	debug, ok := core.ToBool(raw)
	if !ok {
		return fmt.Errorf("DEBUG must be 1 or 0, not %q", raw)
	}
	return config.Write("debug", debug)
}

// Notifier sends alerts. Its settings start from the type's defaults,
// and each notifier may change them.
type Notifier struct {
	*core.InstanceConfig
}

// NewNotifier returns a Notifier whose defaults are merged with config:
// nested maps keep the defaults config does not name.
func NewNotifier(config map[string]any) (*Notifier, error) {
	n := &Notifier{InstanceConfig: core.NewInstanceConfig(map[string]any{
		"retries":  3,
		"channels": map[string]any{"mail": true, "sms": false},
	})}
	if err := n.MergeConfig(config); err != nil {
		return nil, err
	}
	return n, nil
}

// Notifiers holds the configured notifiers' settings by name.
var Notifiers core.Registry[map[string]any]

// NotifierNamed builds the notifier configured under name.
func NotifierNamed(name string) (*Notifier, error) {
	config, err := Notifiers.GetOrFail(name)
	if err != nil {
		return nil, err
	}
	return NewNotifier(config)
}
