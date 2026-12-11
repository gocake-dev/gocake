package connectiontest

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
)

type reviewString string
type reviewBool bool
type reviewValuer struct{ calls *int }

func (v reviewValuer) Value() (driver.Value, error) {
	*v.calls++
	return fmt.Sprintf("value%d", *v.calls), nil
}

func TestReviewLoggingUnderlyingValues(t *testing.T) {
	value := "pointed"
	q := &database.LoggedQuery{Query: "SELECT ?, ?, ?, ?", Params: []database.LoggedParam{{Value: reviewString("named")}, {Value: reviewBool(true)}, {Value: &value}, {Value: sql.NullString{String: "nullable", Valid: true}}}}
	if got := q.String(); got != "SELECT 'named', TRUE, 'pointed', 'nullable'" {
		t.Fatalf("literals: %s", got)
	}
	q.Params = []database.LoggedParam{{Name: "0", Value: "named"}, {Value: 1}, {Value: 2}}
	encoded, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ Params map[string]any }
	if err := json.Unmarshal(encoded, &result); err != nil || len(result.Params) != 3 {
		t.Fatalf("mixed params: %s %v", encoded, err)
	}
}

func TestReviewValuerCheckedOnceAndLateAfterCommit(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	calls := 0
	stmt, err := c.Query(t.Context(), "SELECT ?", reviewValuer{calls: &calls})
	if err != nil {
		t.Fatal(err)
	}
	value, ok, err := stmt.FetchColumn(0)
	if err != nil || !ok || value != "value1" || calls != 1 {
		t.Fatalf("valuer evaluated again: %v %v %v calls=%d", value, ok, err, calls)
	}
	if err := stmt.Close(); err != nil {
		t.Fatal(err)
	}
	var committed context.Context
	if err := c.Transactional(t.Context(), func(ctx context.Context) error { committed = ctx; return nil }); err != nil {
		t.Fatal(err)
	}
	called := false
	err = c.AfterCommit(committed, func(context.Context) error { called = true; return nil })
	if !errors.Is(err, database.ErrAfterCommit) || called {
		t.Fatalf("late callback: %v, called=%v", err, called)
	}
}

func TestReviewFetchFailuresCloseCursorAndKeepQuery(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	failure := errors.New("decorator refused row")
	for _, mode := range []string{"assoc", "num", "column", "scan", "all"} {
		t.Run(mode, func(t *testing.T) {
			q := c.SelectQuery().SelectAs("n", "'bad'").UnionAll(c.SelectQuery().SelectAs("n", "'bad'"))
			if mode == "assoc" || mode == "all" {
				q.DecorateResults(func(map[string]any) (map[string]any, error) { return nil, failure }, false)
			} else if mode != "scan" {
				q.SetSelectTypeMap(database.NewTypeMap(map[string]string{"n": "datetime"}))
			}
			var err error
			if mode == "all" {
				_, err = q.All(t.Context())
			} else {
				stmt, executeErr := q.Execute(t.Context())
				if executeErr != nil {
					t.Fatal(executeErr)
				}
				defer func() { _ = stmt.Close() }()
				switch mode {
				case "assoc":
					_, err = stmt.FetchAssoc()
				case "num":
					_, err = stmt.FetchNum()
				case "column":
					_, _, err = stmt.FetchColumn(0)
				case "scan":
					if !stmt.Next() {
						t.Fatal("no row")
					}
					var n int
					err = stmt.Scan(&n)
				}
				if stmt.Next() {
					t.Fatal("failed cursor remained open")
				}
			}
			var qe *database.QueryError
			if !errors.As(err, &qe) || qe.Query == nil || !strings.Contains(qe.Query.Query, "SELECT") {
				t.Fatalf("lost query: %T %v", err, err)
			}
		})
	}
}

type reviewLogHandler struct{ safe string }

func (*reviewLogHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *reviewLogHandler) Handle(_ context.Context, r slog.Record) error {
	r.Attrs(func(a slog.Attr) bool {
		// Resolve before walking a structured value, as handlers should.
		value := a.Value.Resolve()
		h.safe += fmt.Sprint(value)
		if value.Kind() == slog.KindAny {
			raw := reflect.ValueOf(value.Any())
			if raw.Kind() == reflect.Pointer && raw.Elem().Kind() == reflect.Struct {
				h.safe += fmt.Sprintf("%#v", raw.Elem().Interface())
			} else {
				h.safe += fmt.Sprintf("%#v", value.Any())
			}
		}
		return true
	})
	return nil
}
func (h *reviewLogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *reviewLogHandler) WithGroup(string) slog.Handler      { return h }

func TestReviewLoggedQuerySlogRedaction(t *testing.T) {
	database.SetLoggedQueryRedactor(func(query string, params []database.LoggedParam) (string, []database.LoggedParam, error) {
		for i := range params {
			params[i].Value = "hidden"
		}
		return strings.ReplaceAll(query, "secret", "hidden"), params, nil
	})
	defer database.SetLoggedQueryRedactor(nil)
	handler := &reviewLogHandler{}
	q := &database.LoggedQuery{Query: "SELECT ?", Params: []database.LoggedParam{{Value: "secret"}}, Error: errors.New("refused secret")}
	slog.New(handler).Info("query", slog.Any("query", q))
	if strings.Contains(handler.safe, "secret") || !strings.Contains(handler.safe, "hidden") {
		t.Fatalf("slog leaked: %s", handler.safe)
	}
}

var _ slog.LogValuer = (*database.LoggedQuery)(nil)
