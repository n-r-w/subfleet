// Package quota implements Antigravity subscription identity resolution and CLI usage probing.
package quota

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/samber/mo"

	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

// Antigravity subscription identity labels, CLI invocation constants, and window metadata.
const (
	providerLabel        = "Antigravity"
	shortProviderLabel   = "AGY"
	defaultSubscription  = "antigravity:default"
	subscriptionIDPrefix = "antigravity:"
	hashPrefixBytes      = 6

	defaultExecutable = "agy"
	probeTimeout      = 15 * time.Second

	geminiCLIHomeEnv = "GEMINI_CLI_HOME"
	xdgConfigHomeEnv = "XDG_CONFIG_HOME"
	xdgDataHomeEnv   = "XDG_DATA_HOME"

	geminiDirFlag           = "--gemini-dir"
	geminiDirUnderscoreFlag = "--gemini_dir"
	defaultGeminiDir        = ".gemini"
	usageSubcommand         = "usage"
	jsonFlag                = "--json"

	canonicalKeyFormat = "gemini_cli_home=%s\x00gemini_dir=%s\x00xdg_config_home=%s\x00xdg_data_home=%s"

	windowFiveHour   = "5h"
	windowWeekly     = "weekly"
	weeklyKey        = "wk"
	weeklyLabel      = "Weekly"
	fiveHourDuration = 5 * time.Hour
	weeklyDuration   = 7 * 24 * time.Hour
)

// Selectors carries the effective CLI invocation inputs for Antigravity quota resolution and probing.
type Selectors struct {
	// Executable names or locates the Antigravity CLI binary.
	Executable string
	// Env holds effective environment overrides layered over the daemon environment.
	Env map[string]string
	// ExtraArgs holds operator-configured CLI arguments.
	ExtraArgs []string
}

// Resolve derives the deterministic subscription descriptor from lexical CLI state selectors.
func Resolve(selectors Selectors) quotauc.SubscriptionDescriptor {
	return quotauc.SubscriptionDescriptor{
		SubscriptionID:     subscriptionID(selectors),
		ProviderLabel:      providerLabel,
		ShortProviderLabel: shortProviderLabel,
	}
}

// Probe invokes the Antigravity usage CLI command and decodes the resulting quota snapshot.
func Probe(ctx context.Context, selectors Selectors) (quotauc.ProbeResult, error) {
	if geminiDir := extractGeminiDir(selectors.ExtraArgs); geminiDir != "" {
		return quotauc.ProbeResult{}, fmt.Errorf(
			"antigravity usage --json does not support ACP %s/%s custom directory override (%q); "+
				"configure %s, %s, or %s instead",
			geminiDirFlag,
			geminiDirUnderscoreFlag,
			geminiDir,
			geminiCLIHomeEnv,
			xdgConfigHomeEnv,
			xdgDataHomeEnv,
		)
	}
	executable := cmp.Or(selectors.Executable, defaultExecutable)
	args := []string{usageSubcommand, jsonFlag}
	var stdout bytes.Buffer
	if err := proc.RunWithStdout(ctx, executable, args, "", selectors.Env, probeTimeout, &stdout); err != nil {
		return quotauc.ProbeResult{}, fmt.Errorf("run Antigravity usage probe: %w", err)
	}
	snapshot, err := ParseUsage(stdout.Bytes(), time.Now().UTC())
	if err != nil {
		return quotauc.ProbeResult{}, err
	}
	return quotauc.ProbeResult{
		Unavailable: false,
		Snapshot:    mo.Some(snapshot),
	}, nil
}

// usagePayload is the top-level JSON envelope emitted by agy usage --json.
type usagePayload struct {
	// Command wraps the CLI command result payload.
	Command *usageCommand `json:"command"`
}

// usageCommand holds the command data container inside usagePayload.
type usageCommand struct {
	// Data holds the reported quota groups.
	Data *usageData `json:"data"`
}

// usageData holds the list of quota groups reported by Antigravity.
type usageData struct {
	// Groups lists each model-family quota group.
	Groups []usageGroup `json:"groups"`
}

// usageGroup holds one quota group and its measurement buckets.
type usageGroup struct {
	// Name is the human-readable group title.
	Name string `json:"name"`
	// Description optionally lists the models covered by the group.
	Description string `json:"description"`
	// Buckets lists each time-window measurement in the group.
	Buckets []usageBucket `json:"buckets"`
}

// usageBucket holds one time-window quota measurement from Antigravity.
type usageBucket struct {
	// ID is the provider's bucket identifier.
	ID string `json:"id"`
	// Name is the provider's bucket label.
	Name string `json:"name"`
	// Window identifies the quota window length.
	Window string `json:"window"`
	// RemainingFraction is required and carries the remaining quota fraction in [0, 1].
	RemainingFraction *float64 `json:"remaining_fraction"`
	// ResetTime is an optional RFC3339 reset timestamp.
	ResetTime string `json:"reset_time"`
}

