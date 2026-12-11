package migrations

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/gocake-dev/gocake/console"
)

// Breakpoint actions for Manager.markBreakpoint.
const (
	BreakpointToggle = 1
	BreakpointSet    = 2
	BreakpointUnset  = 3
)

// Manager applies and reverts an application's migrations and runs seeds on
// an adapter, printing what it does. It ports the plugin's Manager and
// Environment.
type Manager struct {
	adapter Adapter
	source  *Source
	seeds   *SeedSource
	config  *Config
	io      *console.ConsoleIo
	// now is the clock the schema table's times come from.
	now func() time.Time
}

// NewManager returns a manager for the migrations of source on adapter,
// printing to io.
func NewManager(adapter Adapter, source *Source, io *console.ConsoleIo) *Manager {
	if source == nil {
		source = NewSource()
	}
	return &Manager{adapter: adapter, source: source, io: io, now: time.Now}
}

// Adapter returns the manager's adapter.
func (m *Manager) Adapter() Adapter { return m.adapter }

// SetAdapter replaces the manager's adapter.
func (m *Manager) SetAdapter(adapter Adapter) *Manager { m.adapter = adapter; return m }

// IO returns the manager's ConsoleIo.
func (m *Manager) IO() *console.ConsoleIo { return m.io }

// SetConfig sets the manager's Config.
func (m *Manager) SetConfig(cfg *Config) *Manager { m.config = cfg; return m }

// Config returns the manager's Config.
func (m *Manager) Config() *Config { return m.config }

// SetSeeds sets the manager's SeedSource.
func (m *Manager) SetSeeds(seeds *SeedSource) *Manager { m.seeds = seeds; return m }

// Seeds returns the seeds ordered by dependencies.
func (m *Manager) Seeds() []Seed {
	if m.seeds == nil {
		return nil
	}
	return m.seeds.Seeds()
}

// CurrentVersion returns the latest applied migration version, or 0 when
// none have been applied.
func (m *Manager) CurrentVersion(ctx context.Context) (int64, error) {
	versions, err := m.Versions(ctx)
	if err != nil || len(versions) == 0 {
		return 0, err
	}
	return versions[len(versions)-1], nil
}

// IsMigrated reports whether version has already been applied.
func (m *Manager) IsMigrated(ctx context.Context, version int64) (bool, error) {
	versions, err := m.Versions(ctx)
	if err != nil {
		return false, err
	}
	return slices.Contains(versions, version), nil
}

// MarkMigrated records version as applied without executing it.
func (m *Manager) MarkMigrated(ctx context.Context, version int64) error {
	for _, mig := range m.source.Migrations() {
		if mig.base().version == version {
			now := m.now()
			return m.adapter.Migrated(ctx, version, mig.base().name, DirectionUp, now, now)
		}
	}
	return fmt.Errorf("%w: a migration matching version number `%d` could not be found", ErrInvalidArgument, version)
}

// VersionsToMark determines which versions `mark_migrated` should mark.
// It ports Manager::getVersionsToMark.
func (m *Manager) VersionsToMark(versionArg, targetArg string, only, exclude bool) ([]int64, error) {
	migrations := m.source.Migrations()
	versions := make([]int64, len(migrations))
	for i, mig := range migrations {
		versions[i] = mig.base().version
	}
	if (versionArg == "" && targetArg == "") || versionArg == "all" || versionArg == "*" {
		return versions, nil
	}
	raw := targetArg
	if raw == "" {
		raw = versionArg
	}
	version, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: migration `%s` was not found", ErrInvalidArgument, raw)
	}
	if only || versionArg != "" {
		if !slices.Contains(versions, version) {
			return nil, fmt.Errorf("%w: migration `%d` was not found", ErrInvalidArgument, version)
		}
		return []int64{version}, nil
	}
	idx := slices.Index(versions, version)
	if idx < 0 {
		return nil, fmt.Errorf("%w: migration `%d` was not found", ErrInvalidArgument, version)
	}
	end := idx + 1
	if exclude {
		end = idx
	}
	return versions[:end], nil
}

