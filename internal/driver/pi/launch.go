package pi

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/n-r-w/subfleet-go/internal/domain/driver"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

const (
	argMode         = "--mode"                 // argMode selects the native protocol.
	rpcMode         = "rpc"                    // rpcMode enables Pi's JSONL interface.
	argApprove      = "--approve"              // argApprove lets the configured Pi role run without a terminal.
	argFork         = "--fork"                 // argFork creates a transcript from a source conversation.
	argEndOptions   = "--"                     // argEndOptions makes the remaining Pi arguments positional.
	argSessionID    = "--session-id"           // argSessionID supplies the reserved conversation ID.
	argSessionDir   = "--session-dir"          // argSessionDir selects native state storage.
	argModel        = "--model"                // argModel selects the configured model.
	argThinking     = "--thinking"             // argThinking selects the configured thinking level.
	argTools        = "--tools"                // argTools selects the allowed tools.
	argExcludeTools = "--exclude-tools"        // argExcludeTools selects the excluded tools.
	argSubagent     = "--subagent"             // argSubagent selects a named native agent.
	argAppendPrompt = "--append-system-prompt" // argAppendPrompt adds role instructions.
	argSystemPrompt = "--system-prompt"        // argSystemPrompt replaces native system instructions.
	listSeparator   = ","                      // listSeparator delimits CLI tool names.
)

// launchSnapshot contains the exact executable, arguments and overrides of one Pi launch.
type launchSnapshot struct {
	Executable string            `json:"executable"`
	Args       []string          `json:"args"`
	Env        map[string]string `json:"env"`
}

// PrepareLaunch resolves the configured executable and captures the launch configuration without spawning RPC.
func (*Service) PrepareLaunch(
	ctx context.Context,
	settings session.LaunchSettings,
	physicalCWD string,
) (session.PreparedLaunch, error) {
	arguments, err := launchArgs(settings)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	backend := settings.Backend
	path, err := common.LookPath(backend.Bin, backend.Env)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return session.PreparedLaunch{}, fmt.Errorf("resolve Pi executable: %w", err)
	}
	binding := common.ProbeExecutable(ctx, path, physicalCWD, backend.Env, compatibility())
	if binding.Failure != nil {
		return session.PreparedLaunch{}, binding.Failure
	}
	snapshot, err := json.Marshal(launchSnapshot{Executable: path, Args: arguments, Env: backend.Env})
	if err != nil {
		return session.PreparedLaunch{}, fmt.Errorf("encode Pi launch: %w", err)
	}
	return session.PreparedLaunch{
		Driver:           driver.PiRPC,
		HandlerID:        binding.HandlerID,
		InstalledVersion: binding.Version,
		Snapshot:         snapshot,
		ManagedAgent:     "",
	}, nil
}

// validateExtraArgs protects the protocol and conversation identity from authored overrides.
func validateExtraArgs(args []string) error {
	for _, argument := range args {
		flag, _, _ := strings.Cut(argument, "=")
		switch flag {
		case argMode, argSessionID:
			return fmt.Errorf("configured Pi extra_args cannot override driver-owned option %q", flag)
		}
	}
	return nil
}

// launchArgs builds role arguments from validated Pi installation and role settings.
func launchArgs(settings session.LaunchSettings) ([]string, error) {
	if err := validateExtraArgs(settings.Backend.ExtraArgs); err != nil {
		return nil, err
	}
	var backend backendSettings
	if err := json.Unmarshal(settings.Backend.Settings, &backend); err != nil {
		return nil, fmt.Errorf("decode Pi installation settings: %w", err)
	}
	var options agentSettings
	role := settings.Role
	if err := json.Unmarshal(role.Settings, &options); err != nil {
		return nil, fmt.Errorf("decode Pi role settings: %w", err)
	}
	args := []string{argMode, rpcMode, argApprove}
	args = appendArg(args, argSessionDir, cmp.Or(options.SessionDir, backend.SessionDir))
	args = appendArg(args, argModel, role.Model)
	args = appendArg(args, argThinking, role.Thinking)
	args = appendArg(args, argTools, strings.Join(role.Tools, listSeparator))
	args = appendArg(args, argExcludeTools, strings.Join(role.ExcludeTools, listSeparator))
	args = appendArg(args, argSubagent, options.UseAgent)
	promptFlag := argAppendPrompt
	if options.ReplaceSystemPrompt {
		promptFlag = argSystemPrompt
	}
	args = appendArg(args, promptFlag, cmp.Or(role.InstructionsFile, role.Instructions))
	return append(args, settings.Backend.ExtraArgs...), nil
}

