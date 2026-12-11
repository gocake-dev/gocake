package migrations

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"strconv"

	"github.com/gocake-dev/gocake/console"
)

// Migrations provides a programmatic (non-CLI) interface to run migrations
// and seeds, porting CakePHP's Migrations\Migrations facade.
type Migrations struct {
	defaults Options
	source   *Source
	seeds    *SeedSource
	io       *console.ConsoleIo
}

// NewMigrations returns a Migrations facade with default options (such as
// `connection`, `plugin`, `source`), migration source, and optional seed
// source.
func NewMigrations(defaults Options, source *Source, seeds *SeedSource) *Migrations {
	cp := Options{}
	maps.Copy(cp, defaults)
	var out, errBuf bytes.Buffer
	io := console.NewConsoleIo(console.NewConsoleOutput(&out), console.NewConsoleOutput(&errBuf), nil)
	return &Migrations{
		defaults: cp,
		source:   source,
		seeds:    seeds,
		io:       io,
	}
}

// SetIO overrides the ConsoleIo used by the facade.
func (m *Migrations) SetIO(io *console.ConsoleIo) *Migrations {
	m.io = io
	return m
}

func (m *Migrations) mergeOptions(opts Options) Options {
	merged := Options{}
	maps.Copy(merged, m.defaults)
	maps.Copy(merged, opts)
	return merged
}

func (m *Migrations) resolveManager(ctx context.Context, opts Options, forSeeds bool) (*Manager, error) {
	merged := m.mergeOptions(opts)
	var src *Source
	var seeds *SeedSource
	var err error
	if forSeeds {
		seeds, err = resolveSeedSource(m.seeds, optionStr(merged, "plugin"), optionStr(merged, "source"))
		if err != nil {
			return nil, err
		}
	} else {
		src, err = resolveSource(m.source, optionStr(merged, "plugin"), optionStr(merged, "source"))
		if err != nil {
			return nil, err
		}
	}
	factory := NewManagerFactory(merged)
	return factory.CreateManager(ctx, m.io, src, seeds)
}

// Status returns the status of every migration.
func (m *Migrations) Status(ctx context.Context, opts Options) ([]MigrationStatus, error) {
	mgr, err := m.resolveManager(ctx, opts, false)
	if err != nil {
		return nil, err
	}
	return mgr.Status(ctx)
}

// Migrate runs pending migrations according to opts (`target`, `date`,
// `count`, `fake`, `connection`, `plugin`, `source`).
func (m *Migrations) Migrate(ctx context.Context, opts Options) (bool, error) {
	merged := m.mergeOptions(opts)
	mgr, err := m.resolveManager(ctx, merged, false)
	if err != nil {
		return false, err
	}
	fake, _ := merged["fake"].(bool)
	if dateRaw, ok := merged["date"].(string); ok && dateRaw != "" {
		until, err := parseMigrateDate(dateRaw)
		if err != nil {
			return false, err
		}
		if err := mgr.MigrateToDate(ctx, until, fake); err != nil {
			return false, err
		}
		return true, nil
	}
	var target *int64
	if raw, ok := merged["target"]; ok && raw != nil && raw != "" {
		v, err := parseVersionOpt(raw)
		if err != nil {
			return false, err
		}
		target = &v
	}
	count, _ := merged["count"].(int)
	if err := mgr.Migrate(ctx, MigrateOptions{Target: target, Fake: fake, Count: count}); err != nil {
		return false, err
	}
	return true, nil
}

// Rollback reverts migrations according to opts (`target`, `date`, `count`,
// `force`, `fake`, `connection`, `plugin`, `source`).
func (m *Migrations) Rollback(ctx context.Context, opts Options) (bool, error) {
	merged := m.mergeOptions(opts)
	mgr, err := m.resolveManager(ctx, merged, false)
	if err != nil {
		return false, err
	}
	force, _ := merged["force"].(bool)
	fake, _ := merged["fake"].(bool)
	if count, ok := merged["count"].(int); ok && count > 0 {
		if err := mgr.RollbackByCount(ctx, count, force, fake); err != nil {
			return false, err
		}
		return true, nil
	}
	target := optionStr(merged, "target")
	if v, ok := merged["target"].(int64); ok {
		target = strconv.FormatInt(v, 10)
	} else if v, ok := merged["target"].(int); ok {
		target = strconv.Itoa(v)
	}
	targetMustMatch := true
	if dateRaw := optionStr(merged, "date"); dateRaw != "" {
		t, err := targetFromDate(dateRaw)
		if err != nil {
			return false, err
		}
		target = t
		targetMustMatch = false
	}
	if err := mgr.Rollback(ctx, target, force, targetMustMatch, fake); err != nil {
		return false, err
	}
	return true, nil
}

// MarkMigrated marks migrations as applied without executing them.
func (m *Migrations) MarkMigrated(ctx context.Context, version string, opts Options) (bool, error) {
	merged := m.mergeOptions(opts)
	only, _ := merged["only"].(bool)
	exclude, _ := merged["exclude"].(bool)
	target := optionStr(merged, "target")
	if v, ok := merged["target"].(int64); ok {
		target = strconv.FormatInt(v, 10)
	} else if v, ok := merged["target"].(int); ok {
		target = strconv.Itoa(v)
	}
	if (only && exclude) || ((only || exclude) && target == "") {
		return false, fmt.Errorf("%w: you should use `--exclude` OR `--only` (not both) along with a `--target`", ErrInvalidArgument)
	}
	mgr, err := m.resolveManager(ctx, merged, false)
	if err != nil {
		return false, err
	}
	versions, err := mgr.VersionsToMark(version, target, only, exclude)
	if err != nil {
		return false, err
	}
	if _, err := mgr.MarkVersionsAsMigrated(ctx, versions); err != nil {
		return false, err
	}
	return true, nil
}

// Seed runs one or all seeders according to opts (`seed`, `connection`,
// `plugin`, `source`).
func (m *Migrations) Seed(ctx context.Context, opts Options) (bool, error) {
	merged := m.mergeOptions(opts)
	mgr, err := m.resolveManager(ctx, merged, true)
	if err != nil {
		return false, err
	}
	if err := mgr.Seed(ctx, optionStr(merged, "seed")); err != nil {
		return false, err
	}
	return true, nil
}

func optionStr(opts Options, key string) string {
	s, _ := opts[key].(string)
	return s
}

func parseVersionOpt(raw any) (int64, error) {
	switch v := raw.(type) {
	case int64:
		return v, nil
	case int:
		return int64(v), nil
	case string:
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("%w: the target %q is not a version", ErrInvalidArgument, v)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("%w: invalid target %T", ErrInvalidArgument, raw)
	}
}