// MarkVersionsAsMigrated marks every version in versions as applied inside
// one transaction, returning the human-readable status lines.
func (m *Manager) MarkVersionsAsMigrated(ctx context.Context, versions []int64) ([]string, error) {
	if len(versions) == 0 {
		return []string{"<info>No migrations were found. Nothing to mark as migrated.</info>"}, nil
	}
	var out []string
	err := withMigrationLock(ctx, m.adapter, func(ctx context.Context) error {
		return m.adapter.Transactional(ctx, func(ctx context.Context) error {
			for _, v := range versions {
				migrated, err := m.IsMigrated(ctx, v)
				if err != nil {
					return err
				}
				if migrated {
					out = append(out, fmt.Sprintf("<info>Skipping migration `%d` (already migrated).</info>", v))
					continue
				}
				if err := m.MarkMigrated(ctx, v); err != nil {
					out = append(out,
						fmt.Sprintf("<error>An error occurred while marking migration `%d` as migrated : %s</error>", v, err.Error()),
						"<error>All marked migrations during this process were unmarked.</error>",
					)
					return err
				}
				out = append(out, fmt.Sprintf("<info>Migration `%d` successfully marked migrated !</info>", v))
			}
			return nil
		})
	})
	return out, err
}

func (m *Manager) isVersionOrderCreationTime() bool {
	if m.config != nil {
		return m.config.IsVersionOrderCreationTime()
	}
	if order, ok := m.adapter.Option("version_order").(string); ok && order != "" {
		return order == VersionOrderCreation
	}
	return true
}

// RollbackToDate reverts migrations applied after date.
func (m *Manager) RollbackToDate(ctx context.Context, date time.Time, force bool) error {
	versions, err := m.Versions(ctx)
	if err != nil {
		return err
	}
	slices.Sort(versions)
	slices.Reverse(versions)
	stamp, err := strconv.ParseInt(date.Format(versionLayout), 10, 64)
	if err != nil {
		return fmt.Errorf("%w: the date %s is out of range", ErrInvalidArgument, date)
	}
	if len(versions) == 0 || stamp > versions[0] {
		m.io.Out("No migrations to rollback")
		return nil
	}
	if stamp < versions[len(versions)-1] {
		m.io.Out("Rolling back all migrations")
		return m.Rollback(ctx, "0", force, true, false)
	}
	var target int64
	for _, v := range versions {
		target = v
		if stamp > v {
			break
		}
	}
	m.io.Out(fmt.Sprintf("Rolling back to version %d", target))
	return m.Rollback(ctx, strconv.FormatInt(target, 10), force, true, false)
}

// Versions returns the versions applied, in order.
func (m *Manager) Versions(ctx context.Context) ([]int64, error) {
	log, err := m.adapter.VersionLog(ctx)
	if err != nil {
		return nil, err
	}
	versions := make([]int64, len(log))
	for i, e := range log {
		versions[i] = e.Version
	}
	return versions, nil
}

// MigrateOptions are the options of Manager.Migrate; the zero value
// migrates to the newest version.
type MigrateOptions struct {
	// Target is the version to migrate to; nil is the newest migration.
	Target *int64
	// Fake records the migrations as run without running them.
	Fake bool
	// Count, above 0, applies at most that many pending migrations.
	Count int
}

// Migrate brings the database to opts.Target. Going up applies, in
// version order, every migration up to the target that has not been
// applied; going down reverts, newest first, the applied ones above it.
// An unknown target (other than 0) prints a warning and changes nothing.
// It ports the plugin's Manager::migrate.
func (m *Manager) Migrate(ctx context.Context, opts MigrateOptions) error {
	return withMigrationLock(ctx, m.adapter, func(ctx context.Context) error {
		return m.migrateUnlocked(ctx, opts)
	})
}

func (m *Manager) migrateUnlocked(ctx context.Context, opts MigrateOptions) error {
	target, fake, count := opts.Target, opts.Fake, opts.Count
	versions, err := m.Versions(ctx)
	if err != nil {
		return err
	}
	migrations := m.source.Migrations()
	if len(versions) == 0 && len(migrations) == 0 {
		return nil
	}
	var current int64
	if len(versions) > 0 {
		current = versions[len(versions)-1]
	}
	var version int64
	if target != nil {
		// Only a target the user gave must name a migration: the newest
		// applied version may belong to one that no longer exists.
		version = *target
		if version != 0 && !slices.ContainsFunc(migrations, func(mig Migration) bool { return mig.base().version == version }) {
			m.io.Out(fmt.Sprintf("<comment>warning</comment> %d is not a valid version", version))
			return nil
		}
	} else {
		for _, v := range versions {
			version = max(version, v)
		}
		for _, mig := range migrations {
			version = max(version, mig.base().version)
		}
	}

	if version <= current {
		for _, mig := range slices.Backward(migrations) {
			v := mig.base().version
			if v > version && slices.Contains(versions, v) {
				if err := m.ExecuteMigration(ctx, mig, DirectionDown, fake); err != nil {
					return err
				}
			}
		}
	}
	done := 0
	for _, mig := range migrations {
		v := mig.base().version
		if v > version || (count > 0 && done >= count) {
			break
		}
		if !slices.Contains(versions, v) {
			if err := m.ExecuteMigration(ctx, mig, DirectionUp, fake); err != nil {
				return err
			}
			done++
		}
	}
	return nil
}

