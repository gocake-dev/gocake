package rulestest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

type uniqueRaceAccount struct {
	orm.Entity
	ID       int    `orm:"id"`
	Email    string `orm:"email"`
	Username string `orm:"username"`
	TeamID   int    `orm:"team_id"`
	Serial   string `orm:"serial"`
	Slug     string `orm:"slug"`
}

func setupUniqueRaceAccounts(t *testing.T, kind, dsn string) (string, *database.Connection) {
	t.Helper()
	name := ormtest.Connect(t, kind, dsn)
	raw, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := raw.(*database.Connection)
	pk := map[string]string{
		"sqlite":   "INTEGER PRIMARY KEY AUTOINCREMENT",
		"mysql":    "INTEGER AUTO_INCREMENT PRIMARY KEY",
		"postgres": "SERIAL PRIMARY KEY",
	}[kind]
	stmts := []string{
		`CREATE TABLE race_accounts (
			id ` + pk + `,
			email VARCHAR(190) NOT NULL,
			username VARCHAR(80) NOT NULL,
			team_id INTEGER NOT NULL,
			serial VARCHAR(40) NOT NULL,
			slug VARCHAR(80) NOT NULL
		)`,
		`CREATE UNIQUE INDEX idx_race_accounts_email ON race_accounts (email)`,
		`CREATE UNIQUE INDEX idx_race_accounts_username ON race_accounts (username)`,
		`CREATE UNIQUE INDEX idx_race_accounts_team_serial ON race_accounts (team_id, serial)`,
		`CREATE UNIQUE INDEX idx_race_accounts_slug ON race_accounts (slug)`,
	}
	for _, stmt := range stmts {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return name, conn
}

func newUniqueRaceTable(connName string) *orm.Table[uniqueRaceAccount] {
	tbl := orm.NewTable[uniqueRaceAccount](orm.TableConfig{
		Alias:      "RaceAccounts",
		Table:      "race_accounts",
		Connection: connName,
	})
	tbl.OnBuildRules(func(_ context.Context, _ *event.Event, rules *orm.RulesChecker[uniqueRaceAccount]) error {
		rules.
			Add(rules.IsUnique([]string{"email"}, "email is already registered")).
			Add(rules.IsUnique([]string{"username"}, "username is taken")).
			Add(rules.IsUnique([]string{"team_id", "serial"}, "serial already exists in team"))
		// Note: slug intentionally has NO IsUnique rule to verify unruled DB
		// unique constraints still return a database error rather than a false
		// field error on another column.
		return nil
	})
	return tbl
}

func TestSaveMapsUniqueConstraintRaceToValidationError(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		connName, conn := setupUniqueRaceAccounts(t, kind, dsn)

		// 1. Deterministic race after checkRules (outside an outer transaction):
		// rival commits out-of-band on context.Background() inside OnBeforeSave,
		// then Save / SaveOrFail hits the DB unique index and maps it to _isUnique.
		t.Run("atomic_save_and_save_or_fail", func(t *testing.T) {
			tbl := newUniqueRaceTable(connName)
			rival := orm.NewTable[uniqueRaceAccount](orm.TableConfig{
				Alias:      "RaceAccounts",
				Table:      "race_accounts",
				Connection: connName,
			})
			rivalSeq := 0
			tbl.OnBeforeSave(func(_ context.Context, _ *event.Event, u *uniqueRaceAccount, _ bool) error {
				rivalSeq++
				return rival.SaveOrFail(context.Background(), &uniqueRaceAccount{
					Email:    u.Email,
					Username: fmt.Sprintf("other-user-%d", rivalSeq),
					TeamID:   99,
					Serial:   fmt.Sprintf("OTHER-%d", rivalSeq),
					Slug:     fmt.Sprintf("other-slug-%d", rivalSeq),
				})
			})

			var opts []orm.SaveOption
			if kind == "sqlite" {
				// SQLite uses a single-writer pool connection, so an out-of-band
				// commit during OnBeforeSave requires Atomic(false); MySQL and
				// PostgreSQL run with default Atomic(true) across pool connections.
				opts = append(opts, orm.Atomic(false))
			}

			candidate := &uniqueRaceAccount{
				Email:    "ann@example.com",
				Username: "ann",
				TeamID:   1,
				Serial:   "S1",
				Slug:     "ann-slug",
			}
			saved, err := tbl.Save(ctx, candidate, opts...)
			if err != nil || saved {
				t.Fatalf("Save = (%v, %v), want (false, nil)", saved, err)
			}
			if candidate.ID != 0 {
				t.Fatalf("candidate.ID = %d, want 0 after failed save", candidate.ID)
			}
			wantErrs := validation.Errors{
				"email": {{Rule: "_isUnique", Message: "email is already registered"}},
			}
			if !reflect.DeepEqual(candidate.Errors(), wantErrs) {
				t.Fatalf("candidate.Errors() = %#v, want %#v", candidate.Errors(), wantErrs)
			}

			// SaveOrFail returns 422 *PersistenceFailedError carrying the _isUnique error.
			candidate2 := &uniqueRaceAccount{
				Email:    "bob@example.com",
				Username: "bob",
				TeamID:   1,
				Serial:   "S2",
				Slug:     "bob-slug",
			}
			saveErr := tbl.SaveOrFail(ctx, candidate2, opts...)
			var pf *orm.PersistenceFailedError
			if !errors.As(saveErr, &pf) || pf.StatusCode() != http.StatusUnprocessableEntity || !pf.HasRule("email", "_isUnique") {
				t.Fatalf("SaveOrFail err = %v (pf=%+v), want 422 PersistenceFailedError on email._isUnique", saveErr, pf)
			}
			// Only the 2 rival rows exist; neither failed candidate row was persisted.
			if count, err := rival.Find().Count(ctx); err != nil || count != 2 {
				t.Fatalf("rows after failed candidate saves = %d, err = %v; want 2 rival rows", count, err)
			}
		})

		// 2. Deterministic race where rival committed BEFORE write (outside Save's tx),
		// exercising the post-rollback live checkRules path (!conn.InTransaction(ctx)).
		t.Run("post_rollback_live_recheck_selects_exact_field", func(t *testing.T) {
			tbl := newUniqueRaceTable(connName)
			insertedRival := false
			tbl.OnBeforeSave(func(_ context.Context, _ *event.Event, u *uniqueRaceAccount, _ bool) error {
				if insertedRival {
					return nil
				}
				insertedRival = true
				_, err := conn.Execute(context.Background(),
					`INSERT INTO race_accounts (email, username, team_id, serial, slug) VALUES (?, ?, ?, ?, ?)`,
					"other@example.com", u.Username, 77, "RIVAL", "rival-slug",
				)
				return err
			})

			u := &uniqueRaceAccount{
				Email:    "unique-ann@example.com",
				Username: "taken-handle",
				TeamID:   2,
				Serial:   "A1",
				Slug:     "unique-ann",
			}
			var opts []orm.SaveOption
			if kind == "sqlite" {
				// SQLite locks the single writer on BEGIN, so a synchronous
				// out-of-band connection write inside OnBeforeSave requires
				// Atomic(false); on MySQL and PostgreSQL MVCC allows the rival
				// connection to commit while Save's own transaction is open.
				opts = append(opts, orm.Atomic(false))
			}
			saved, err := tbl.Save(ctx, u, opts...)
			if err != nil || saved {
				t.Fatalf("Save = (%v, %v), want (false, nil)", saved, err)
			}
			want := validation.Errors{
				"username": {{Rule: "_isUnique", Message: "username is taken"}},
			}
			if !reflect.DeepEqual(u.Errors(), want) {
				t.Fatalf("u.Errors() = %#v, want %#v", u.Errors(), want)
			}
		})

		// 3. Inside an explicit caller transaction (conn.InTransaction(ctx) == true):
		// maps composite (team_id, serial) conflict without hitting Postgres 25P02,
		// and rolls back the outer transaction cleanly.
		t.Run("inside_outer_caller_transaction_composite_unique", func(t *testing.T) {
			tbl := newUniqueRaceTable(connName)
			rival := orm.NewTable[uniqueRaceAccount](orm.TableConfig{
				Alias:      "RaceAccounts",
				Table:      "race_accounts",
				Connection: connName,
			})
			tbl.OnBeforeSave(func(txCtx context.Context, _ *event.Event, u *uniqueRaceAccount, _ bool) error {
				return rival.SaveOrFail(txCtx, &uniqueRaceAccount{
					Email:    "distinct-rival@example.com",
					Username: "distinct-rival",
					TeamID:   u.TeamID,
					Serial:   u.Serial,
					Slug:     "distinct-rival-slug",
				})
			})

			var candidate *uniqueRaceAccount
			txErr := tbl.Transactional(ctx, func(txCtx context.Context) error {
				candidate = &uniqueRaceAccount{
					Email:    "tx-user@example.com",
					Username: "tx-user",
					TeamID:   42,
					Serial:   "DUP-SERIAL",
					Slug:     "tx-user-slug",
				}
				return tbl.SaveOrFail(txCtx, candidate)
			})
			var pf *orm.PersistenceFailedError
			if !errors.As(txErr, &pf) || pf.StatusCode() != http.StatusUnprocessableEntity || !pf.HasRule("team_id", "_isUnique") {
				t.Fatalf("outer tx SaveOrFail err = %v, want 422 PersistenceFailedError on team_id._isUnique", txErr)
			}
			want := validation.Errors{
				"team_id": {{Rule: "_isUnique", Message: "serial already exists in team"}},
			}
			if !reflect.DeepEqual(candidate.Errors(), want) {
				t.Fatalf("candidate.Errors() = %#v, want %#v", candidate.Errors(), want)
			}
		})

		// 4. Unruled SQL unique column (slug) and CheckRules(false) propagate DB error.
		t.Run("unruled_column_and_check_rules_false_keep_db_error", func(t *testing.T) {
			seed := orm.NewTable[uniqueRaceAccount](orm.TableConfig{
				Alias:      "RaceAccounts",
				Table:      "race_accounts",
				Connection: connName,
			})
			if err := seed.SaveOrFail(ctx, &uniqueRaceAccount{
				Email:    "seed@example.com",
				Username: "seed-user",
				TeamID:   100,
				Serial:   "SEED-1",
				Slug:     "taken-slug",
			}); err != nil {
				t.Fatal(err)
			}

			tbl := newUniqueRaceTable(connName)
			unruled := &uniqueRaceAccount{
				Email:    "fresh@example.com",
				Username: "fresh-user",
				TeamID:   100,
				Serial:   "FRESH-1",
				Slug:     "taken-slug",
			}
			saved, err := tbl.Save(ctx, unruled)
			if saved || !database.IsUniqueViolation(err) {
				t.Fatalf("unruled slug conflict = (%v, %v), want database.IsUniqueViolation", saved, err)
			}
			if unruled.HasErrors() {
				t.Fatalf("unruled slug conflict must not attach false errors to ruled fields: %#v", unruled.Errors())
			}

			skipRules := &uniqueRaceAccount{
				Email:    "seed@example.com",
				Username: "another-user",
				TeamID:   100,
				Serial:   "ANOTHER-1",
				Slug:     "another-slug",
			}
			saved, err = tbl.Save(ctx, skipRules, orm.CheckRules(false))
			if saved || !database.IsUniqueViolation(err) {
				t.Fatalf("CheckRules(false) = (%v, %v), want database.IsUniqueViolation", saved, err)
			}
		})

		// 5. Concurrent goroutine race: exactly 1 succeeds and N-1 fail with 422 PersistenceFailedError.
		t.Run("concurrent_goroutines_save_or_fail", func(t *testing.T) {
			tbl := newUniqueRaceTable(connName)
			const workers = 6
			errs := make([]error, workers)
			var wg sync.WaitGroup
			for i := range workers {
				wg.Go(func() {
					u := &uniqueRaceAccount{
						Email:    "concurrent@example.com",
						Username: fmt.Sprintf("conc-user-%d", i),
						TeamID:   500,
						Serial:   fmt.Sprintf("CONC-%d", i),
						Slug:     fmt.Sprintf("conc-slug-%d", i),
					}
					errs[i] = tbl.SaveOrFail(ctx, u)
				})
			}
			wg.Wait()

			statuses := make([]int, 0, workers)
			for _, e := range errs {
				if e == nil {
					statuses = append(statuses, http.StatusCreated)
					continue
				}
				var pf *orm.PersistenceFailedError
				if !errors.As(e, &pf) || pf.StatusCode() != http.StatusUnprocessableEntity || !pf.HasRule("email", "_isUnique") {
					t.Fatalf("unexpected concurrent error: %T %v", e, e)
				}
				statuses = append(statuses, pf.StatusCode())
			}
			slices.Sort(statuses)
			want := []int{201, 422, 422, 422, 422, 422}
			if !slices.Equal(statuses, want) {
				t.Fatalf("concurrent statuses = %v, want %v", statuses, want)
			}
		})

		// 6. M1 regression: unruled expression unique index (SQLite/Postgres LOWER(slug))
		// and uncached post-Schema unique index (uq_username when only IsUnique(["name"])
		// or IsUnique(["email"]) exists) must NOT misattribute to an unrelated _isUnique
		// rule or swallow the database error, either outside or inside a transaction.
		t.Run("unruled_expression_or_uncached_unique_index_never_misattributes", func(t *testing.T) {
			if _, err := conn.Execute(ctx, `CREATE TABLE expr_unique_posts (
				id `+map[string]string{
				"sqlite":   "INTEGER PRIMARY KEY AUTOINCREMENT",
				"mysql":    "INTEGER AUTO_INCREMENT PRIMARY KEY",
				"postgres": "SERIAL PRIMARY KEY",
			}[kind]+`,
				email VARCHAR(190) NOT NULL,
				name VARCHAR(80) NOT NULL,
				username VARCHAR(80) NOT NULL,
				slug VARCHAR(80) NOT NULL
			)`); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Execute(ctx, `CREATE UNIQUE INDEX idx_expr_posts_email ON expr_unique_posts (email)`); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Execute(ctx, `CREATE UNIQUE INDEX idx_expr_posts_name ON expr_unique_posts (name)`); err != nil {
				t.Fatal(err)
			}
			if kind != "mysql" {
				if _, err := conn.Execute(ctx, `CREATE UNIQUE INDEX idx_expr_posts_slug_ci ON expr_unique_posts (LOWER(slug))`); err != nil {
					t.Fatal(err)
				}
			}

			type exprPost struct {
				orm.Entity
				ID       int    `orm:"id"`
				Email    string `orm:"email"`
				Name     string `orm:"name"`
				Username string `orm:"username"`
				Slug     string `orm:"slug"`
			}
			posts := orm.NewTable[exprPost](orm.TableConfig{
				Alias:      "ExprUniquePosts",
				Table:      "expr_unique_posts",
				Connection: connName,
			})
			posts.OnBuildRules(func(_ context.Context, _ *event.Event, rules *orm.RulesChecker[exprPost]) error {
				rules.
					Add(rules.IsUnique([]string{"email"}, "email in use")).
					Add(rules.IsUnique([]string{"name"}, "name in use"))
				return nil
			})

			// Prime cached TableSchema BEFORE adding uq_username so uq_username
			// is absent from cached schema (testing substring "name" inside "uq_username"
			// and single-dirty-rule guessing).
			if err := posts.SaveOrFail(ctx, &exprPost{
				Email:    "first@example.com",
				Name:     "First",
				Username: "taken_user",
				Slug:     "Hello-World",
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Execute(ctx, `CREATE UNIQUE INDEX uq_username ON expr_unique_posts (username)`); err != nil {
				t.Fatal(err)
			}

			// 6a. Uncached uq_username violation (outside and inside outer transaction)
			// must NOT match IsUnique(["name"]) via substring or single-dirty-rule fallback.
			dupUser := &exprPost{
				Email:    "second@example.com",
				Name:     "Second",
				Username: "taken_user",
				Slug:     "second-post",
			}
			saved, err := posts.Save(ctx, dupUser)
			if saved || !database.IsUniqueViolation(err) || dupUser.HasErrors() {
				t.Fatalf("outside-tx uq_username = (%v, %v), errors=%#v; want raw IsUniqueViolation and no entity errors", saved, err, dupUser.Errors())
			}

			var txDupUser *exprPost
			txErr := posts.Transactional(ctx, func(txCtx context.Context) error {
				txDupUser = &exprPost{
					Email:    "third@example.com",
					Name:     "Third",
					Username: "taken_user",
					Slug:     "third-post",
				}
				_, sErr := posts.Save(txCtx, txDupUser)
				return sErr
			})
			if !database.IsUniqueViolation(txErr) || txDupUser.HasErrors() {
				t.Fatalf("in-tx uq_username = %v, errors=%#v; want raw IsUniqueViolation and no entity errors", txErr, txDupUser.Errors())
			}

			// 6b. Expression unique index LOWER(slug) violation (where SQLite reports
			// only index name 'idx_expr_posts_slug_ci' with 0 schema columns) must
			// return the raw DB error rather than blaming email or name.
			if kind != "mysql" {
				onlyEmailRule := orm.NewTable[exprPost](orm.TableConfig{
					Alias:      "ExprUniquePosts",
					Table:      "expr_unique_posts",
					Connection: connName,
				})
				onlyEmailRule.OnBuildRules(func(_ context.Context, _ *event.Event, rules *orm.RulesChecker[exprPost]) error {
					rules.Add(rules.IsUnique([]string{"email"}, "email in use"))
					return nil
				})
				dupSlug := &exprPost{
					Email:    "fourth@example.com",
					Name:     "Fourth",
					Username: "fourth_user",
					Slug:     "hello-world",
				}
				saved, err := onlyEmailRule.Save(ctx, dupSlug)
				if saved || !database.IsUniqueViolation(err) || dupSlug.HasErrors() {
					t.Fatalf("outside-tx LOWER(slug) = (%v, %v), errors=%#v; want raw IsUniqueViolation and no email error", saved, err, dupSlug.Errors())
				}
				var txDupSlug *exprPost
				txErr := onlyEmailRule.Transactional(ctx, func(txCtx context.Context) error {
					txDupSlug = &exprPost{
						Email:    "fifth@example.com",
						Name:     "Fifth",
						Username: "fifth_user",
						Slug:     "HELLO-WORLD",
					}
					_, sErr := onlyEmailRule.Save(txCtx, txDupSlug)
					return sErr
				})
				if !database.IsUniqueViolation(txErr) || txDupSlug.HasErrors() {
					t.Fatalf("in-tx LOWER(slug) = %v, errors=%#v; want raw IsUniqueViolation and no email error", txErr, txDupSlug.Errors())
				}
			}
		})

		// 7. L1 regression: Atomic(false) inside an outer caller transaction must
		// NOT swallow the unique violation as (false, nil), so the caller sees the
		// database error immediately instead of continuing on an aborted transaction.
		t.Run("non_atomic_save_inside_outer_transaction_propagates_db_error", func(t *testing.T) {
			tbl := newUniqueRaceTable(connName)
			rival := orm.NewTable[uniqueRaceAccount](orm.TableConfig{
				Alias:      "RaceAccounts",
				Table:      "race_accounts",
				Connection: connName,
			})
			tbl.OnBeforeSave(func(txCtx context.Context, _ *event.Event, u *uniqueRaceAccount, _ bool) error {
				return rival.SaveOrFail(txCtx, &uniqueRaceAccount{
					Email:    u.Email,
					Username: "nonatomic-rival",
					TeamID:   888,
					Serial:   "NA-RIVAL",
					Slug:     "nonatomic-rival",
				})
			})
			var candidate *uniqueRaceAccount
			var gotSaved bool
			txErr := tbl.Transactional(ctx, func(txCtx context.Context) error {
				candidate = &uniqueRaceAccount{
					Email:    "nonatomic@example.com",
					Username: "nonatomic-user",
					TeamID:   888,
					Serial:   "NA-USER",
					Slug:     "nonatomic-user",
				}
				var sErr error
				gotSaved, sErr = tbl.Save(txCtx, candidate, orm.Atomic(false))
				if sErr != nil {
					return sErr
				}
				return errors.New("expected Save(..., Atomic(false)) in tx to return unique violation error")
			})
			if gotSaved || !database.IsUniqueViolation(txErr) || candidate.HasErrors() {
				t.Fatalf("outer tx = (saved=%v, err=%v), candidate.Errors() = %#v; want raw IsUniqueViolation and no mapped errors", gotSaved, txErr, candidate.Errors())
			}
		})
	})
}
