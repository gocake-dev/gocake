// Package logging is the sample for the logging documentation page:
// configuring engines, scoped writes, file rotation, and native slog handlers.
package logging

import (
	"context"
	"io"
	"log/slog"

	"github.com/gocake-dev/gocake/cakelog"
)

// ConfigureLogging wires an application Log registry with a rotating file
// engine for errors, a JSON console stream for structured events, and a
// native slog.Handler passed directly as an engine.
func ConfigureLogging(dir string, consoleOut, slogOut io.Writer) (*cakelog.Log, error) {
	l := &cakelog.Log{}
	rotate := 5
	files, err := cakelog.NewFileLog(cakelog.FileOptions{
		Path:   dir,
		Size:   10 << 20,
		Rotate: &rotate,
	})
	if err != nil {
		return nil, err
	}
	if err := l.SetConfig("errors", cakelog.Config{
		Engine: files,
		Levels: []slog.Level{cakelog.LevelWarning, cakelog.LevelError, cakelog.LevelCritical},
	}); err != nil {
		return nil, err
	}
	if err := l.SetConfig("orders", cakelog.Config{
		Engine: cakelog.NewConsoleLog(consoleOut, cakelog.JsonFormatter{}),
		Scopes: []string{"orders"},
	}); err != nil {
		return nil, err
	}
	native := slog.NewTextHandler(slogOut, &slog.HandlerOptions{Level: slog.LevelInfo})
	if err := l.SetConfig("native", native); err != nil {
		return nil, err
	}
	return l, nil
}

// LogOrder writes a scoped message with placeholder interpolation.
func LogOrder(ctx context.Context, l *cakelog.Log, id string) (bool, error) {
	return l.Info(ctx, "order {id} placed", map[string]any{"id": id, "scope": "orders"})
}