// MigrateToDate migrates to the newest migration whose version is before
// date (written YYYYMMDDHHIISS), printing "Migrating to version ...", or
// prints "No migrations to run" when every migration is later. It ports
// the plugin's Manager::migrateToDateTime.
func (m *Manager) MigrateToDate(ctx context.Context, date time.Time, fake bool) error {
	stamp, err := strconv.ParseInt(date.Format(versionLayout), 10, 64)
	if err != nil {
		return fmt.Errorf("%w: the date %s is out of range", ErrInvalidArgument, date)
	}
	var target *int64
	for _, mig := range m.source.Migrations() {
		if v := mig.base().version; v < stamp {
			target = &v
		}
	}
	if target == nil {
		m.io.Out("No migrations to run")
		return nil
	}
	m.io.Out(fmt.Sprintf("Migrating to version %d", *target))
	return m.Migrate(ctx, MigrateOptions{Target: target, Fake: fake})
}

// Rollback reverts applied migrations, newest first, down to target,
// which stays applied. It ports the plugin's Manager::rollback with
// version order "creation":
//
//   - "" reverts the last applied migration;
//   - "0" or "all" reverts every one;
//   - a version reverts those above it; with targetMustMatch, a version
//     that is not one of the migrations prints "Target version (...) not
//     found" and changes nothing, otherwise it is a bound;
//   - any other text is the name of an applied migration to go back to.
//
// Applied versions whose migration no longer exists are left alone. A
// migration marked as a breakpoint stops the rollback unless force is
// set. With fake, the migrations are recorded as reverted without running
// them.
func (m *Manager) Rollback(ctx context.Context, target string, force, targetMustMatch, fake bool) error {
	return withMigrationLock(ctx, m.adapter, func(ctx context.Context) error {
		return m.rollbackUnlocked(ctx, target, force, targetMustMatch, fake)
	})
}

func (m *Manager) rollbackUnlocked(ctx context.Context, target string, force, targetMustMatch, fake bool) error {
	log, err := m.adapter.VersionLog(ctx)
	if err != nil {
		return err
	}
	byVersion := map[int64]Migration{}
	for _, mig := range m.source.Migrations() {
		byVersion[mig.base().version] = mig
	}
	// The applied versions that still have a migration, oldest first.
	var executed []VersionLogEntry
	for _, e := range log {
		if _, ok := byVersion[e.Version]; ok {
			executed = append(executed, e)
		}
	}

	var version int64
	hasTarget := target != ""
	switch {
	case target == "all" || target == "0":
		version = 0
	case !hasTarget:
	default:
		v, err := strconv.ParseInt(target, 10, 64)
		if err != nil {
			i := slices.IndexFunc(executed, func(e VersionLogEntry) bool { return e.MigrationName == target })
			if i < 0 {
				m.io.Out(fmt.Sprintf("<error>No migration found with name (%s)</error>", target))
				return nil
			}
			v = executed[i].Version
		}
		version = v
	}

	if len(executed) == 0 || (hasTarget && version == executed[len(executed)-1].Version) {
		m.io.Out("<error>No migrations to rollback</error>")
		return nil
	}
	if !hasTarget {
		if len(executed) >= 2 {
			version = executed[len(executed)-2].Version
		}
	}
	if targetMustMatch && version != 0 {
		if _, ok := byVersion[version]; !ok {
			m.io.Out(fmt.Sprintf("<error>Target version (%d) not found</error>", version))
			return nil
		}
	}

	creationOrder := m.isVersionOrderCreationTime()
	rolledBack := false
	for _, e := range slices.Backward(executed) {
		if targetMustMatch && e.Version == version {
			break
		}
		if !targetMustMatch {
			if creationOrder && e.Version <= version {
				break
			}
			if !creationOrder {
				execStamp := startTimeStamp(e.StartTime)
				if execStamp <= version {
					break
				}
			}
		}
		if e.Breakpoint && !force {
			m.io.Out("<error>Breakpoint reached. Further rollbacks inhibited.</error>")
			break
		}
		if err := m.ExecuteMigration(ctx, byVersion[e.Version], DirectionDown, fake); err != nil {
			return err
		}
		rolledBack = true
	}
	if !rolledBack {
		m.io.Out("<error>No migrations to rollback</error>")
	}
	return nil
}

