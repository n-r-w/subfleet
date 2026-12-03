package pi

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"path/filepath"
	"strconv"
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
	envCaller       = "SUBFLEET_CALLER="       // envCaller binds nested callers to the launched role.
	envSessionID    = "SUBFLEET_SESSION_ID="   // envSessionID identifies the global session to the backend.
	envDepth        = "SUBFLEET_DEPTH="        // envDepth propagates incremented launch depth.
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
	cwd string,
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
	binding := common.ProbeExecutable(ctx, path, cwd, backend.Env, compatibility())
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
	}, nil
}

// launchArgs builds role arguments from validated Pi installation and role settings.
func launchArgs(settings session.LaunchSettings) ([]string, error) {
	for _, argument := range settings.Backend.ExtraArgs {
		flag, _, _ := strings.Cut(argument, "=")
		switch flag {
		case argMode, argSessionID:
			return nil, fmt.Errorf("configured Pi extra_args cannot override driver-owned option %q", flag)
		}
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

// Launch commits the native identity before opening the detached RPC process.
func (*Service) Launch(
	ctx context.Context,
	prepared session.PreparedLaunch,
	req session.LaunchRequest,
	events chan<- session.DriverEvent,
) (session.AgentHandle, error) {
	var snapshot launchSnapshot
	if err := json.Unmarshal(prepared.Snapshot, &snapshot); err != nil {
		return nil, fmt.Errorf("decode Pi launch snapshot: %w", err)
	}
	native, err := uuid.NewRandom()
	if err != nil {
		return nil, fmt.Errorf("allocate Pi conversation ID: %w", err)
	}
	command, err := uuid.NewRandom()
	if err != nil {
		return nil, fmt.Errorf("allocate Pi prompt ID: %w", err)
	}
	if bindErr := session.NewBackendBoundEvent(req.Epoch, native.String()).Publish(ctx, events); bindErr != nil {
		return nil, bindErr
	}
	args := append([]string{argSessionID, native.String()}, snapshot.Args...)
	env := []string{envCaller + req.Agent, envSessionID + req.ID, envDepth + strconv.FormatUint(req.Depth, 10)}
	h, spawnErr := startProcess(ctx, snapshot, req, args, env, command.String(), events)
	if h == nil {
		return nil, spawnErr
	}
	return h, spawnErr
}

// appendArg omits an option when its value is not configured.
func appendArg(args []string, name, value string) []string {
	if value == "" {
		return args
	}
	return append(args, name, value)
}
