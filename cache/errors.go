package cache

import "errors"

var (
	// ErrMissingConfig is returned by Pool for a name that is not configured,
	// CakePHP's InvalidArgumentException "The `name` cache configuration does
	// not exist."
	ErrMissingConfig = errors.New("cache configuration not found")

	// ErrInvalidArgument indicates an invalid key, offset, group, serializer,
	// fallback, or configuration value (CakePHP's Cache\Exception\InvalidArgumentException).
	ErrInvalidArgument = errors.New("cache invalid argument")

	// ErrCacheWrite indicates a cache engine failed to persist a value
	// (CakePHP's Cache\Exception\CacheWriteException).
	ErrCacheWrite = errors.New("cache write failed")

	// ErrUnknownEngine indicates a configured engine class name is not registered.
	ErrUnknownEngine = errors.New("cache engine not available")

	// ErrInvalidEngine indicates a configured engine value does not implement Engine.
	ErrInvalidEngine = errors.New("cache engine must implement Engine")

	// ErrInitFailed indicates a cache engine failed initialization.
	ErrInitFailed = errors.New("cache engine initialization failed")

	// ErrUnsupported indicates the engine does not support the requested operation,
	// such as atomic Increment or Decrement on FileEngine.
	ErrUnsupported = errors.New("cache operation not supported")

	// ErrBlockedType indicates a deserialized value's Go struct type is not
	// permitted by the engine's AllowedTypes policy.
	ErrBlockedType = errors.New("cache value type not allowed")
)