func startTimeStamp(startTime string) int64 {
	t, err := time.Parse(time.DateTime, startTime)
	if err != nil {
		return 0
	}
	v, _ := strconv.ParseInt(t.Format(versionLayout), 10, 64)
	return v
}

// RollbackByCount reverts the last count applied migrations. It ports the
// plugin's Manager::rollbackByCount. A count below 1 is an error wrapping
// ErrInvalidArgument (the plugin rolls back nothing).
func (m *Manager) RollbackByCount(ctx context.Context, count int, force, fake bool) error {
	if count < 1 {
		return fmt.Errorf("%w: rollback count must be at least 1, got %d", ErrInvalidArgument, count)
	}
	log, err := m.adapter.VersionLog(ctx)
	if err != nil {
		return err
	}
	target := "0"
	if keep := len(log) - count; keep > 0 {
		target = strconv.FormatInt(log[keep-1].Version, 10)
	}
	return m.Rollback(ctx, target, force, false, fake)
}

// MigrationStatus is one line of `migrations status`.
type MigrationStatus struct {
	// Status is "up" or "down".
	Status string `json:"status"`
	ID     int64  `json:"id"`
	// Name is the migration's name, or the name recorded in the schema
	// table for a missing one.
	Name string `json:"name"`
	// Missing marks an applied version whose migration no longer exists.
	Missing bool `json:"-"`
	// Breakpoint reports whether a rollback breakpoint is set on this version.
	Breakpoint bool `json:"-"`
}

