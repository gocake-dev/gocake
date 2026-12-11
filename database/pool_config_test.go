package database_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
)

func TestDriverPoolConfigParsing(t *testing.T) {
	for _, driverName := range []string{"Mysql", "Postgres", "Sqlite"} {
		t.Run(driverName+" map config", func(t *testing.T) {
			cfg := map[string]any{
				"max_open_conns":     25,
				"max_idle_conns":     5,
				"conn_max_lifetime":  10 * time.Minute,
				"conn_max_idle_time": "2m30s",
			}
			if driverName == "Sqlite" {
				cfg["database"] = filepath.Join(t.TempDir(), "pool.sqlite")
			}
			d, err := database.NewDriver(driverName, cfg)
			if err != nil {
				t.Fatalf("NewDriver(%s): %v", driverName, err)
			}
			got := d.Config()
			if got.MaxOpenConns != 25 || d.MaxOpenConns() != 25 {
				t.Errorf("MaxOpenConns = %d (driver %d), want 25", got.MaxOpenConns, d.MaxOpenConns())
			}
			if got.MaxIdleConns == nil || *got.MaxIdleConns != 5 {
				t.Errorf("MaxIdleConns = %v, want 5", got.MaxIdleConns)
			}
			if got.ConnMaxLifetime != 10*time.Minute {
				t.Errorf("ConnMaxLifetime = %v, want 10m", got.ConnMaxLifetime)
			}
			if got.ConnMaxIdleTime != 150*time.Second {
				t.Errorf("ConnMaxIdleTime = %v, want 2m30s", got.ConnMaxIdleTime)
			}
		})
	}

	t.Run("DSN query params and camelCase aliases", func(t *testing.T) {
		cfg, err := datasource.ParseDSN("postgres://user:pass@localhost:5432/app?max_open_conns=12&max_idle_conns=0&conn_max_lifetime=30m&conn_max_idle_time=5m")
		if err != nil {
			t.Fatal(err)
		}
		d, err := database.NewDriver("Postgres", cfg)
		if err != nil {
			t.Fatal(err)
		}
		got := d.Config()
		if got.MaxOpenConns != 12 || got.MaxIdleConns == nil || *got.MaxIdleConns != 0 ||
			got.ConnMaxLifetime != 30*time.Minute || got.ConnMaxIdleTime != 5*time.Minute {
			t.Fatalf("unexpected DSN pool config: %+v", got)
		}

		d2, err := database.NewDriver("Mysql", map[string]any{
			"maxOpenConns":    8,
			"maxIdleConns":    2,
			"connMaxLifetime": "1h",
			"connMaxIdleTime": "0",
		})
		if err != nil {
			t.Fatal(err)
		}
		got2 := d2.Config()
		if got2.MaxOpenConns != 8 || got2.MaxIdleConns == nil || *got2.MaxIdleConns != 2 ||
			got2.ConnMaxLifetime != time.Hour || got2.ConnMaxIdleTime != 0 {
			t.Fatalf("unexpected camelCase pool config: %+v", got2)
		}
	})

	t.Run("private in-memory SQLite keeps MaxOpenConns=1", func(t *testing.T) {
		d, err := database.NewDriver("Sqlite", map[string]any{
			"database":       ":memory:",
			"max_open_conns": 10,
		})
		if err != nil {
			t.Fatal(err)
		}
		if d.MaxOpenConns() != 1 {
			t.Errorf("private :memory: SQLite MaxOpenConns = %d, want 1", d.MaxOpenConns())
		}
	})

	t.Run("invalid pool settings return ErrInvalidConfig", func(t *testing.T) {
		badConfigs := []map[string]any{
			{"max_open_conns": -1},
			{"max_open_conns": "abc"},
			{"max_open_conns": true},
			{"max_idle_conns": -2},
			{"max_idle_conns": "nope"},
			{"conn_max_lifetime": -time.Second},
			{"conn_max_lifetime": "not-a-duration"},
			{"conn_max_lifetime": 42},
			{"conn_max_idle_time": -time.Millisecond},
			{"conn_max_idle_time": "-5s"},
		}
		for _, bc := range badConfigs {
			if _, err := database.NewDriver("Mysql", bc); !errors.Is(err, database.ErrInvalidConfig) {
				t.Errorf("NewDriver(Mysql, %v): err = %v, want ErrInvalidConfig", bc, err)
			}
		}
	})
}

func TestConnectionPoolSettingsApplied(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		cfg, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		// For sqlite, use a file-backed database so MaxOpenConns is not capped at 1.
		if kind == "sqlite" {
			cfg["database"] = filepath.Join(t.TempDir(), "pool_applied.sqlite")
		}
		cfg["max_open_conns"] = 7
		cfg["max_idle_conns"] = 0
		cfg["conn_max_lifetime"] = 5 * time.Minute
		cfg["conn_max_idle_time"] = time.Minute

		c := customConnection(t, cfg)
		ctx := context.Background()
		if err := c.Connect(ctx); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		stats, err := database.PoolStats(c, database.RoleWrite)
		if err != nil {
			t.Fatalf("PoolStats: %v", err)
		}
		if stats.MaxOpenConnections != 7 {
			t.Errorf("%s MaxOpenConnections = %d, want 7", kind, stats.MaxOpenConnections)
		}
		if stats.MaxIdleClosed == 0 {
			t.Errorf("%s MaxIdleClosed = 0 with max_idle_conns=0 after Connect", kind)
		}
	})
}

func TestEmbeddedTimezoneData(t *testing.T) {
	for _, zone := range []string{"Europe/Paris", "America/New_York", "Asia/Tokyo"} {
		loc, err := database.ParseTimezone(zone)
		if err != nil {
			t.Fatalf("ParseTimezone(%q): %v", zone, err)
		}
		if loc.String() != zone {
			t.Errorf("ParseTimezone(%q) = %q", zone, loc.String())
		}
	}
}
