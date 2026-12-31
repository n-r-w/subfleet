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
	"os/exec"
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
	probeTimeout      = 20 * time.Second

	timeoutBaseMessage   = "Antigravity quota check timed out"
	timeoutAfterFormat   = "Antigravity quota check timed out after %ds"
	missingBinFormat     = "Antigravity CLI executable %q was not found"
	exitStatusFormat     = "Antigravity CLI exited with status %d"
	genericFailurePrompt = "Antigravity quota check failed"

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
		return quotauc.ProbeResult{}, quotauc.PermanentProbeError(fmt.Errorf(
			"antigravity usage --json does not support ACP %s/%s custom directory override (%q); "+
				"configure %s, %s, or %s instead",
			geminiDirFlag,
			geminiDirUnderscoreFlag,
			geminiDir,
			geminiCLIHomeEnv,
			xdgConfigHomeEnv,
			xdgDataHomeEnv,
		))
	}
	executable := cmp.Or(selectors.Executable, defaultExecutable)
	timeout := effectiveProbeTimeout(ctx)
	args := []string{usageSubcommand, jsonFlag}
	var stdout bytes.Buffer
	if stderr, err := proc.RunWithStdout(ctx, executable, args, "", selectors.Env, timeout, &stdout); err != nil {
		return quotauc.ProbeResult{}, formatProbeError(ctx, err, stderr, executable, timeout)
	}
	snapshot, err := parseUsage(stdout.Bytes(), time.Now().UTC())
	if err != nil {
		return quotauc.ProbeResult{}, quotauc.PermanentProbeError(err)
	}
	return quotauc.ProbeResult{
		Unavailable: false,
		Snapshot:    mo.Some(snapshot),
	}, nil
}

// probeError separates user-facing diagnostic text from the raw Go error chain kept for logging and errors.Is.
type probeError struct {
	// message is the user-facing error summary plus any verbatim CLI stderr.
	message string
	// cause is the underlying runtime or process error chain.
	cause error
}

// Error returns the user-facing diagnostic message.
func (e *probeError) Error() string { return e.message }

// Unwrap preserves the underlying error chain for callers and daemon logs.
func (e *probeError) Unwrap() error { return e.cause }

// effectiveProbeTimeout honors a shorter caller deadline while bounding standalone calls to probeTimeout.
func effectiveProbeTimeout(ctx context.Context) time.Duration {
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining > 0 && remaining < probeTimeout {
			return remaining
		}
	}
	return probeTimeout
}

// formatProbeError translates Go runtime and signal mechanics into user-facing text while preserving CLI stderr.
func formatProbeError(ctx context.Context, err error, stderr, executable string, timeout time.Duration) error {
	if err == nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		if errors.Is(err, context.Canceled) {
			return err
		}
		return errors.Join(context.Canceled, err)
	}
	trimmedStderr := strings.TrimSpace(stderr)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		msg := formatTimeoutMessage(timeout)
		if trimmedStderr != "" {
			msg += "\n" + trimmedStderr
		}
		cause := err
		if !errors.Is(cause, context.DeadlineExceeded) {
			cause = errors.Join(context.DeadlineExceeded, err)
		}
		return &probeError{
			message: msg,
			cause:   cause,
		}
	}
	if errors.Is(err, exec.ErrNotFound) {
		return quotauc.PermanentProbeError(&probeError{
			message: fmt.Sprintf(missingBinFormat, executable),
			cause:   err,
		})
	}
	if trimmedStderr != "" {
		return &probeError{
			message: trimmedStderr,
			cause:   err,
		}
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		return &probeError{
			message: fmt.Sprintf(exitStatusFormat, exitErr.ExitCode()),
			cause:   err,
		}
	}
	if pathErr, ok := errors.AsType[*os.PathError](err); ok {
		return &probeError{
			message: pathErr.Error(),
			cause:   err,
		}
	}
	return &probeError{
		message: genericFailurePrompt,
		cause:   err,
	}
}

// formatTimeoutMessage renders a plain timeout message without Go context terminology.
func formatTimeoutMessage(timeout time.Duration) string {
	if timeout >= time.Second {
		return fmt.Sprintf(timeoutAfterFormat, int(timeout.Round(time.Second)/time.Second))
	}
	return timeoutBaseMessage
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
	// Window identifies the quota window length.
	Window string `json:"window"`
	// RemainingFraction is required and carries the remaining quota fraction in [0, 1].
	RemainingFraction *float64 `json:"remaining_fraction"`
	// ResetTime is an optional RFC3339 reset timestamp.
	ResetTime string `json:"reset_time"`
}

// parseUsage decodes raw Antigravity usage JSON into a normalized quota snapshot.
func parseUsage(raw []byte, observedAt time.Time) (domainquota.Snapshot, error) {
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