// Status lists every migration and every applied version whose migration
// is missing, in version order. It ports the plugin's
// Manager::printStatus.
func (m *Manager) Status(ctx context.Context) ([]MigrationStatus, error) {
	migrations := m.source.Migrations()
	if len(migrations) == 0 {
		return nil, nil
	}
	log, err := m.adapter.VersionLog(ctx)
	if err != nil {
		return nil, err
	}
	applied := map[int64]VersionLogEntry{}
	for _, e := range log {
		applied[e.Version] = e
	}
	out := make([]MigrationStatus, 0, len(migrations)+len(log))
	for _, mig := range migrations {
		b := mig.base()
		status := "down"
		bp := false
		if e, ok := applied[b.version]; ok {
			status = "up"
			bp = e.Breakpoint
			delete(applied, b.version)
		}
		out = append(out, MigrationStatus{Status: status, ID: b.version, Name: b.name, Breakpoint: bp})
	}
	for _, e := range applied {
		out = append(out, MigrationStatus{Status: "up", ID: e.Version, Name: e.MigrationName, Missing: true, Breakpoint: e.Breakpoint})
	}
	slices.SortFunc(out, func(a, b MigrationStatus) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// CleanupMissingMigrations removes from the schema table the applied
// versions whose migration no longer exists and returns how many it
// removed. It ports the plugin's Manager::cleanupMissingMigrations.
func (m *Manager) CleanupMissingMigrations(ctx context.Context) (int, error) {
	log, err := m.adapter.VersionLog(ctx)
	if err != nil {
		return 0, err
	}
	known := map[int64]bool{}
	for _, mig := range m.source.Migrations() {
		known[mig.base().version] = true
	}
	var missing []VersionLogEntry
	for _, e := range log {
		if !known[e.Version] {
			missing = append(missing, e)
		}
	}
	if len(missing) == 0 {
		return 0, nil
	}
	now := m.now()
	err = m.adapter.Connection().Transactional(ctx, func(ctx context.Context) error {
		for _, e := range missing {
			if err := m.adapter.Migrated(ctx, e.Version, e.MigrationName, DirectionDown, now, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return len(missing), nil
}

// ExecuteMigration runs one migration in direction and records it in the
// schema table, inside a transaction unless the migration declines one.
func (m *Manager) ExecuteMigration(ctx context.Context, mig Migration, direction string, fake bool) error {
	m.io.Out("")
	if s, ok := mig.(ShouldExecuter); ok && !s.ShouldExecute() {
		m.printStatus(mig, "skipped", "")
		return nil
	}
	status, done := "migrating", "migrated"
	if direction == DirectionDown {
		status, done = "reverting", "reverted"
	}
	m.printStatus(mig, status, "")
	start := m.now()
	if err := m.run(ctx, mig, direction, fake, start); err != nil {
		return err
	}
	m.printStatus(mig, done, fmt.Sprintf("%.4fs", m.now().Sub(start).Seconds()))
	return nil
}

// Seed runs all registered seeds (when seedName is "") or one named seed
// (accepting both "Users" and "UsersSeed"). It ports Manager::seed.
func (m *Manager) Seed(ctx context.Context, seedName string) error {
	seeds := m.Seeds()
	if seedName == "" {
		for _, s := range seeds {
			if err := m.ExecuteSeed(ctx, s); err != nil {
				return err
			}
		}
		return nil
	}
	byName := make(map[string]Seed, len(seeds))
	for _, s := range seeds {
		byName[s.seedBase().name] = s
	}
	if s, ok := byName[seedName+"Seed"]; ok {
		return m.ExecuteSeed(ctx, s)
	}
	if s, ok := byName[seedName]; ok {
		return m.ExecuteSeed(ctx, s)
	}
	return fmt.Errorf("%w: the seed `%s` does not exist", ErrSeedNotFound, seedName)
}

// ExecuteSeed runs one seed, respecting ShouldExecute and SeedInitializer.
// It ports Manager::executeSeed.
func (m *Manager) ExecuteSeed(ctx context.Context, s Seed) error {
	m.io.Out("")
	b := s.seedBase()
	b.adapter = m.adapter
	b.io = m.io
	b.config = m.config
	b.manager = m
	if se, ok := s.(ShouldExecuter); ok && !se.ShouldExecute() {
		m.printStatusOutput(b.name, "skipped", "")
		return nil
	}
	m.printStatusOutput(b.name, "seeding", "")
	start := m.now()
	if init, ok := s.(SeedInitializer); ok {
		if err := init.Init(ctx); err != nil {
			return err
		}
	}
	if err := s.Run(ctx); err != nil {
		return err
	}
	m.printStatusOutput(b.name, "seeded", fmt.Sprintf("%.4fs", m.now().Sub(start).Seconds()))
	return nil
}

// ToggleBreakpoint toggles the breakpoint on version (or the latest applied
// version when nil).
func (m *Manager) ToggleBreakpoint(ctx context.Context, version *int64) error {
	return m.markBreakpoint(ctx, version, BreakpointToggle)
}

// SetBreakpoint sets a breakpoint on version (or the latest applied version
// when nil).
func (m *Manager) SetBreakpoint(ctx context.Context, version *int64) error {
	return m.markBreakpoint(ctx, version, BreakpointSet)
}

// UnsetBreakpoint clears the breakpoint on version (or the latest applied
// version when nil).
func (m *Manager) UnsetBreakpoint(ctx context.Context, version *int64) error {
	return m.markBreakpoint(ctx, version, BreakpointUnset)
}

// RemoveBreakpoints clears every breakpoint in the schema table.
func (m *Manager) RemoveBreakpoints(ctx context.Context) error {
	n, err := m.adapter.ResetAllBreakpoints(ctx)
	if err != nil {
		return err
	}
	m.io.Out(fmt.Sprintf(" %d breakpoints cleared.", n))
	return nil
}

func (m *Manager) markBreakpoint(ctx context.Context, version *int64, mark int) error {
	migrations := m.source.Migrations()
	log, err := m.adapter.VersionLog(ctx)
	if err != nil {
		return err
	}
	if len(log) == 0 || len(migrations) == 0 {
		return nil
	}
	byVersion := make(map[int64]Migration, len(migrations))
	for _, mig := range migrations {
		byVersion[mig.base().version] = mig
	}
	logByVersion := make(map[int64]VersionLogEntry, len(log))
	for _, e := range log {
		logByVersion[e.Version] = e
	}
	var target int64
	if version == nil {
		target = log[len(log)-1].Version
	} else {
		target = *version
	}
	if target != 0 {
		_, inLog := logByVersion[target]
		_, inMig := byVersion[target]
		if !inLog || !inMig {
			m.io.Out(fmt.Sprintf("<comment>warning</comment> %d is not a valid version", target))
			return nil
		}
	}
	switch mark {
	case BreakpointToggle:
		if err := m.adapter.ToggleBreakpoint(ctx, target); err != nil {
			return err
		}
	case BreakpointSet:
		if !logByVersion[target].Breakpoint {
			if err := m.adapter.SetBreakpoint(ctx, target); err != nil {
				return err
			}
		}
	case BreakpointUnset:
		if logByVersion[target].Breakpoint {
			if err := m.adapter.UnsetBreakpoint(ctx, target); err != nil {
				return err
			}
		}
	}
	after, err := m.adapter.VersionLog(ctx)
	if err != nil {
		return err
	}
	state := "cleared"
	for _, e := range after {
		if e.Version == target && e.Breakpoint {
			state = "set"
		}
	}
	name := ""
	if mig, ok := byVersion[target]; ok {
		name = mig.base().name
	}
	m.io.Out(fmt.Sprintf(" Breakpoint %s for <info>%d</info> <comment>%s</comment>", state, target, name))
	return nil
}

func (m *Manager) printStatus(mig Migration, status, duration string) {
	m.printStatusOutput(fmt.Sprintf("%d %s", mig.base().version, mig.base().name), status, duration)
}

func (m *Manager) printStatusOutput(name, status, duration string) {
	m.io.Out(fmt.Sprintf(" == <info>%s:</info> <comment>%s %s</comment>", name, status, duration))
}

// run is the plugin's Environment::executeMigration.
func (m *Manager) run(ctx context.Context, mig Migration, direction string, fake bool, start time.Time) error {
	b := mig.base()
	b.adapter, b.io, b.config, b.tables = m.adapter, m.io, m.config, nil
	b.isMigratingUp = direction == DirectionUp
	m.preFlightCheck(mig)
	body := func(ctx context.Context) error {
		if !fake {
			if init, ok := mig.(MigrationInitializer); ok {
				if err := init.Init(ctx); err != nil {
					return fmt.Errorf("migration %d_%s: %w", b.version, b.name, err)
				}
			}
			if err := m.apply(ctx, mig, direction); err != nil {
				return fmt.Errorf("migration %d_%s: %w", b.version, b.name, err)
			}
		}
		return m.adapter.Migrated(ctx, b.version, b.name, direction, start, m.now())
	}
	atomic := true
	if u, ok := mig.(TransactionUser); ok {
		atomic = u.UseTransactions()
	}
	var err error
	if atomic {
		err = m.adapter.Transactional(ctx, body)
	} else {
		err = body(ctx)
	}
	if err != nil {
		return err
	}
	// As in the plugin, the check runs after the commit: the migration
	// stays applied and recorded, and the error reports the unsaved work.
	return b.postFlightCheck()
}

// preFlightCheck warns that a migration with both Change and Up/Down runs
// only Change (the plugin's BaseMigration::preFlightCheck).
func (m *Manager) preFlightCheck(mig Migration) {
	if _, ok := mig.(Changer); !ok {
		return
	}
	_, up := mig.(interface{ Up(context.Context) error })
	_, down := mig.(interface{ Down(context.Context) error })
	if up || down {
		m.io.Out("<comment>warning</comment> Migration contains both Change and Up/Down methods. <warning>Ignoring Up and Down</warning>.")
	}
}

// apply runs the migration's Change, or its Up or Down. Change wins over
// Up and Down, as in the plugin: it is reverted by running it against a
// RecordingAdapter and undoing what it recorded, newest first.
func (m *Manager) apply(ctx context.Context, mig Migration, direction string) error {
	if c, ok := mig.(Changer); ok {
		if direction == DirectionUp {
			return c.Change(ctx)
		}
		b := mig.base()
		recorder := NewRecordingAdapter(m.adapter)
		b.adapter, b.tables = recorder, nil
		err := c.Change(ctx)
		// The tables built while recording stay in b.tables, so that
		// postFlightCheck sees changes the Change method left unsaved.
		b.adapter = m.adapter
		if err != nil {
			return err
		}
		return recorder.ExecuteInvertedCommands(ctx)
	}
	u := mig.(UpDowner)
	if direction == DirectionUp {
		return u.Up(ctx)
	}
	return u.Down(ctx)
}
