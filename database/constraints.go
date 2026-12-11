package database

import (
	"context"
	"errors"
	"fmt"
)

// DisableForeignKeys runs the driver's statement that stops foreign key
// checks (Connection::disableForeignKeys). The setting belongs to one
// server connection (PostgreSQL's to one transaction), and a Connection is
// a pool: call it through the context of a Session or Transactional, or
// use DisableConstraints, which does that and switches the checks on
// again.
func (c *Connection) DisableForeignKeys(ctx context.Context) error {
	_, err := c.Execute(ctx, c.driver.DisableForeignKeySQL())
	return err
}

// EnableForeignKeys runs the driver's statement that checks foreign keys
// again (Connection::enableForeignKeys). On PostgreSQL it checks the
// rows written while the checks were deferred and fails if one lacks its
// referenced row; MySQL and SQLite do not look back at those rows.
func (c *Connection) EnableForeignKeys(ctx context.Context) error {
	_, err := c.Execute(ctx, c.driver.EnableForeignKeySQL())
	return err
}

// DisableConstraints runs fn with foreign key checks off and switches them
// on again when fn returns or panics (Connection::disableConstraints), so
// rows that reference each other, or a child before its parent, can be
// written in any order: fixtures with circular keys need it.
//
// fn runs on one server connection (see Session). When the database cannot
// disable constraints outside a transaction
// (FeatureDisableConstraintWithoutTransaction is false: PostgreSQL), fn
// also runs in a transaction, as CakePHP's ConnectionHelper wraps it; there
// only DEFERRABLE constraints are deferred, and a row still lacking its
// referenced row when the checks come back fails the call and rolls the
// transaction back. Inside a transaction of the connection fn runs in that
// one; SQLite ignores the setting there, so its keys stay enforced.
//
// A server connection on which the checks cannot be switched on again is
// discarded rather than handed back to the pool without them.
func (c *Connection) DisableConstraints(ctx context.Context, fn func(ctx context.Context) error) error {
	return c.Session(ctx, func(ctx context.Context) error {
		if c.InTransaction(ctx) {
			return c.withoutForeignKeys(ctx, fn)
		}
		ok, err := c.Supports(ctx, FeatureDisableConstraintWithoutTransaction)
		if err != nil {
			return err
		}
		if ok {
			return c.withoutForeignKeys(ctx, fn)
		}
		return c.Transactional(ctx, func(ctx context.Context) error {
			return c.withoutForeignKeys(ctx, fn)
		})
	})
}

// withoutForeignKeys disables the checks on the connection ctx pins, runs
// fn and enables them again, even when ctx was cancelled or fn panicked.
func (c *Connection) withoutForeignKeys(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	if err := c.DisableForeignKeys(ctx); err != nil {
		return fmt.Errorf("disable foreign keys: %w", err)
	}
	defer func() {
		bg := context.WithoutCancel(ctx)
		eerr := c.EnableForeignKeys(bg)
		if eerr == nil {
			return
		}
		err = errors.Join(err, fmt.Errorf("enable foreign keys: %w", eerr))
		if c.InTransaction(ctx) {
			// A transaction's setting ends with it (PostgreSQL), and
			// the transaction is not this call's to break.
			return
		}
		if derr := c.DiscardSession(bg); derr != nil && !errors.Is(derr, ErrNoSession) {
			err = errors.Join(err, fmt.Errorf("discard the connection: %w", derr))
		}
	}()
	return fn(ctx)
}
