// Package launch implements Pi CLI argument validation, argv construction, and RPC stdio startup.
package launch

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"iter"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Pi CLI flag constants and delimiters.
const (
	argMode         = "--mode"                 // argMode selects the native protocol.
	rpcMode         = "rpc"                    // rpcMode enables Pi's JSONL interface.
	argApprove      = "--approve"              // argApprove lets the configured Pi role run without a terminal.
	ArgFork         = "--fork"                 // ArgFork creates a transcript from a source conversation.
	ArgEndOptions   = "--"                     // ArgEndOptions makes the remaining Pi arguments positional.
	argExtension    = "--extension"            // argExtension loads a Pi extension module.
	shortExtension  = "-e"                     // shortExtension is the short form of argExtension.
	sessionPath     = "--session"              // sessionPath selects an explicit session file path.
	ArgSessionID    = "--session-id"           // ArgSessionID supplies the reserved conversation ID.
	argSessionDir   = "--session-dir"          // argSessionDir selects native state storage.
	ArgModel        = common.ModelFlag         // ArgModel selects the configured model.
	ArgProvider     = "--provider"             // ArgProvider selects the model provider separately from the model.
	ArgThinking     = "--thinking"             // ArgThinking selects the configured thinking level.
	argAPIKey       = "--api-key"              // argAPIKey binds an inline key to the CLI model provider.
	argTools        = "--tools"                // argTools selects the allowed tools.
	argExcludeTools = "--exclude-tools"        // argExcludeTools selects the excluded tools.
	argExport       = "--export"               // argExport writes a one-shot HTML transcript.
	ArgSubagent     = "--subagent"             // ArgSubagent selects a named native agent.
	ArgAppendPrompt = "--append-system-prompt" // ArgAppendPrompt selects an explicit instruction addendum.
	argSystemPrompt = "--system-prompt"        // argSystemPrompt replaces native system instructions.
	listSeparator   = ","                      // listSeparator delimits CLI tool names.
)

// Snapshot stores the executable and immutable structured settings of one Pi launch.
type Snapshot struct {
	Executable          string            `json:"executable"`            // Absolute path to the Pi binary.
	ExtraArgs           []string          `json:"extra_args"`            // Validated user-supplied CLI flags.
	Env                 map[string]string `json:"env"`                   // Additional environment variables.
	SessionDir          string            `json:"session_dir"`           // Native session storage directory.
	Model               string            `json:"model"`                 // Configured model identifier.
	Thinking            string            `json:"thinking"`              // Configured thinking level.
	HasTools            bool              `json:"has_tools,omitempty"`   // True when Tools holds an explicit allowlist.
	Tools               []string          `json:"tools"`                 // Explicitly allowed tool names.
	ExcludeTools        []string          `json:"exclude_tools"`         // Explicitly excluded tool names.
	UseAgent            string            `json:"use_agent"`             // Optional named Pi subagent.
	Instructions        string            `json:"instructions"`          // Resolved role instructions text.
	InstructionsFile    string            `json:"instructions_file"`     // File-backed prompt in saved launches.
	ReplaceSystemPrompt bool              `json:"replace_system_prompt"` // Replaces native system prompt when true.

	// ManagedExtensions lists local paths loaded only by managed chats.
	ManagedExtensions []string `json:"managed_extensions,omitempty"`
}

// DecodeSnapshot checks saved runtime data independently of the current YAML configuration.
func DecodeSnapshot(data []byte) (Snapshot, error) {
	var snapshot Snapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return Snapshot{}, fmt.Errorf("decode Pi launch snapshot: %w", err)
	}
	if !filepath.IsAbs(snapshot.Executable) {
		return Snapshot{}, fmt.Errorf("invalid saved Pi executable %q", snapshot.Executable)
	}
	return snapshot, nil
}

// ValidateExtraArgs protects the protocol and conversation identity from authored overrides.
func ValidateExtraArgs(args []string) error {
	for _, flag := range optionFlags(args) {
		switch flag {
		case argMode, ArgSessionID:
			return fmt.Errorf("configured Pi extra_args cannot override driver-owned option %q", flag)
		}
	}
	return nil
}

