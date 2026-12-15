package server

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultCacheTTL        = 60 * time.Second
	defaultCacheMaxEntries = 256
)

type cacheEntry struct {
	data      []byte
	expiresAt time.Time
}

type inflightCall struct {
	done chan struct{}
	data []byte
	err  error
}

// responseCache caches JSON-encoded read responses in memory, invalidated
// immediately on any database write (via version bump) plus a short safety TTL.
// Concurrent misses on the same key are coalesced so only one query runs.
type responseCache struct {
	mu         sync.Mutex
	version    uint64
	entries    map[string]cacheEntry
	inflight   map[string]*inflightCall
	ttl        time.Duration
	maxEntries int
}

func newResponseCache(ttl time.Duration, maxEntries int) *responseCache {
	if ttl <= 0 {
		ttl = defaultCacheTTL
	}
	if maxEntries <= 0 {
		maxEntries = defaultCacheMaxEntries
	}
	return &responseCache{
		entries:    make(map[string]cacheEntry),
		inflight:   make(map[string]*inflightCall),
		ttl:        ttl,
		maxEntries: maxEntries,
	}
}

// Invalidate drops all cached responses and advances the data version so
// in-flight queries that started before the write will not repopulate stale data.
func (c *responseCache) Invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.version++
	clear(c.entries)
	c.mu.Unlock()
}

// GetOrCompute returns cached JSON bytes for key, or executes compute once
// (coalescing concurrent callers on the same key) and caches the encoded JSON.
func (c *responseCache) GetOrCompute(ctx context.Context, key string, compute func(context.Context) (any, error)) ([]byte, error) {
	if c == nil {
		v, err := compute(ctx)
		if err != nil {
			return nil, err
		}
		return json.Marshal(v)
	}

	now := time.Now()
	c.mu.Lock()
	if ent, ok := c.entries[key]; ok && now.Before(ent.expiresAt) {
		c.mu.Unlock()
		return ent.data, nil
	}
	if call, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
			return call.data, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	startVer := c.version
	call := &inflightCall{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	go func() {
		computeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
		defer cancel()

		val, err := compute(computeCtx)
		var raw []byte
		if err == nil {
			raw, err = json.Marshal(val)
		}

		c.mu.Lock()
		delete(c.inflight, key)
		if err == nil && c.version == startVer {
			if len(c.entries) >= c.maxEntries {
				c.evictLocked(time.Now())
			}
			c.entries[key] = cacheEntry{
				data:      raw,
				expiresAt: time.Now().Add(c.ttl),
			}
		}
		call.data = raw
		call.err = err
		close(call.done)
		c.mu.Unlock()
	}()

	select {
	case <-call.done:
		return call.data, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *responseCache) evictLocked(now time.Time) {
	// First drop expired entries; if still full, clear the map (cache is small and cheap to warm).
	for k, ent := range c.entries {
		if !now.Before(ent.expiresAt) {
			delete(c.entries, k)
		}
	}
	if len(c.entries) >= c.maxEntries {
		clear(c.entries)
	}
}

// canonicalQueryKey returns a deterministic cache key from an endpoint prefix and URL query params.
func canonicalQueryKey(prefix string, values url.Values) string {
	if len(values) == 0 {
		return prefix
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(prefix)
	b.WriteByte('?')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		vals := append([]string(nil), values[k]...)
		sort.Strings(vals)
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(strings.Join(vals, ","))
	}
	return b.String()
}
