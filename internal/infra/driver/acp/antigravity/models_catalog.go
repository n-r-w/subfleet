package antigravity

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	modelsSubcommand   = "models"
	modelsProbeTimeout = 5 * time.Second
	modelsCacheTTL     = 5 * time.Minute
	modelsMissTTL      = 30 * time.Second
)

type modelCatalogEntry struct {
	ids       []string
	expiresAt time.Time
}

type modelCatalogCache struct {
	mu      sync.Mutex
	entries map[string]modelCatalogEntry
}

func (c *modelCatalogCache) get(executable string) ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[executable]
	if !ok || !time.Now().Before(entry.expiresAt) {
		return nil, false
	}
	return entry.ids, true
}

func (c *modelCatalogCache) set(executable string, ids []string, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]modelCatalogEntry)
	}
	c.entries[executable] = modelCatalogEntry{
		ids:       ids,
		expiresAt: time.Now().Add(ttl),
	}
}

// ModelThinkingLevels discovers per-model thinking tiers from `agy models` so inactive
// Antigravity ACP models retain their supported thinking choices while idle or released.
func (p *profile) ModelThinkingLevels(
	ctx context.Context,
	executable string,
	env map[string]string,
	models []string,
) map[string][]string {
	if executable == "" || len(models) == 0 {
		return nil
	}
	if ids, ok := p.modelsCache.get(executable); ok {
		return parseModelThinkingCatalog(ids, models)
	}
	probeCtx, cancel := context.WithTimeout(ctx, modelsProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, executable, modelsSubcommand)
	cmd.Stdin = nil
	cmd.Env = mergedModelEnv(env)
	out, err := cmd.Output()
	if err != nil {
		p.modelsCache.set(executable, nil, modelsMissTTL)
		slog.DebugContext(ctx, "probe Antigravity model catalog failed", "executable", executable, "error", err)
		return nil
	}
	ids := parseTSVModelIDs(string(out))
	if len(ids) == 0 {
		p.modelsCache.set(executable, nil, modelsMissTTL)
		return nil
	}
	p.modelsCache.set(executable, ids, modelsCacheTTL)
	return parseModelThinkingCatalog(ids, models)
}

func mergedModelEnv(overrides map[string]string) []string {
	env := os.Environ()
	for k, v := range overrides {
		env = append(env, k+"="+v)
	}
	return env
}

func parseTSVModelIDs(output string) []string {
	var ids []string
	for line := range strings.SplitSeq(output, "\n") {
		id, _, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			ids = append(ids, trimmed)
		}
	}
	return ids
}

func parseModelThinkingCatalog(catalogIDs, baseModels []string) map[string][]string {
	if len(catalogIDs) == 0 || len(baseModels) == 0 {
		return nil
	}
	baseSet := make(map[string]bool, len(baseModels))
	for _, base := range baseModels {
		baseSet[base] = true
	}
	canonicalThinkingOrder := []string{
		"none",
		"off",
		"minimal",
		"low",
		"medium",
		"high",
		"xhigh",
		"max",
	}
	levelRank := make(map[string]int, len(canonicalThinkingOrder))
	for i, level := range canonicalThinkingOrder {
		levelRank[level] = i
	}
	result := make(map[string][]string)
	for _, base := range baseModels {
		prefix := base + "-"
		seen := make(map[string]bool)
		var levels []string
		for _, id := range catalogIDs {
			if baseSet[id] {
				continue
			}
			suffix, ok := strings.CutPrefix(id, prefix)
			if !ok {
				continue
			}
			if _, valid := levelRank[suffix]; !valid || seen[suffix] {
				continue
			}
			seen[suffix] = true
			levels = append(levels, suffix)
		}
		if len(levels) == 0 {
			continue
		}
		slices.SortFunc(levels, func(a, b string) int {
			return levelRank[a] - levelRank[b]
		})
		result[base] = levels
	}
	if len(result) == 0 {
		return nil
	}
	return result
}
