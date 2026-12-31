package antigravity

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	configfields "github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
)

// Default Antigravity CLI paths, config keys, and option flags.
const (
	defaultBin        = "agy"
	defaultGeminiDir  = ".gemini"
	defaultConfigDir  = "config"
	defaultAgentsName = "agents"

	agentsDirKey                     = "agents_dir"
	useAgentKey                      = "use_agent"
	modeKey                          = "mode"
	startupRetryMaxAttemptsKey       = "startup_retry_max_attempts"
	startupRetryInitialDelayKey      = "startup_retry_initial_delay_seconds"
	startupRetryMultiplierKey        = "startup_retry_multiplier"
	startupRetryTimeoutKey           = "startup_retry_timeout_seconds"
	verificationRetryMaxAttemptsKey  = "verification_retry_max_attempts"
	verificationRetryInitialDelayKey = "verification_retry_initial_delay_seconds"
	verificationRetryMultiplierKey   = "verification_retry_multiplier"

	agentFlag    = "--agent"
	endOptionsOp = "--"
)

// isForbiddenExtraFlag reports whether flag conflicts with ACP transport or is TUI-only.
func isForbiddenExtraFlag(flag string) bool {
	switch flag {
	case "--stdio",
		"--log-file",
		"--cli_log_file",
		"--resume",
		"--mode",
		"--settings",
		"--worker",
		"--process-per-session",
		"--help",
		"-h",
		"--login",
		"--model",
		"--effort",
		"--print",
		"--conversation",
		"--prompt",
		"-p",
		"--prompt-interactive",
		"-i",
		"-r",
		"--continue",
		"-c":
		return true
	default:
		return false
	}
}

// allowedModes returns the ACP mode values accepted by Antigravity CLI.
func allowedModes() []string {
	return []string{"default", "accept-edits", "auto", "plan"}
}

// startupRetrySettings limits retries before the first prompt when Antigravity's model catalog fails to load.
type startupRetrySettings struct {
	// MaxAttempts caps total session open attempts before giving up.
	MaxAttempts int `json:"max_attempts"`
	// InitialDelaySeconds sets the delay before the first retry.
	InitialDelaySeconds float64 `json:"initial_delay_seconds"`
	// Multiplier scales the retry delay after each failed attempt.
	Multiplier float64 `json:"multiplier"`
	// TimeoutSeconds bounds total startup retry elapsed time and per-delay cap.
	TimeoutSeconds float64 `json:"timeout_seconds"`
}

// defaultStartupRetry returns the default retry bounds for Antigravity ACP model catalog startup failures.
func defaultStartupRetry() startupRetrySettings {
	const (
		attempts            = 4
		initialDelaySeconds = 2
		multiplier          = 2
		timeoutSeconds      = 60
	)
	return startupRetrySettings{
		MaxAttempts:         attempts,
		InitialDelaySeconds: initialDelaySeconds,
		Multiplier:          multiplier,
		TimeoutSeconds:      timeoutSeconds,
	}
}

// validate checks that retry attempt count, backoff multiplier, and durations are valid.
func (s startupRetrySettings) validate() error {
	switch {
	case s.MaxAttempts < 1:
		return fmt.Errorf("%s must be at least 1", startupRetryMaxAttemptsKey)
	case !validPositiveDuration(s.InitialDelaySeconds):
		return fmt.Errorf("%s must be finite, positive, and within duration limits", startupRetryInitialDelayKey)
	case math.IsNaN(s.Multiplier) || math.IsInf(s.Multiplier, 0) || s.Multiplier < 1:
		return fmt.Errorf("%s must be finite and at least 1", startupRetryMultiplierKey)
	case !validPositiveDuration(s.TimeoutSeconds):
		return fmt.Errorf("%s must be finite, positive, and within duration limits", startupRetryTimeoutKey)
	default:
		return nil
	}
}

// seconds converts a configured seconds value to a time.Duration.
func seconds(value float64) time.Duration {
	return time.Duration(value * float64(time.Second))
}

// validPositiveDuration reports whether value is finite, fits in time.Duration, and produces a positive duration.
func validPositiveDuration(value float64) bool {
	const maxDuration = float64(math.MaxInt64) / float64(time.Second)
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value > 0 && value < maxDuration && seconds(value) > 0
}

