package antigravity

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// Subcommand and timeout for probing the Antigravity model catalog.
const (
	modelsSubcommand   = "models"
	modelsProbeTimeout = 5 * time.Second
)

// ModelThinkingLevels discovers per-model thinking tiers from `agy models` so inactive
// Antigravity ACP models retain their supported thinking choices while idle or released.
func (*profile) ModelThinkingLevels(
	ctx context.Context,
	executable string,
	env map[string]string,
	models []string,
) map[string][]string {
	if executable == "" || len(models) == 0 {
		return nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, modelsProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, executable, modelsSubcommand)
	cmd.Stdin = nil
	cmd.Env = mergedModelEnv(env)
	out, err := cmd.Output()
	if err != nil {
		slog.DebugContext(ctx, "probe Antigravity model catalog failed", "executable", executable, "error", err)
		return nil
	}
	ids := parseTSVModelIDs(string(out))
	if len(ids) == 0 {
		return nil
	}
	return parseModelThinkingCatalog(ids, models)
}

// mergedModelEnv appends override entries on top of the current process environment.
func mergedModelEnv(overrides map[string]string) []string {
	env := os.Environ()
	for k, v := range overrides {
		env = append(env, k+"="+v)
	}
	return env
}

// parseTSVModelIDs extracts trimmed model IDs from the first column of tab-separated output.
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

// parseModelThinkingCatalog maps each base model to its supported thinking suffixes in canonical order.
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
