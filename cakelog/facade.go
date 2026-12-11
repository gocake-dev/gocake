package cakelog

import (
	"context"
	"log/slog"
)

var shared Log

// SetConfig calls [Log.SetConfig] on the shared application registry.
func SetConfig(name string, settings any) error { return shared.SetConfig(name, settings) }

// SetConfigs calls [Log.SetConfigs] on the shared application registry.
func SetConfigs(configs map[string]Config) error { return shared.SetConfigs(configs) }

// GetConfig calls [Log.GetConfig] on the shared application registry.
func GetConfig(name string) (Config, bool) { return shared.GetConfig(name) }

// GetEngine calls [Log.Engine] on the shared application registry.
func GetEngine(name string) (Engine, error) { return shared.Engine(name) }

// Configured calls [Log.Configured] on the shared application registry.
func Configured() []string { return shared.Configured() }

// Drop calls [Log.Drop] on the shared application registry.
func Drop(name string) bool { return shared.Drop(name) }

// Reset calls [Log.Reset] on the shared application registry.
func Reset() { shared.Reset() }

// Enable calls [Log.Enable] on the shared application registry.
func Enable(name string) error { return shared.Enable(name) }

// Disable calls [Log.Disable] on the shared application registry.
func Disable(name string) error { return shared.Disable(name) }

// Write calls [Log.Write] on the shared application registry.
func Write(ctx context.Context, level slog.Level, message any, fields ...map[string]any) (bool, error) {
	return shared.Write(ctx, level, message, fields...)
}

// Emergency calls [Log.Emergency] on the shared application registry.
func Emergency(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return shared.Emergency(ctx, message, fields...)
}

// Alert calls [Log.Alert] on the shared application registry.
func Alert(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return shared.Alert(ctx, message, fields...)
}

// Critical calls [Log.Critical] on the shared application registry.
func Critical(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return shared.Critical(ctx, message, fields...)
}

// Error calls [Log.Error] on the shared application registry.
func Error(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return shared.Error(ctx, message, fields...)
}

// Warning calls [Log.Warning] on the shared application registry.
func Warning(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return shared.Warning(ctx, message, fields...)
}

// Notice calls [Log.Notice] on the shared application registry.
func Notice(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return shared.Notice(ctx, message, fields...)
}

// Info calls [Log.Info] on the shared application registry.
func Info(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return shared.Info(ctx, message, fields...)
}

// Debug calls [Log.Debug] on the shared application registry.
func Debug(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return shared.Debug(ctx, message, fields...)
}
