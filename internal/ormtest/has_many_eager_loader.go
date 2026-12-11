package ormtest

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
)

// MessageHandler is a slog handler keeping the messages of the records
// it handles: the query log's messages hold the interpolated SQL.
type MessageHandler struct {
	Mu       *sync.Mutex
	Messages *[]string
}

func (h MessageHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h MessageHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h MessageHandler) WithGroup(string) slog.Handler { return h }

func (h MessageHandler) Handle(_ context.Context, r slog.Record) error {
	h.Mu.Lock()
	defer h.Mu.Unlock()
	*h.Messages = append(*h.Messages, r.Message)
	return nil
}

// LogQueries logs the queries the named connection runs until the test
// ends and returns a function giving the logged SELECT queries that
// contain from (such as "FROM tales"; schema reflection is left out), with identifier quotes removed so that the
// lines read the same on every database.
func LogQueries(t *testing.T, name string) func(from string) []string {
	t.Helper()
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := c.(*database.Connection)
	var mu sync.Mutex
	var messages []string
	conn.SetLogger(slog.New(MessageHandler{Mu: &mu, Messages: &messages}))
	conn.EnableQueryLogging()
	t.Cleanup(func() {
		conn.DisableQueryLogging()
		conn.SetLogger(nil)
	})
	return func(from string) []string {
		mu.Lock()
		defer mu.Unlock()
		var lines []string
		for _, m := range messages {
			m = strings.NewReplacer(`"`, "", "`", "").Replace(m)
			if strings.Contains(m, " SELECT ") && strings.Contains(m, from) {
				lines = append(lines, m)
			}
		}
		return lines
	}
}
