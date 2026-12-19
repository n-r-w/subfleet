package acp

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	thinkingProbeCacheTTL = 5 * time.Minute
	thinkingProbeMissTTL  = 30 * time.Second
)

type probedThinkingEntry struct {
	levels    map[string][]string
	expiresAt time.Time
}

// thinkingCache remembers observed per-model thinking tiers across sessions and caches
// ModelThinkingProfile probe results per backend identity.
type thinkingCache struct {
	mu       sync.Mutex
	now      func() time.Time
	observed map[string]map[string][]string
	probed   map[string]probedThinkingEntry
}

func newThinkingCache(now func() time.Time) *thinkingCache {
	if now == nil {
		now = time.Now
	}
	return &thinkingCache{
		mu:       sync.Mutex{},
		now:      now,
		observed: nil,
		probed:   nil,
	}
}

func (c *thinkingCache) recordObserved(snapshot LaunchSnapshot, model string, levels []string) {
	if c == nil || snapshot.Executable == "" || model == "" || len(levels) == 0 {
		return
	}
	key := thinkingBackendKey(snapshot)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.observed == nil {
		c.observed = make(map[string]map[string][]string)
	}
	entries := c.observed[key]
	if entries == nil {
		entries = make(map[string][]string)
		c.observed[key] = entries
	}
	entries[model] = slices.Clone(levels)
}

func (c *thinkingCache) observedFor(snapshot LaunchSnapshot) map[string][]string {
	if c == nil || snapshot.Executable == "" {
		return nil
	}
	key := thinkingBackendKey(snapshot)
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneThinkingMap(c.observed[key])
}

func (c *thinkingCache) probe(
	ctx context.Context,
	snapshot LaunchSnapshot,
	models []string,
	provider ModelThinkingProfile,
) map[string][]string {
	if provider == nil || snapshot.Executable == "" || len(models) == 0 {
		return nil
	}
	if c == nil {
		return provider.ModelThinkingLevels(ctx, snapshot.Executable, snapshot.Env, models)
	}
	key := thinkingProbeKey(snapshot, models)
	c.mu.Lock()
	if entry, ok := c.probed[key]; ok && c.now().Before(entry.expiresAt) {
		cached := cloneThinkingMap(entry.levels)
		c.mu.Unlock()
		return cached
	}
	c.mu.Unlock()

	levels := provider.ModelThinkingLevels(ctx, snapshot.Executable, snapshot.Env, models)
	ttl := thinkingProbeMissTTL
	if len(levels) > 0 {
		ttl = thinkingProbeCacheTTL
	}
	c.mu.Lock()
	if c.probed == nil {
		c.probed = make(map[string]probedThinkingEntry)
	}
	c.probed[key] = probedThinkingEntry{
		levels:    cloneThinkingMap(levels),
		expiresAt: c.now().Add(ttl),
	}
	c.mu.Unlock()
	return cloneThinkingMap(levels)
}

func thinkingBackendKey(snapshot LaunchSnapshot) string {
	var b strings.Builder
	b.WriteString(string(snapshot.Profile))
	b.WriteByte(0)
	b.WriteString(snapshot.Executable)
	for _, k := range slices.Sorted(maps.Keys(snapshot.Env)) {
		b.WriteByte(0)
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(snapshot.Env[k])
	}
	return b.String()
}

func thinkingProbeKey(snapshot LaunchSnapshot, models []string) string {
	sorted := slices.Clone(models)
	slices.Sort(sorted)
	var b strings.Builder
	b.WriteString(thinkingBackendKey(snapshot))
	b.WriteByte(0)
	for _, model := range sorted {
		b.WriteByte(0)
		b.WriteString(model)
	}
	return b.String()
}

func cloneThinkingMap(src map[string][]string) map[string][]string {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string][]string, len(src))
	for model, levels := range src {
		dst[model] = slices.Clone(levels)
	}
	return dst
}
