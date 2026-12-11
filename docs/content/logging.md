---
title: "Logging"
linkTitle: "Logging"
group: "Digging Deeper"
weight: 25
description: "The cakelog package: PSR-3 levels on log/slog, rotating FileLog, ConsoleLog, ArrayLog, SyslogLog, scopes, placeholders, and native slog.Handler engines."
---

The package `github.com/gocake-dev/gocake/cakelog` ports CakePHP's
`Cake\Log` on top of Go's `log/slog`. Any `slog.Handler` satisfies
`cakelog.Engine` directly, so standard and third-party handlers plug in
beside gocake's rotating file, console, array and syslog engines.

| CakePHP | gocake |
|---|---|
| `Log::setConfig($name, $cfg)` | `cakelog.SetConfig(name, cfg)` or `(*cakelog.Log).SetConfig` |
| `Log::write('info', $msg, $ctx)` | `cakelog.Write(ctx, cakelog.LevelInfo, msg, fields)` |
| `Log::error($msg)` ... `Log::debug($msg)` | `cakelog.Error(ctx, msg)` ... `cakelog.Debug(ctx, msg)` |
| `FileLog`, `ConsoleLog`, `ArrayLog`, `SyslogLog` | `NewFileLog`, `NewConsoleLog`, `NewArrayLog`, `NewSyslogLog` |
| `DefaultFormatter`, `JsonFormatter` | `cakelog.DefaultFormatter`, `cakelog.JsonFormatter` |
| `LogTrait` | embed `cakelog.LogTrait` |

## Configuring engines and scopes

A `cakelog.Log` (or the package-level facade) holds named engines with
level and scope filters. A bare `slog.Handler` can be registered directly:

```go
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
```

## Scoped writes and placeholders

`Write` and the eight severity helpers (`Emergency`, `Alert`, `Critical`,
`Error`, `Warning`, `Notice`, `Info`, `Debug`) interpolate `{key}`
placeholders from the fields map once before dispatching to matching
engines:

```go
// LogOrder writes a scoped message with placeholder interpolation.
func LogOrder(ctx context.Context, l *cakelog.Log, id string) (bool, error) {
	return l.Info(ctx, "order {id} placed", map[string]any{"id": id, "scope": "orders"})
}
```

Use `cakelog.Scope("orders", "billing")` to build a scope map, or set
`UnscopedOnly: true` on `Config` to match only unscoped messages.
