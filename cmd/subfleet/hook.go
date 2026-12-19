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
	hookclaude "github.com/n-r-w/subfleet/internal/controller/hook/claude"
	hookcodex "github.com/n-r-w/subfleet/internal/controller/hook/codex"
	hookpi "github.com/n-r-w/subfleet/internal/controller/hook/pi"
	"github.com/n-r-w/subfleet/internal/infra/antigravity/checkpoint"
	"github.com/n-r-w/subfleet/internal/infra/hookclient"
	"github.com/n-r-w/subfleet/internal/repository/hookstate"
	"github.com/n-r-w/subfleet/internal/usecase/clienthook"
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

// hookCmd defines the CLI arguments and flags for the hook subcommand.
type hookCmd struct {
	// Client is the orchestrator client name emitting the hook event.
	Client string `arg:"" help:"Orchestrator client name."`
	// Event is the client lifecycle hook event name.
	Event string `arg:"" help:"Client lifecycle hook event."`

	// URL is the running local daemon base URL.
	URL string `help:"${url_help}" default:"${default_url}" short:"u"`
	// StateDir overrides the local hook state directory when non-empty.
	StateDir string `help:"${state_dir_help}" placeholder:"PATH"`
	// ManagedByHooks omits hidden discovery tools from injected hook rules.
	ManagedByHooks bool `help:"${hook_managed_help}"`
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
	if env.ManagedProof().IsSome() {
		// The launcher owns discovery and restoration. Never save the marker as a hook credential.
		_, _ = io.WriteString(rt.stdout, hook.EmptyHookReply)
		return nil
	}
	boundSession, boundSessionErr := env.BridgeSessionID()

	stateDir := strings.TrimSpace(c.StateDir)
	if stateDir == "" {
		if defDir, dirErr := env.DefaultStateDir(); dirErr == nil {
			stateDir = defDir
		}
	}

	runner := clienthook.New(
		hookclient.New(c.URL, 0),
		hookstate.New(stateDir),
		checkpoint.New(),
	)
	hookEnv := hook.Env{
		Stdin:           rt.stdin,
		BoundSession:    boundSession,
		BoundSessionErr: boundSessionErr,
		ManagedByHooks:  c.ManagedByHooks,
	}
	return hook.New(runner, hookantigravity.New(), hookclaude.New(), hookcodex.New(), hookpi.New()).
		RunHook(ctx, c.Client, c.Event, hookEnv, rt.stdout)
}
