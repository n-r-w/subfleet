package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/alecthomas/kong"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/controller/hook"
	hookantigravity "github.com/n-r-w/subfleet/internal/controller/hook/antigravity"
	hookcodex "github.com/n-r-w/subfleet/internal/controller/hook/codex"
)

const (
	// hookCommand processes one orchestrator client lifecycle hook event.
	hookCommand = "hook"

	// hookRequiredArgs is the number of required positional arguments (<client> <event>) for hook.
	hookRequiredArgs = 2

	// stateDirFlagDescription describes the state directory override for hook.
	stateDirFlagDescription = "Override the local hook state directory."

	// hookManagedByHooksFlagDescription explains omitting hidden discovery tools from injected hook rules.
	hookManagedByHooksFlagDescription = "Omit hidden discovery tools (init, subagent_list, workflow_list) from hook rules."
)

type hookCmd struct {
	Client string `arg:"" help:"Orchestrator client name."`
	Event  string `arg:"" help:"Client lifecycle hook event."`

	URL            string `help:"${url_help}"          default:"${default_url}" short:"u"`
	StateDir       string `help:"${state_dir_help}"                                       placeholder:"PATH"`
	ManagedByHooks bool   `help:"${hook_managed_help}"`
}

// hookShouldFailOpen reports whether a parse error occurred after parsing hook <client> <event>.
func hookShouldFailOpen(err error) bool {
	var parseErr *kong.ParseError
	if !errors.As(err, &parseErr) || parseErr.Context == nil {
		return false
	}
	selected := parseErr.Context.Selected()
	if selected == nil || selected.Name != hookCommand {
		return false
	}
	positionalCount := 0
	for _, elem := range parseErr.Context.Path {
		if elem.Positional != nil {
			positionalCount++
		}
	}
	return positionalCount >= hookRequiredArgs
}

// Run executes a client hook with strict fail-open semantics.
func (c *hookCmd) Run(ctx context.Context, rt *cliRuntime) error {
	boundSession, err := env.BridgeSessionID()
	if err != nil {
		_, _ = io.WriteString(rt.stdout, hook.EmptyHookReply)
		//nolint:nilerr // Hooks fail open with {} on malformed session binding.
		return nil
	}

	stateDir := strings.TrimSpace(c.StateDir)
	if stateDir == "" {
		if defDir, dirErr := env.DefaultStateDir(); dirErr == nil {
			stateDir = defDir
		}
	}

	hookEnv := hook.Env{
		Stdin:          rt.stdin,
		BoundSession:   boundSession,
		Daemon:         hook.NewDaemon(c.URL, 0),
		Store:          hook.NewStateStore(stateDir),
		ManagedByHooks: c.ManagedByHooks,
	}
	return hook.NewRegistry(hookantigravity.New(), hookcodex.New()).RunHook(ctx, c.Client, c.Event, hookEnv, rt.stdout)
}
