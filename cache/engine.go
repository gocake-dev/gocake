package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DefaultDuration is the default TTL used by CakePHP cache engines when
// configured via options or config maps (1 hour).
const DefaultDuration = time.Hour

// DefaultPrefix is the default key prefix used by CakePHP cache engines.
const DefaultPrefix = "cake_"

// Engine is a cache: the PSR-16 core methods CakePHP's engines implement, with
// a context and an error. Get reports whether key holds an unexpired value
// (PSR-16's default value is the caller's). A ttl that is not positive uses
// the engine's configured duration (no expiry for NewArrayEngine).
//
// Package ratelimit's Cache and core's ConfigCache are subsets of this
// interface, so every Engine serves them.
type Engine interface {
	Get(ctx context.Context, key string) (value any, ok bool, err error)
	Set(ctx context.Context, key string, value any, ttl time.Duration) error
	Delete(ctx context.Context, key string) error
}

// FullEngine extends Engine with the remaining PSR-16 and CakePHP
// CacheEngineInterface operations. All built-in engines (ArrayEngine,
// NullEngine, FileEngine, RedisEngine, MemcachedEngine) implement FullEngine.
type FullEngine interface {
	Engine
	Has(ctx context.Context, key string) (bool, error)
	GetDefault(ctx context.Context, key string, defaultVal any) (any, error)
	GetMultiple(ctx context.Context, keys []string, defaultVal any) (map[string]any, error)
	SetMultiple(ctx context.Context, values map[string]any, ttl time.Duration) error
	DeleteKey(ctx context.Context, key string) (bool, error)
	DeleteMultiple(ctx context.Context, keys []string) (bool, error)
	Add(ctx context.Context, key string, value any) (bool, error)
	Increment(ctx context.Context, key string, offset int64) (int64, error)
	Decrement(ctx context.Context, key string, offset int64) (int64, error)
	Clear(ctx context.Context) error
	ClearGroup(ctx context.Context, group string) error
	Groups() []string
	Config() map[string]any
}

// Initializer is implemented by engines that accept CakePHP-style map
// configuration after construction.
type Initializer interface {
	Init(config map[string]any) error
}

// fallbackCloner is implemented by built-in engines so Pool can clone a
// fallback pool with overridden prefix and groups without mutating the
// fallback pool itself.
type fallbackCloner interface {
	cloneForFallback(prefix string, hasPrefix bool, groups []string) (Engine, error)
}