// ParseUsage decodes raw Antigravity usage JSON into a normalized quota snapshot.
func ParseUsage(raw []byte, observedAt time.Time) (domainquota.Snapshot, error) {
	var payload usagePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return domainquota.Snapshot{}, fmt.Errorf("decode Antigravity usage JSON: %w", err)
	}
	if payload.Command == nil || payload.Command.Data == nil {
		return domainquota.Snapshot{}, errors.New("antigravity usage JSON missing command.data")
	}

	groups := make([]domainquota.Group, 0, len(payload.Command.Data.Groups))
	for _, rawGroup := range payload.Command.Data.Groups {
		windows := make([]domainquota.Window, 0, len(rawGroup.Buckets))
		for idx, bucket := range rawGroup.Buckets {
			if bucket.RemainingFraction == nil {
				return domainquota.Snapshot{}, fmt.Errorf(
					"antigravity usage bucket %d in group %q missing remaining_fraction",
					idx,
					rawGroup.Name,
				)
			}
			resetAt, err := parseResetTime(bucket.ResetTime)
			if err != nil {
				return domainquota.Snapshot{}, err
			}
			key, label, duration := mapWindow(bucket.Window)
			windows = append(windows, domainquota.Window{
				Key:              key,
				Label:            label,
				Duration:         duration,
				RemainingPercent: domainquota.PercentFromFraction(*bucket.RemainingFraction),
				ResetAt:          resetAt,
			})
		}

		description := mo.None[string]()
		if trimmed := strings.TrimSpace(rawGroup.Description); trimmed != "" {
			description = mo.Some(trimmed)
		}
		groups = append(groups, domainquota.Group{
			ID:          "",
			Name:        rawGroup.Name,
			Description: description,
			Windows:     windows,
		})
	}

	return domainquota.Snapshot{
		UpdatedAt: observedAt.UTC(),
		Plan:      mo.None[string](),
		Credits:   mo.None[domainquota.Credits](),
		Groups:    domainquota.NormalizeGroups(groups),
	}, nil
}

// subscriptionID derives the canonical default or hashed ID using only lexical selector values.
func subscriptionID(selectors Selectors) string {
	geminiCLIHome := effectiveEnv(selectors.Env, geminiCLIHomeEnv)
	geminiDir := extractGeminiDir(selectors.ExtraArgs)
	xdgConfigHome := effectiveEnv(selectors.Env, xdgConfigHomeEnv)
	xdgDataHome := effectiveEnv(selectors.Env, xdgDataHomeEnv)

	if geminiCLIHome == daemonEnv(geminiCLIHomeEnv) &&
		geminiDir == "" &&
		xdgConfigHome == daemonEnv(xdgConfigHomeEnv) &&
		xdgDataHome == daemonEnv(xdgDataHomeEnv) {
		return defaultSubscription
	}

	canonical := fmt.Sprintf(
		canonicalKeyFormat,
		geminiCLIHome,
		geminiDir,
		xdgConfigHome,
		xdgDataHome,
	)
	sum := sha256.Sum256([]byte(canonical))
	return subscriptionIDPrefix + hex.EncodeToString(sum[:hashPrefixBytes])
}

// extractGeminiDir returns the lexically cleaned last non-default --gemini-dir or --gemini_dir value before "--".
func extractGeminiDir(extraArgs []string) string {
	dir := ""
	for _, op := range common.Operands(extraArgs, func(flag string) common.OperandMode {
		if flag == geminiDirFlag || flag == geminiDirUnderscoreFlag {
			return common.NonFlagOperand
		}
		return common.NoOperand
	}) {
		if op.Attached || op.Value != "" {
			dir = normalizeSelectorPath(op.Value)
		}
	}
	if dir == defaultGeminiDir {
		return ""
	}
	return dir
}

// effectiveEnv resolves key from overrides before falling back to the daemon process environment.
func effectiveEnv(overrides map[string]string, key string) string {
	if val, ok := overrides[key]; ok {
		return normalizeSelectorPath(val)
	}
	return daemonEnv(key)
}

// daemonEnv reads and lexically normalizes key from the daemon process environment.
func daemonEnv(key string) string {
	val, ok := os.LookupEnv(key)
	if !ok {
		return ""
	}
	return normalizeSelectorPath(val)
}

// normalizeSelectorPath performs purely lexical path cleanup without accessing the filesystem.
func normalizeSelectorPath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	return filepath.Clean(trimmed)
}

// parseResetTime decodes an optional RFC3339 reset timestamp into UTC.
func parseResetTime(raw string) (mo.Option[time.Time], error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return mo.None[time.Time](), nil
	}
	parsed, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return mo.None[time.Time](), fmt.Errorf("parse Antigravity reset_time %q: %w", raw, err)
	}
	return mo.Some(parsed.UTC()), nil
}

// mapWindow maps Antigravity window tokens to normalized domain window metadata.
func mapWindow(raw string) (key, label string, duration time.Duration) {
	switch raw {
	case windowFiveHour:
		return windowFiveHour, windowFiveHour, fiveHourDuration
	case windowWeekly:
		return weeklyKey, weeklyLabel, weeklyDuration
	default:
		return raw, raw, 0
	}
}