// decodeStartupRetry consumes Antigravity's startup retry backend keys and validates their values.
func decodeStartupRetry(fields configfields.Fields) (startupRetrySettings, error) {
	opts := defaultStartupRetry()
	if err := errors.Join(
		fields.Read(startupRetryMaxAttemptsKey, &opts.MaxAttempts),
		fields.Read(startupRetryInitialDelayKey, &opts.InitialDelaySeconds),
		fields.Read(startupRetryMultiplierKey, &opts.Multiplier),
		fields.Read(startupRetryTimeoutKey, &opts.TimeoutSeconds),
	); err != nil {
		return startupRetrySettings{}, err
	}
	if err := opts.validate(); err != nil {
		return startupRetrySettings{}, err
	}
	return opts, nil
}

// loadStartupRetry reads and validates retry settings from saved Antigravity backend settings.
func loadStartupRetry(raw []byte) (startupRetrySettings, error) {
	if len(raw) == 0 {
		return startupRetrySettings{}, errors.New("missing Antigravity ACP startup retry settings")
	}
	var settings backendSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		return startupRetrySettings{}, fmt.Errorf("decode Antigravity ACP startup retry settings: %w", err)
	}
	if err := settings.StartupRetry.validate(); err != nil {
		return startupRetrySettings{}, fmt.Errorf("invalid Antigravity ACP startup retry settings: %w", err)
	}
	return settings.StartupRetry, nil
}

// verificationRetrySettings limits in-turn retries after transient Verification Required failures.
type verificationRetrySettings struct {
	// MaxAttempts caps total turn attempts including the initial run.
	MaxAttempts int `json:"max_attempts"`
	// InitialDelaySeconds sets the delay before the first in-turn retry.
	InitialDelaySeconds float64 `json:"initial_delay_seconds"`
	// Multiplier scales the retry delay after each failed attempt.
	Multiplier float64 `json:"multiplier"`
}

// defaultVerificationRetry returns default in-turn retry bounds for transient Verification Required failures.
func defaultVerificationRetry() verificationRetrySettings {
	const (
		attempts            = 3
		initialDelaySeconds = 5
		multiplier          = 2
	)
	return verificationRetrySettings{
		MaxAttempts:         attempts,
		InitialDelaySeconds: initialDelaySeconds,
		Multiplier:          multiplier,
	}
}

// validate checks that verification retry attempt count, initial delay, and multiplier are valid.
func (s verificationRetrySettings) validate() error {
	switch {
	case s.MaxAttempts < 1:
		return fmt.Errorf("%s must be at least 1", verificationRetryMaxAttemptsKey)
	case !validPositiveDuration(s.InitialDelaySeconds):
		return fmt.Errorf("%s must be finite, positive, and within duration limits", verificationRetryInitialDelayKey)
	case math.IsNaN(s.Multiplier) || math.IsInf(s.Multiplier, 0) || s.Multiplier < 1:
		return fmt.Errorf("%s must be finite and at least 1", verificationRetryMultiplierKey)
	default:
		return nil
	}
}

// delay computes the backoff duration before retrying after the 1-based failed attempt.
func (s verificationRetrySettings) delay(attempt int) time.Duration {
	const maxDuration = float64(math.MaxInt64) / float64(time.Second)
	exponent := max(attempt-1, 0)
	scaled := s.InitialDelaySeconds * math.Pow(s.Multiplier, float64(exponent))
	if math.IsNaN(scaled) || math.IsInf(scaled, 0) || scaled >= maxDuration {
		return time.Duration(math.MaxInt64)
	}
	if d := seconds(scaled); d > 0 {
		return d
	}
	return time.Duration(math.MaxInt64)
}

// decodeVerificationRetry consumes Antigravity's verification retry backend keys and validates their values.
func decodeVerificationRetry(fields configfields.Fields) (verificationRetrySettings, error) {
	opts := defaultVerificationRetry()
	if err := errors.Join(
		fields.Read(verificationRetryMaxAttemptsKey, &opts.MaxAttempts),
		fields.Read(verificationRetryInitialDelayKey, &opts.InitialDelaySeconds),
		fields.Read(verificationRetryMultiplierKey, &opts.Multiplier),
	); err != nil {
		return verificationRetrySettings{}, err
	}
	if err := opts.validate(); err != nil {
		return verificationRetrySettings{}, err
	}
	return opts, nil
}

