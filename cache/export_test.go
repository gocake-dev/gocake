package cache

// Examined returns how many entries the cache's evictions have looked at.
func (c *ArrayEngine) Examined() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.examined
}