var (
	whitespaceRe  = regexp.MustCompile(`\s+`)
	isoDurationRe = regexp.MustCompile(`^P(?:(\d+)Y)?(?:(\d+)M)?(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)
	relDurationRe = regexp.MustCompile(`^([+-]?\s*\d+)\s*(seconds?|secs?|s|minutes?|mins?|m|hours?|hrs?|h|days?|d|weeks?|wks?|w|months?|years?|yrs?|y)$`)
)

// ValidateKey checks that key is a non-empty string, matching CakePHP's
// CacheEngine::ensureValidKey.
func ValidateKey(key string) error {
	if key == "" {
		return fmt.Errorf("%w: a cache key must be a non-empty string", ErrInvalidArgument)
	}
	return nil
}

// sanitizeKeyWhitespace replaces whitespace runs with underscores, matching
// CakePHP's CacheEngine::_key.
func sanitizeKeyWhitespace(key string) string {
	return whitespaceRe.ReplaceAllString(key, "_")
}

// hashGroupTokens hashes joined group tokens to a 32-char hex digest (128 bits
// of SHA-256), matching CakePHP's 128-bit group key prefix without non-stdlib
// hash dependencies.
func hashGroupTokens(tokens []string) string {
	if len(tokens) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.Join(tokens, "_")))
	return hex.EncodeToString(sum[:16])
}

// rawURLEncode encodes s according to RFC 3986 (matching PHP rawurlencode):
// only ASCII alphanumerics and '-', '_', '.', '~' pass through unescaped.
func rawURLEncode(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s))
	for i := range len(s) {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0F])
		}
	}
	return b.String()
}

// ParseDuration converts CakePHP TTL expressions to a time.Duration.
// Supported inputs: nil (returns defaultDuration), time.Duration, integer
// seconds (int, int64, float64), numeric strings ("3600"), Go durations ("5s"),
// ISO 8601 intervals ("PT1S", "P1D"), and relative strings ("+1 second",
// "+29 days", "1 week").
func ParseDuration(v any, defaultDuration time.Duration) (time.Duration, error) {
	if v == nil {
		return defaultDuration, nil
	}
	switch x := v.(type) {
	case time.Duration:
		return x, nil
	case int:
		return time.Duration(x) * time.Second, nil
	case int64:
		return time.Duration(x) * time.Second, nil
	case int32:
		return time.Duration(x) * time.Second, nil
	case uint:
		if uint64(x) > math.MaxInt64/uint64(time.Second) {
			return 0, fmt.Errorf("%w: duration overflow %d", ErrInvalidArgument, x)
		}
		return time.Duration(x) * time.Second, nil
	case float64:
		return time.Duration(x * float64(time.Second)), nil
	case string:
		return parseDurationString(strings.TrimSpace(x), defaultDuration)
	default:
		return 0, fmt.Errorf("%w: unsupported duration type %T", ErrInvalidArgument, v)
	}
}

func parseDurationString(s string, defaultDuration time.Duration) (time.Duration, error) {
	if s == "" {
		return defaultDuration, nil
	}
	if secs, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.Duration(secs) * time.Second, nil
	}
	if secs, err := strconv.ParseFloat(s, 64); err == nil {
		return time.Duration(secs * float64(time.Second)), nil
	}
	if d, err := time.ParseDuration(s); err == nil {
		return d, nil
	}
	if m := isoDurationRe.FindStringSubmatch(strings.ToUpper(s)); m != nil && s != "P" && s != "PT" {
		parsePart := func(p string) int64 {
			if p == "" {
				return 0
			}
			n, _ := strconv.ParseInt(p, 10, 64)
			return n
		}
		totalSecs := parsePart(m[1])*365*86400 +
			parsePart(m[2])*30*86400 +
			parsePart(m[3])*7*86400 +
			parsePart(m[4])*86400 +
			parsePart(m[5])*3600 +
			parsePart(m[6])*60 +
			parsePart(m[7])
		return time.Duration(totalSecs) * time.Second, nil
	}
	lower := strings.ToLower(s)
	if m := relDurationRe.FindStringSubmatch(lower); m != nil {
		numStr := strings.ReplaceAll(m[1], " ", "")
		n, err := strconv.ParseInt(numStr, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("%w: invalid duration %q", ErrInvalidArgument, s)
		}
		var unit time.Duration
		switch {
		case strings.HasPrefix(m[2], "s"):
			unit = time.Second
		case strings.HasPrefix(m[2], "mi") || m[2] == "m":
			unit = time.Minute
		case strings.HasPrefix(m[2], "h"):
			unit = time.Hour
		case strings.HasPrefix(m[2], "d"):
			unit = 24 * time.Hour
		case strings.HasPrefix(m[2], "w"):
			unit = 7 * 24 * time.Hour
		case strings.HasPrefix(m[2], "mo"):
			unit = 30 * 24 * time.Hour
		case strings.HasPrefix(m[2], "y"):
			unit = 365 * 24 * time.Hour
		default:
			return 0, fmt.Errorf("%w: invalid duration %q", ErrInvalidArgument, s)
		}
		return time.Duration(n) * unit, nil
	}
	return 0, fmt.Errorf("%w: invalid duration %q", ErrInvalidArgument, s)
}

// resolveDuration computes the effective TTL for a Set call: a positive ttl
// overrides defaultDuration; zero or negative ttl uses defaultDuration.
func resolveDuration(ttl, defaultDuration time.Duration) time.Duration {
	if ttl > 0 {
		return ttl
	}
	return defaultDuration
}

// parseGroups extracts and sorts group names from a config value ([]string or []any).
func parseGroups(v any) []string {
	if v == nil {
		return nil
	}
	var out []string
	switch g := v.(type) {
	case []string:
		out = append(out, g...)
	case []any:
		for _, item := range g {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	case string:
		if g != "" {
			out = append(out, g)
		}
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// parseBool extracts a bool from config values (bool, int, string).
func parseBool(v any, def bool) bool {
	if v == nil {
		return def
	}
	switch x := v.(type) {
	case bool:
		return x
	case int:
		return x != 0
	case int64:
		return x != 0
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off", "":
			return false
		}
	}
	return def
}

// parseInt extracts an int from config values (int, int64, float64, string).
func parseInt(v any, def int) (int, error) {
	if v == nil {
		return def, nil
	}
	switch x := v.(type) {
	case int:
		return x, nil
	case int64:
		return int(x), nil
	case float64:
		return int(x), nil
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return def, nil
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return 0, fmt.Errorf("%w: invalid integer %q", ErrInvalidArgument, s)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("%w: invalid integer type %T", ErrInvalidArgument, v)
	}
}

// parseFloat extracts a float64 from config values.
func parseFloat(v any, def float64) (float64, error) {
	if v == nil {
		return def, nil
	}
	switch x := v.(type) {
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case int:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return def, nil
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, fmt.Errorf("%w: invalid float %q", ErrInvalidArgument, s)
		}
		return f, nil
	default:
		return 0, fmt.Errorf("%w: invalid float type %T", ErrInvalidArgument, v)
	}
}

// parseStringList converts string, []string, or []any into []string.
func parseStringList(v any) []string {
	if v == nil {
		return nil
	}
	switch x := v.(type) {
	case string:
		if x == "" {
			return nil
		}
		return []string{x}
	case []string:
		return slices.Clone(x)
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// durationSeconds converts a time.Duration to whole seconds (as CakePHP reports
// durations in Config()).
func durationSeconds(d time.Duration) int {
	return int(d / time.Second)
}
