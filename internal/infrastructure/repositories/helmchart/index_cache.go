package helmchart

import (
	"context"
	"fmt"
	"sync"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
)

// chartIndex maps each chart a repository publishes to the versions it publishes of it.
type chartIndex map[string][]entities.ChartVersion

// indexCache keeps every chart repository read in a run, keyed by where it was read from. A
// caller asking for one that is being read waits for that read instead of starting another,
// which is what keeps repositories updated side by side from downloading the same index.
type indexCache struct {
	mu      sync.Mutex
	entries map[string]*cachedIndex
}

// cachedIndex is one read. charts and err are set before done is closed and never after.
type cachedIndex struct {
	done   chan struct{}
	charts chartIndex
	err    error
}

// newIndexCache returns an empty cache.
func newIndexCache() *indexCache {
	return &indexCache{mu: sync.Mutex{}, entries: make(map[string]*cachedIndex)}
}

// load returns what reading key answered, reading it with read the first time it is asked
// for.
//
// A failed read is kept like an answer, so a repository that cannot be read is asked once a
// run, not once per chart. The exception is a read whose caller gave up first: the repository
// never answered, so that read is forgotten and whoever asks next reads it again.
func (c *indexCache) load(
	ctx context.Context, key string, read func(context.Context) (chartIndex, error),
) (chartIndex, error) {
	for {
		c.mu.Lock()
		entry, found := c.entries[key]
		if !found {
			entry = &cachedIndex{done: make(chan struct{}), charts: nil, err: nil}
			c.entries[key] = entry
		}
		c.mu.Unlock()

		if !found {
			return c.fill(ctx, key, entry, read)
		}

		select {
		case <-entry.done:
		case <-ctx.Done():
			return nil, fmt.Errorf("stopped waiting for %s: %w", key, ctx.Err())
		}
		if c.holds(key, entry) {
			return entry.charts, entry.err
		}
	}
}

// fill performs the read entry stands for and hands its result to everyone waiting on it.
func (c *indexCache) fill(
	ctx context.Context, key string, entry *cachedIndex, read func(context.Context) (chartIndex, error),
) (chartIndex, error) {
	charts, err := read(ctx)
	if err != nil && ctx.Err() != nil {
		c.forget(key, entry)
	}

	entry.charts, entry.err = charts, err
	close(entry.done)
	return charts, err
}

// holds reports whether entry is still the read kept for key.
func (c *indexCache) holds(key string, entry *cachedIndex) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.entries[key] == entry
}

// forget drops entry, unless another read has taken its place already.
func (c *indexCache) forget(key string, entry *cachedIndex) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries[key] == entry {
		delete(c.entries, key)
	}
}
