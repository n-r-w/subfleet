package antigravity

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
)

// Subcommand, timeouts, and canonical thinking tiers for probing the Antigravity model catalog.
const (
	modelsSubcommand    = "models"
	modelsProbeTimeout  = 5 * time.Second
	catalogProbeTimeout = 10 * time.Second

	thinkingTierNone    = "none"
	thinkingTierOff     = "off"
	thinkingTierMinimal = "minimal"
	thinkingTierLow     = "low"
	thinkingTierMedium  = "medium"
	thinkingTierHigh    = "high"
	thinkingTierXHigh   = "xhigh"
	thinkingTierMax     = "max"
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
	// Model IDs can appear after the stdout prefix retained by version probes.
	var out strings.Builder
	if stderr, err := proc.RunWithStdout(
		ctx,
		executable,
		[]string{modelsSubcommand},
		"",
		env,
		modelsProbeTimeout,
		&out,
	); err != nil {
		slog.DebugContext(
			ctx,
			"probe Antigravity model catalog failed",
			"executable", executable,
			"stderr", stderr,
			"error", err,
		)
		return nil
	}
	ids := parseTSVModelIDs(out.String())
	if len(ids) == 0 {
		return nil
	}
	return parseModelThinkingCatalog(ids, models)
}

// ProbeModelCatalog runs standard `agy models` and returns a standalone catalog snapshot without opening a session.
func (*profile) ProbeModelCatalog(
	ctx context.Context,
	executable string,
	env map[string]string,
) (chat.CatalogSnapshot, error) {
	if executable == "" {
		return chat.CatalogSnapshot{}, errors.New("missing Antigravity executable for model catalog probe")
	}
	probeEnv := envWithAutoUpdateDisabled(env)
	var out strings.Builder
	stderr, err := proc.RunWithStdout(
		ctx,
		executable,
		[]string{modelsSubcommand},
		"",
		probeEnv,
		catalogProbeTimeout,
		&out,
	)
	if err != nil {
		trimmedStderr := strings.TrimSpace(stderr)
		if trimmedStderr != "" {
			err = fmt.Errorf("probe Antigravity model catalog: %w: %s", err, trimmedStderr)
		} else {
			err = fmt.Errorf("probe Antigravity model catalog: %w", err)
		}
		return chat.CatalogSnapshot{}, acp.RedactError(err, probeEnv)
	}
	models := parseStandaloneModelCatalog(parseTSVModelIDs(out.String()))
	if len(models) == 0 {
		return chat.CatalogSnapshot{}, errors.New("probe Antigravity model catalog: no selectable models returned")
	}
	return chat.CatalogSnapshot{
		Models:     models,
		Images:     nil,
		ImageKnown: false,
	}, nil
}

// envWithAutoUpdateDisabled returns env with AGY_CLI_DISABLE_AUTO_UPDATE=true defaulted when unset.
func envWithAutoUpdateDisabled(env map[string]string) map[string]string {
	if _, ok := env[disableAutoUpdateEnv]; ok {
		return env
	}
	cloned := make(map[string]string, len(env)+1)
	maps.Copy(cloned, env)
	cloned[disableAutoUpdateEnv] = disableAutoUpdateDefault
	return cloned
}

// canonicalThinkingRank maps each canonical thinking suffix to its display order.
func canonicalThinkingRank() map[string]int {
	canonicalThinkingOrder := []string{
		thinkingTierNone,
		thinkingTierOff,
		thinkingTierMinimal,
		thinkingTierLow,
		thinkingTierMedium,
		thinkingTierHigh,
		thinkingTierXHigh,
		thinkingTierMax,
	}
	levelRank := make(map[string]int, len(canonicalThinkingOrder))
	for i, level := range canonicalThinkingOrder {
		levelRank[level] = i
	}
	return levelRank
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

// parseStandaloneModelCatalog groups TSV model IDs into base models with canonical thinking tiers.
func parseStandaloneModelCatalog(catalogIDs []string) []chat.Model {
	if len(catalogIDs) == 0 {
		return nil
	}
	levelRank := canonicalThinkingRank()
	var order []string
	seenBase := make(map[string]bool)
	levelsByBase := make(map[string][]string)
	seenTierByBase := make(map[string]map[string]bool)
	for _, id := range catalogIDs {
		base, tier := splitCanonicalThinkingSuffix(id, levelRank)
		if !seenBase[base] {
			seenBase[base] = true
			order = append(order, base)
		}
		if tier == "" {
			continue
		}
		seenTiers := seenTierByBase[base]
		if seenTiers == nil {
			seenTiers = make(map[string]bool)
			seenTierByBase[base] = seenTiers
		}
		if seenTiers[tier] {
			continue
		}
		seenTiers[tier] = true
		levelsByBase[base] = append(levelsByBase[base], tier)
	}
	models := make([]chat.Model, 0, len(order))
	for _, base := range order {
		levels := levelsByBase[base]
		slices.SortFunc(levels, func(a, b string) int {
			return levelRank[a] - levelRank[b]
		})
		models = append(models, chat.Model{
			Name:      base,
			Thinking:  levels,
			ModelOnly: true,
		})
	}
	return models
}

// splitCanonicalThinkingSuffix splits a trailing -<tier> suffix only when prefix is non-empty and tier is canonical.
func splitCanonicalThinkingSuffix(id string, levelRank map[string]int) (base, tier string) {
	idx := strings.LastIndexByte(id, '-')
	if idx <= 0 {
		return id, ""
	}
	candidate := id[idx+1:]
	if _, valid := levelRank[candidate]; !valid {
		return id, ""
	}
	return id[:idx], candidate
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
	levelRank := canonicalThinkingRank()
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
