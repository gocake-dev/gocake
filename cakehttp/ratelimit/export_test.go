package ratelimit

// LockedIdentifiers returns how many identifiers have a lock in l's map.
func LockedIdentifiers(l RateLimiter) int {
	var k *keyedLocks
	switch l := l.(type) {
	case *SlidingWindow:
		k = &l.locks
	case *FixedWindow:
		k = &l.locks
	case *TokenBucket:
		k = &l.locks
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.locks)
}