// PrepareResume reprobes the saved executable without selecting current role options.
func (*Service) PrepareResume(
	ctx context.Context,
	saved session.PreparedLaunch,
	physicalCWD string,
) (session.PreparedLaunch, error) {
	snapshot, err := decodeLaunch(saved)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	binding := common.ProbeExecutable(ctx, snapshot.Executable, physicalCWD, snapshot.Env, compatibility())
	if binding.Failure != nil {
		return session.PreparedLaunch{}, binding.Failure
	}
	saved.HandlerID, saved.InstalledVersion = binding.HandlerID, binding.Version
	return saved, nil
}

// ValidateSaved checks the persisted Pi launch without probing or starting the executable.
func (*Service) ValidateSaved(saved session.PreparedLaunch) error {
	_, err := decodeLaunch(saved)
	return errors.Join(err, compatibility().ValidateBinding(saved.HandlerID, saved.InstalledVersion))
}

// decodeLaunch checks saved runtime data independently of the current YAML configuration.
func decodeLaunch(prepared session.PreparedLaunch) (launchSnapshot, error) {
	var snapshot launchSnapshot
	if err := json.Unmarshal(prepared.Snapshot, &snapshot); err != nil {
		return launchSnapshot{}, fmt.Errorf("decode Pi launch snapshot: %w", err)
	}
	if !filepath.IsAbs(snapshot.Executable) {
		return launchSnapshot{}, fmt.Errorf("invalid saved Pi executable %q", snapshot.Executable)
	}
	return snapshot, nil
}

// Launch opens the saved conversation or commits a new native identity before spawning.
func (*Service) Launch(
	ctx context.Context,
	prepared session.PreparedLaunch,
	req session.LaunchRequest,
	events chan<- session.DriverEvent,
) (session.AgentHandle, error) {
	snapshot, err := decodeLaunch(prepared)
	if err != nil {
		return nil, err
	}
	native := req.BackendID
	if native == "" {
		id, idErr := uuid.NewRandom()
		if idErr != nil {
			return nil, fmt.Errorf("allocate Pi conversation ID: %w", idErr)
		}
		native = id.String()
		if bindErr := session.NewBackendBoundEvent(req.Epoch, native).Publish(ctx, events); bindErr != nil {
			return nil, bindErr
		}
	} else if validateErr := uuid.Validate(native); validateErr != nil {
		return nil, fmt.Errorf("invalid saved Pi conversation ID %q: %w", native, validateErr)
	}
	args := snapshot.argv(native, req.BackendID != "")
	h, spawnErr := startProcess(ctx, snapshot, req, args, events)
	if h == nil {
		return nil, spawnErr
	}
	return h, spawnErr
}

// argv selects an existing Pi conversation on cold launch without changing the saved snapshot.
func (s launchSnapshot) argv(id string, cold bool) []string {
	var reopened []string
scan:
	for i := 0; cold && i+1 < len(s.Args); i++ {
		switch s.Args[i] {
		case argEndOptions:
			break scan
		case argFork:
			if reopened == nil {
				reopened = slices.Clone(s.Args)
			}
			// An in-place selector replacement keeps adjacent extension flags from consuming a new value.
			reopened[i], reopened[i+1] = argSessionID, id
			i++
		default:
			if consumesPiLiteral(s.Args[i]) {
				i++
			}
		}
	}
	if reopened != nil {
		return reopened
	}
	return append([]string{argSessionID, id}, s.Args...)
}

// consumesPiLiteral identifies Pi 1.7.0 options that can take --fork or -- as their value.
func consumesPiLiteral(arg string) bool {
	// Other native options and extension flags cannot consume either token.
	const (
		provider          = "--provider"
		apiKey            = "--api-key"
		name              = "--name"
		shortName         = "-n"
		sessionPath       = "--session"
		models            = "--models"
		shortTools        = "-t"
		shortExcludeTools = "-xt"
		exportPath        = "--export"
		extension         = "--extension"
		shortExtension    = "-e"
		skill             = "--skill"
		promptTemplate    = "--prompt-template"
		theme             = "--theme"
	)
	switch arg {
	case provider, argModel, apiKey, argSystemPrompt, argAppendPrompt, name, shortName,
		sessionPath, argSessionID, argSessionDir, models, argTools, shortTools,
		argExcludeTools, shortExcludeTools, argThinking, exportPath, extension, shortExtension, skill, promptTemplate, theme:
		return true
	default:
		return false
	}
}

// appendArg omits an option when its value is not configured.
func appendArg(args []string, name, value string) []string {
	if value == "" {
		return args
	}
	return append(args, name, value)
}