// loadVerificationRetry reads and validates verification retry settings from saved Antigravity backend settings.
func loadVerificationRetry(raw []byte) (verificationRetrySettings, error) {
	if len(raw) == 0 {
		return defaultVerificationRetry(), nil
	}
	var settings backendSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		return verificationRetrySettings{}, fmt.Errorf("decode Antigravity ACP verification retry settings: %w", err)
	}
	if settings.VerificationRetry == (verificationRetrySettings{}) {
		return defaultVerificationRetry(), nil
	}
	if err := settings.VerificationRetry.validate(); err != nil {
		return verificationRetrySettings{}, fmt.Errorf("invalid Antigravity ACP verification retry settings: %w", err)
	}
	return settings.VerificationRetry, nil
}

// backendSettings stores decoded Antigravity ACP backend configuration in LaunchSnapshot.
type backendSettings struct {
	// AgentsDir is the resolved directory holding Antigravity agent definitions.
	AgentsDir string `json:"agents_dir"`
	// StartupRetry configures retries for empty model catalog responses on startup.
	StartupRetry startupRetrySettings `json:"startup_retry"`
	// VerificationRetry configures in-turn retries for transient verification errors.
	VerificationRetry verificationRetrySettings `json:"verification_retry"`
}

// roleSettings stores decoded Antigravity ACP role configuration in LaunchSnapshot.
type roleSettings struct {
	// UseAgent selects an existing native Antigravity agent definition by name.
	UseAgent string `json:"use_agent,omitempty"`
}

// DecodeBackend validates Antigravity ACP backend settings and resolves defaults.
func (*profile) DecodeBackend(fields configfields.Fields, backend policy.Backend) (acp.BackendConfig, error) {
	var agentsDir string
	retry, retryErr := decodeStartupRetry(fields)
	verificationRetry, verificationRetryErr := decodeVerificationRetry(fields)
	if err := errors.Join(
		retryErr,
		verificationRetryErr,
		fields.ReadPath(agentsDirKey, &agentsDir),
		fields.CheckEmpty(),
	); err != nil {
		return acp.BackendConfig{}, err
	}
	if err := validateExtraArgs(backend.ExtraArgs); err != nil {
		return acp.BackendConfig{}, err
	}
	if agentsDir == "" {
		defaultDir, err := defaultAgentsDir()
		if err != nil {
			return acp.BackendConfig{}, err
		}
		agentsDir = defaultDir
	}
	bin := backend.Bin
	if bin == "" {
		bin = defaultBin
	}
	encoded, err := json.Marshal(backendSettings{
		AgentsDir:         agentsDir,
		StartupRetry:      retry,
		VerificationRetry: verificationRetry,
	})
	if err != nil {
		return acp.BackendConfig{}, fmt.Errorf("encode Antigravity ACP backend settings: %w", err)
	}
	return acp.BackendConfig{
		Bin:      bin,
		Settings: encoded,
	}, nil
}

// DecodeAgent validates Antigravity ACP role settings, mode allowlist, and agent-selection conflicts.
func (p *profile) DecodeAgent(
	fields configfields.Fields, agent policy.Agent, backend policy.Backend,
) (mode string, settings []byte, err error) {
	var useAgent string
	if readErr := errors.Join(
		fields.ReadNonempty(useAgentKey, &useAgent),
		fields.ReadNonempty(modeKey, &mode),
		fields.CheckEmpty(),
	); readErr != nil {
		return "", nil, readErr
	}
	hasManagedTools := p.NeedsManagedDefinition(agent.Tools, agent.ExcludeTools)
	if useAgent != "" && (agent.Instructions != "" || agent.InstructionsFile != "" || hasManagedTools) {
		return "", nil, errors.New(
			"use_agent cannot be combined with instructions, instructions_file, tools, or exclude_tools",
		)
	}
	if mode != "" && !slices.Contains(allowedModes(), mode) {
		return "", nil, fmt.Errorf(
			"unsupported Antigravity ACP mode %q (allowed: %s)",
			mode,
			strings.Join(allowedModes(), ", "),
		)
	}
	if (useAgent != "" || hasManagedTools) && hasFlag(backend.ExtraArgs, agentFlag) {
		return "", nil, errors.New(
			"extra_args --agent conflicts with role agent selection (use_agent or tools/exclude_tools)",
		)
	}
	if useAgent != "" {
		settings, err = json.Marshal(roleSettings{UseAgent: useAgent})
		if err != nil {
			return "", nil, fmt.Errorf("encode Antigravity ACP role settings: %w", err)
		}
	}
	return mode, settings, nil
}

