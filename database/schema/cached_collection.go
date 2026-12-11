package schema

import (
	"context"
	"fmt"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/database"
)

// Describer lists and describes the tables of a connection: CakePHP's
// Schema\CollectionInterface, implemented by *Collection and
// *CachedCollection.
type Describer interface {
	// ListTables returns the names of the tables and views, sorted.
	ListTables(ctx context.Context) ([]string, error)
	// ListTablesWithoutViews returns the names of the tables, sorted.
	ListTablesWithoutViews(ctx context.Context) ([]string, error)
	// Describe returns the TableSchema of a table ("schema.table" allowed).
	Describe(ctx context.Context, table string) (*TableSchema, error)
}

var (
	_ Describer = (*Collection)(nil)
	_ Describer = (*CachedCollection)(nil)
)

// CachedCollection decorates a Describer and keeps the tables it
// describes in a cache engine, under "<prefix>_<table>": CakePHP's
// Schema\CachedCollection. Listing tables is never cached. The engine
// holds its own copy of each TableSchema and Describe returns a copy, so
// a caller changing what it got does not change the cache.
type CachedCollection struct {
	collection Describer
	prefix     string
	cacher     cache.Engine
}

// NewCachedCollection wraps collection; prefix is typically the
// connection's name (Connection.MetadataCacheKeyPrefix).
func NewCachedCollection(collection Describer, prefix string, cacher cache.Engine) *CachedCollection {
	return &CachedCollection{collection: collection, prefix: prefix, cacher: cacher}
}

// CollectionFor returns the schema collection of a connection
// (Connection::getSchemaCollection): a CachedCollection over the
// connection's Cacher when its metadata cache is enabled
// (Connection.MetadataCache), the plain Collection otherwise. A driver
// with no schema dialect is an error wrapping ErrSchema; an enabled cache
// whose configuration does not exist is an error wrapping
// cache.ErrMissingConfig.
func CollectionFor(conn *database.Connection) (Describer, error) {
	c, err := NewCollection(conn)
	if err != nil {
		return nil, err
	}
	if conn.MetadataCache() == "" {
		return c, nil
	}
	cacher, err := conn.Cacher()
	if err != nil {
		return nil, err
	}
	return NewCachedCollection(c, conn.MetadataCacheKeyPrefix(), cacher), nil
}

// ListTables returns the names of the tables and views, from the database.
func (c *CachedCollection) ListTables(ctx context.Context) ([]string, error) {
	return c.collection.ListTables(ctx)
}

// ListTablesWithoutViews returns the names of the tables, from the
// database.
func (c *CachedCollection) ListTablesWithoutViews(ctx context.Context) ([]string, error) {
	return c.collection.ListTablesWithoutViews(ctx)
}

// Describe returns the cached TableSchema of a table, or describes the
// table and caches it. A cached value that is not a *TableSchema
// (something else written under the key) is described again. Errors of
// the cache engine are returned.
func (c *CachedCollection) Describe(ctx context.Context, table string) (*TableSchema, error) {
	key := c.CacheKey(table)
	v, ok, err := c.cacher.Get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("schema: reading the cached description of `%s`: %w", table, err)
	}
	if cached, isSchema := v.(*TableSchema); ok && isSchema && cached != nil {
		return cached.Clone(), nil
	}
	return c.Refresh(ctx, table)
}

// Refresh describes a table from the database and replaces its cached
// description: CakePHP's describe with forceRefresh.
func (c *CachedCollection) Refresh(ctx context.Context, table string) (*TableSchema, error) {
	t, err := c.collection.Describe(ctx, table)
	if err != nil {
		return nil, err
	}
	if err := c.cacher.Set(ctx, c.CacheKey(table), t.Clone(), 0); err != nil {
		return nil, fmt.Errorf("schema: caching the description of `%s`: %w", table, err)
	}
	return t, nil
}

// CacheKey returns the cache key of a table's description.
func (c *CachedCollection) CacheKey(table string) string {
	return c.prefix + "_" + table
}

// Cacher returns the cache engine descriptions are kept in.
func (c *CachedCollection) Cacher() cache.Engine { return c.cacher }

// Cache builds and clears the metadata cache of a connection ahead of
// time, so that a deployment does not leave every request describing the
// tables at once: CakePHP's SchemaCache.
type Cache struct {
	schema *CachedCollection
}

// NewCache returns the metadata cache of conn. When the connection's
// metadata cache is disabled it is enabled with DefaultMetadataCache, as
// CakePHP's SchemaCache does. Errors are those of CollectionFor.
func NewCache(conn *database.Connection) (*Cache, error) {
	if conn.MetadataCache() == "" {
		conn.CacheMetadata(database.DefaultMetadataCache)
	}
	d, err := CollectionFor(conn)
	if err != nil {
		return nil, err
	}
	cached, ok := d.(*CachedCollection)
	if !ok {
		return nil, fmt.Errorf("%w: metadata cache disabled while constructing cache", ErrSchema)
	}
	return &Cache{schema: cached}, nil
}

// Collection returns the cached collection the cache works on.
func (s *Cache) Collection() *CachedCollection { return s.schema }

// Build describes table, or every table and view when table is "", and
// caches the descriptions, replacing what was cached. It returns the
// tables it built.
func (s *Cache) Build(ctx context.Context, table string) ([]string, error) {
	tables, err := s.tables(ctx, table)
	if err != nil {
		return nil, err
	}
	for _, name := range tables {
		if _, err := s.schema.Refresh(ctx, name); err != nil {
			return nil, err
		}
	}
	return tables, nil
}

// Clear removes the cached description of table, or of every table and
// view when table is "". It returns the tables it cleared.
func (s *Cache) Clear(ctx context.Context, table string) ([]string, error) {
	tables, err := s.tables(ctx, table)
	if err != nil {
		return nil, err
	}
	for _, name := range tables {
		if err := s.schema.Cacher().Delete(ctx, s.schema.CacheKey(name)); err != nil {
			return nil, fmt.Errorf("schema: clearing the cached description of `%s`: %w", name, err)
		}
	}
	return tables, nil
}

func (s *Cache) tables(ctx context.Context, table string) ([]string, error) {
	if table != "" {
		return []string{table}, nil
	}
	return s.schema.ListTables(ctx)
}
