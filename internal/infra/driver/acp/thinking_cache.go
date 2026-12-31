package acp

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// Cache TTLs for positive and empty ModelThinkingProfile probe results.
const (
	thinkingProbeCacheTTL = 5 * time.Minute
	thinkingProbeMissTTL  = 30 * time.Second
)

// probedThinkingEntry stores cached per-model thinking tiers with an expiration timestamp.
type probedThinkingEntry struct {
	// backendKey identifies the profile, executable, and env combination that produced levels.
	backendKey string
	// levels maps model names to their probed thinking tier values.
	levels map[string][]string
	// expiresAt marks when the cached probe entry must be refreshed.
	expiresAt time.Time
}

// thinkingCache remembers observed per-model thinking tiers across sessions and caches
// ModelThinkingProfile probe results per backend identity.
type thinkingCache struct {
	// mu guards concurrent access to observed and probed maps.
	mu sync.Mutex
	// now returns the current time for TTL evaluation.
	now func() time.Time
	// observed maps backend keys to model names and live-observed thinking tiers.
	observed map[string]map[string][]string
	// probed maps backend+model probe keys to cached probe results.
	probed map[string]probedThinkingEntry
}

// newThinkingCache constructs a thinkingCache using now (defaulting to time.Now).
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

// recordObserved saves live-observed thinking tiers for one model under its backend key.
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

// observedFor returns a defensive clone of live-observed thinking tiers for the snapshot's backend.
func (c *thinkingCache) observedFor(snapshot LaunchSnapshot) map[string][]string {
	if c == nil || snapshot.Executable == "" {
		return nil
	}
	key := thinkingBackendKey(snapshot)
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneThinkingMap(c.observed[key])
}

// probe returns cached ModelThinkingProfile tiers or runs the provider probe and caches the result.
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
		backendKey: thinkingBackendKey(snapshot),
		levels:     cloneThinkingMap(levels),
		expiresAt:  c.now().Add(ttl),
	}
	c.mu.Unlock()
	return cloneThinkingMap(levels)
}

// invalidateBackend removes cached observed and probed thinking entries for one backend identity.
func (c *thinkingCache) invalidateBackend(profile driver.ProfileKind, executable string, env map[string]string) {
	if c == nil || executable == "" {
		return
	}
	key := thinkingBackendKeyParts(profile, executable, env)
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.observed, key)
	for probeKey, entry := range c.probed {
		if entry.backendKey == key {
			delete(c.probed, probeKey)
		}
	}
}

// thinkingBackendKey encodes profile, executable, and sorted env pairs into a unique cache key.
func thinkingBackendKey(snapshot LaunchSnapshot) string {
	return thinkingBackendKeyParts(snapshot.Profile, snapshot.Executable, snapshot.Env)
}

// thinkingBackendKeyParts encodes profile, executable, and sorted env pairs into a unique cache key.
func thinkingBackendKeyParts(profile driver.ProfileKind, executable string, env map[string]string) string {
	var b strings.Builder
	b.WriteString(string(profile))
	b.WriteByte(0)
	b.WriteString(executable)
	for _, k := range slices.Sorted(maps.Keys(env)) {
		b.WriteByte(0)
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(env[k])
	}
	return b.String()
}

// thinkingProbeKey extends thinkingBackendKey with the sorted model list for probe caching.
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

// cloneThinkingMap returns a deep copy of a model-to-thinking-levels map.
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