// ValidateManaged checks managed orchestrator tool filters against conflicting extra_args --agent flags.
func (*profile) ValidateManaged(choice policy.ManagedOrchestrator, backend policy.Backend) error {
	if (choice.Tools.IsPresent() || choice.ExcludeTools.IsPresent()) && hasFlag(backend.ExtraArgs, agentFlag) {
		return errors.New(
			"extra_args --agent conflicts with managed tool filtering (tools/exclude_tools)",
		)
	}
	return nil
}

// SavedSelections extracts original backend agent, model, and thinking selections from a snapshot without I/O.
func (*profile) SavedSelections(snapshot acp.LaunchSnapshot) driver.LaunchSelection {
	backendAgent := ""
	if snapshot.ManagedAgent == "" {
		opts := decodeRoleSettings(snapshot.RoleSettings)
		backendAgent = opts.UseAgent
		if backendAgent == "" {
			backendAgent = extractFlagSelector(snapshot.ExtraArgs, agentFlag)
		}
	}
	return driver.LaunchSelection{
		BackendAgent: backendAgent,
		Model:        snapshot.Model,
		Thinking:     snapshot.Thinking,
	}
}

// NeedsManagedDefinition reports whether configured tool filters require a materialized Antigravity .md definition.
func (*profile) NeedsManagedDefinition(tools, excludeTools []string) bool {
	return tools != nil || excludeTools != nil
}

// AgentsDir returns the resolved Antigravity agents directory from opaque backend settings.
func (*profile) AgentsDir(raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", errors.New("missing Antigravity ACP backend settings")
	}
	var cfg backendSettings
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return "", fmt.Errorf("decode Antigravity ACP backend settings: %w", err)
	}
	if cfg.AgentsDir == "" {
		return "", errors.New("antigravity ACP backend settings have empty agents_dir")
	}
	return cfg.AgentsDir, nil
}

// AgentNames returns native Antigravity agent names referenced by role settings or extra_args.
func (*profile) AgentNames(rawRole []byte, extraArgs []string) []string {
	var names []string
	if useAgent := decodeRoleSettings(rawRole).UseAgent; useAgent != "" {
		names = append(names, useAgent)
	}
	if argAgent := extractFlagSelector(extraArgs, agentFlag); argAgent != "" && !slices.Contains(names, argAgent) {
		names = append(names, argAgent)
	}
	return names
}

// defaultAgentsDir resolves "~/.gemini/config/agents" using the current user's home directory.
func defaultAgentsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve default Antigravity agents_dir: %w", err)
	}
	return filepath.Join(home, defaultGeminiDir, defaultConfigDir, defaultAgentsName), nil
}

// validateExtraArgs rejects transport-conflicting and TUI-only flags in backend extra_args.
func validateExtraArgs(extraArgs []string) error {
	for _, arg := range extraArgs {
		if arg == endOptionsOp {
			return nil
		}
		flag, _, _ := strings.Cut(arg, "=")
		if isForbiddenExtraFlag(flag) {
			return fmt.Errorf("extra_args flag %q is not allowed for Antigravity ACP", flag)
		}
	}
	return nil
}

// hasFlag reports whether extraArgs contains flag before the "--" option delimiter.
func hasFlag(extraArgs []string, target string) bool {
	for _, arg := range extraArgs {
		if arg == endOptionsOp {
			return false
		}
		flag, _, _ := strings.Cut(arg, "=")
		if flag == target {
			return true
		}
	}
	return false
}

// extractFlagSelector parses an unambiguous flag value from extraArgs using common.Operands.
func extractFlagSelector(extraArgs []string, target string) string {
	var sel common.Selector
	for flag, op := range common.Operands(extraArgs, func(f string) common.OperandMode {
		if f == target {
			return common.NonFlagOperand
		}
		return common.NoOperand
	}) {
		if flag == target {
			sel.Add(op.SelectorValue(true))
		}
	}
	return sel.Value()
}

// decodeRoleSettings unmarshals optional opaque Antigravity role settings.
func decodeRoleSettings(raw []byte) roleSettings {
	if len(raw) == 0 {
		return roleSettings{UseAgent: ""}
	}
	var opts roleSettings
	if err := json.Unmarshal(raw, &opts); err != nil {
		return roleSettings{UseAgent: ""}
	}
	return opts
}
