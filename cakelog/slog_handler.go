package cakelog

import (
	"context"
	"log/slog"
	"slices"
)

// SlogHandler returns a slog.Handler that routes slog records (including any
// "scope" attribute) through l's configured engines.
func (l *Log) SlogHandler() slog.Handler {
	return &slogAdapter{log: l}
}

// SlogHandler returns a slog.Handler that routes slog records through the
// shared application Log registry.
func SlogHandler() slog.Handler {
	return shared.SlogHandler()
}

type slogAdapter struct {
	log   *Log
	attrs []slog.Attr
	group string
}

func (a *slogAdapter) Enabled(_ context.Context, level slog.Level) bool {
	_, ok := levelNames[level]
	return ok
}

func (a *slogAdapter) Handle(ctx context.Context, r slog.Record) error {
	fields := make(map[string]any, len(a.attrs)+r.NumAttrs())
	collect := func(attr slog.Attr) {
		key := attr.Key
		if key == "" {
			return
		}
		if a.group != "" && key != "scope" {
			key = a.group + "." + key
		}
		fields[key] = attr.Value.Any()
	}
	for _, attr := range a.attrs {
		collect(attr)
	}
	r.Attrs(func(attr slog.Attr) bool {
		collect(attr)
		return true
	})
	_, err := a.log.Write(ctx, r.Level, r.Message, fields)
	return err
}

func (a *slogAdapter) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := &slogAdapter{
		log:   a.log,
		attrs: append(slices.Clone(a.attrs), attrs...),
		group: a.group,
	}
	return next
}

func (a *slogAdapter) WithGroup(name string) slog.Handler {
	if name == "" {
		return a
	}
	g := name
	if a.group != "" {
		g = a.group + "." + name
	}
	return &slogAdapter{
		log:   a.log,
		attrs: slices.Clone(a.attrs),
		group: g,
	}
}
