package database

import (
	"fmt"

	"github.com/gocake-dev/gocake/cache"
)

// DefaultMetadataCache is the cache configuration a connection keeps table
// metadata in when its "cacheMetadata" setting is true, CakePHP's
// `_cake_model_`.
const DefaultMetadataCache = "_cake_model_"

// metadataCacheConfig reads the "cacheMetadata" setting: true names
// DefaultMetadataCache, a string names a cache configuration, anything
// else ("" or false) disables the cache.
func metadataCacheConfig(v any) string {
	switch v := v.(type) {
	case bool:
		if v {
			return DefaultMetadataCache
		}
	case string:
		return v
	}
	return ""
}

// CacheMetadata sets the cache configuration that schema collections of
// this connection keep described tables in (Connection::cacheMetadata):
// "" disables the metadata cache, DefaultMetadataCache is CakePHP's true.
// An explicit named configuration (other than DefaultMetadataCache) forgets
// a cacher given with SetCacher, as CakePHP's string argument does. Collections built before
// the call keep their cache; build a new one with schema.CollectionFor.
func (c *Connection) CacheMetadata(config string) {
	c.metaMu.Lock()
	defer c.metaMu.Unlock()
	if config != "" && config != DefaultMetadataCache {
		c.cacher = nil
	}
	c.metaCache = config
}

// MetadataCache returns the cache configuration table metadata is kept
// in, "" when the metadata cache is disabled. It starts as the
// "cacheMetadata" setting.
func (c *Connection) MetadataCache() string {
	c.metaMu.Lock()
	defer c.metaMu.Unlock()
	return c.metaCache
}

// MetadataCacheKeyPrefix is the prefix of the connection's metadata cache
// keys: the "cacheKeyPrefix" setting, or the connection's name.
func (c *Connection) MetadataCacheKeyPrefix() string {
	if p, _ := c.config["cacheKeyPrefix"].(string); p != "" {
		return p
	}
	return c.ConfigName()
}

// SetCacher sets the cache engine table metadata is kept in
// (Connection::setCacher), over the configuration CacheMetadata names.
func (c *Connection) SetCacher(engine cache.Engine) {
	c.metaMu.Lock()
	defer c.metaMu.Unlock()
	c.cacher = engine
}

// Cacher returns the cache engine table metadata is kept in
// (Connection::getCacher): the one SetCacher set, or else the cache
// configuration MetadataCache names (DefaultMetadataCache when the cache
// is disabled), looked up once with cache.Pool. A configuration that does
// not exist is an error wrapping cache.ErrMissingConfig.
func (c *Connection) Cacher() (cache.Engine, error) {
	c.metaMu.Lock()
	defer c.metaMu.Unlock()
	if c.cacher != nil {
		return c.cacher, nil
	}
	name := c.metaCache
	if name == "" {
		name = DefaultMetadataCache
	}
	engine, err := cache.Pool(name)
	if err != nil {
		return nil, fmt.Errorf("database: connection `%s` metadata cache: %w", c.ConfigName(), err)
	}
	c.cacher = engine
	return engine, nil
}