// BuildArgs renders CLI arguments from the structured snapshot for initial launch or cold resume.
func BuildArgs(snapshot Snapshot, id string, cold bool) []string {
	args := []string{argMode, rpcMode, argApprove}
	args = appendArg(args, argSessionDir, snapshot.SessionDir)
	args = appendArg(args, ArgModel, snapshot.Model)
	args = appendArg(args, ArgThinking, snapshot.Thinking)
	args = appendArg(args, argTools, strings.Join(snapshot.Tools, listSeparator))
	args = appendArg(args, argExcludeTools, strings.Join(snapshot.ExcludeTools, listSeparator))
	args = appendArg(args, ArgSubagent, snapshot.UseAgent)
	promptFlag := ArgAppendPrompt
	if snapshot.ReplaceSystemPrompt {
		promptFlag = argSystemPrompt
	}
	args = appendArg(args, promptFlag, cmp.Or(snapshot.InstructionsFile, snapshot.Instructions))
	args = append(args, snapshot.ExtraArgs...)
	return applySessionSelector(args, id, cold)
}

// resolveSessionID allocates a provisional identity or validates the saved native ID.
func resolveSessionID(backendID string) (id string, created bool, err error) {
	if backendID != "" {
		if validateErr := uuid.Validate(backendID); validateErr != nil {
			return "", false, fmt.Errorf("invalid saved Pi conversation ID %q: %w", backendID, validateErr)
		}
		return backendID, false, nil
	}
	fresh, err := uuid.NewRandom()
	if err != nil {
		return "", false, fmt.Errorf("allocate Pi conversation ID: %w", err)
	}
	return fresh.String(), true, nil
}

// StartProcess binds or validates the native UUID conversation ID and starts the Pi RPC process.
func StartProcess(
	ctx context.Context,
	snapshot Snapshot,
	req executionuc.LaunchRequest,
	events chan<- executionuc.DriverEvent,
	buildArgs func(Snapshot, string, bool) []string,
) (*proc.Process, error) {
	native, created, err := resolveSessionID(req.BackendID)
	if err != nil {
		return nil, err
	}
	if created {
		bound := executionuc.NewBackendBoundEvent(req.Epoch, native).ForAttempt(req.AttemptID)
		if bindErr := bound.Publish(ctx, events); bindErr != nil {
			return nil, bindErr
		}
	}
	args := buildArgs(snapshot, native, !created)
	spawn := executionuc.NewBarrierEvent(executionuc.PrepareEffect, req.Epoch).ForAttempt(req.AttemptID)
	if spawnErr := spawn.Publish(ctx, events); spawnErr != nil {
		return nil, spawnErr
	}
	const name, protocol = "Pi", "RPC"
	return proc.StartProcess(
		ctx,
		name,
		protocol,
		snapshot.Executable,
		req.PhysicalCWD,
		args,
		snapshot.Env,
		proc.AgentEnv(req.Agent, req.ID, req.Depth),
	)
}

// optionFlags skips separate literal operands but exposes the delimiter to managed validation.
func optionFlags(args []string) iter.Seq2[int, string] {
	return func(yield func(int, string) bool) {
		for i := 0; i < len(args); i++ {
			flag, _, attached := strings.Cut(args[i], "=")
			if !yield(i, flag) || args[i] == ArgEndOptions {
				return
			}
			if !attached && ConsumesLiteral(flag) {
				i++
			}
		}
	}
}

// ConsumesLiteral identifies Pi 1.7.0 options that can take --fork or -- as their value.
func ConsumesLiteral(arg string) bool {
	// Other native options and extension flags cannot consume either token.
	const (
		name              = "--name"
		shortName         = "-n"
		models            = "--models"
		shortTools        = "-t"
		shortExcludeTools = "-xt"
		skill             = "--skill"
		promptTemplate    = "--prompt-template"
		theme             = "--theme"
	)
	switch arg {
	case ArgProvider, ArgModel, argAPIKey, argSystemPrompt, ArgAppendPrompt, name, shortName,
		sessionPath, ArgSessionID, ArgFork, argSessionDir, models, argTools, shortTools,
		argExcludeTools, shortExcludeTools, ArgThinking, argExport, argExtension, shortExtension,
		skill, promptTemplate, theme:
		return true
	default:
		return false
	}
}

// applySessionSelector selects an existing Pi conversation on cold launch without changing the saved snapshot.
func applySessionSelector(args []string, id string, cold bool) []string {
	var reopened []string
	if cold {
		for i := range optionFlags(args) {
			if args[i] != ArgFork || i+1 == len(args) {
				continue
			}
			if reopened == nil {
				reopened = slices.Clone(args)
			}
			// An in-place selector replacement keeps adjacent extension flags from consuming a new value.
			reopened[i], reopened[i+1] = ArgSessionID, id
		}
	}
	if reopened != nil {
		return reopened
	}
	return append([]string{ArgSessionID, id}, args...)
}

// appendArg omits an option when its value is not configured.
func appendArg(args []string, name, value string) []string {
	if value == "" {
		return args
	}
	return append(args, name, value)
}
