package launch

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// extensionSource holds the embedded JavaScript bridge loaded into managed Pi sessions.
//
//go:embed managed_extension.js
var extensionSource string

// coordinatorSource is the pinned, standalone Pi background coordinator.
//
//go:embed rpc_coordinator.js
var coordinatorSource string

// delegationSource adapts the built-in Pi MCP tool registrations.
//
//go:embed managed_delegation.js
var delegationSource string

// Managed Pi CLI flags, builtin extension names, and private bootstrap file names.
const (
	argNoExtensions      = "--no-extensions"
	builtinCodemode      = "builtin:codemode"
	builtinToolSearch    = "builtin:tool-search"
	argNoMCP             = "--no-mcp"
	argNoApprove         = "--no-approve"
	shortNoApprove       = "-na"
	argNoSession         = "--no-session"
	argResume            = "--resume"
	shortResume          = "-r"
	argContinue          = "--continue"
	shortContinue        = "-c"
	extensionFile        = "subfleet.js"
	coordinatorFile      = "rpc_coordinator.js"
	delegationFile       = "managed_delegation.js"
	wakeCommandPrefix    = "subfleet-wake-"
	guidanceFile         = "guidance"
	privateFileMode      = 0o600
	ManagedBridgeTimeout = 3600 * time.Second
)

// Extension owns the private, per-handle bootstrap files. Its native ID is provisional until acceptance.
type Extension struct {
	ID           string // Provisional native session UUID until accepted.
	Nonce        string // Per-launch readiness nonce echoed by the extension.
	WakeCommand  string // Reserved invocation name for this launch.
	dir          string // Temporary directory containing bootstrap and guidance files.
	instructions string // Frozen role instructions prepended during guidance refreshes.
}

// Close removes launch-only artifacts after the peer exits.
func (e Extension) Close() error { return os.RemoveAll(e.dir) }

// Refresh replaces the workflow section, not the operator's prompt or the frozen instructions.
func (e Extension) Refresh(guidance string) error {
	if e.instructions != "" {
		guidance = e.instructions + "\n\n" + guidance
	}
	return os.WriteFile(filepath.Join(e.dir, guidanceFile), []byte(guidance), privateFileMode)
}

// validateManaged validates the open request and rejects flags that conflict with managed startup.
func validateManaged(open uc.ManagedOpen, args []string) error {
	if err := open.Validate(); err != nil {
		return err
	}
	for _, flag := range optionFlags(args) {
		switch flag {
		case argExtension, shortExtension, argNoMCP, argNoApprove, shortNoApprove, argNoSession, sessionPath,
			argResume, shortResume, argContinue, shortContinue, ArgFork, ArgEndOptions:
			return fmt.Errorf("configured Pi option %q conflicts with managed startup", flag)
		}
	}
	return nil
}

// StartManaged loads the private MCP bootstrap, built-in tool discovery, and the selected local extensions.
func StartManaged(ctx context.Context, snapshot Snapshot, open uc.ManagedOpen, events chan<- uc.DriverEvent,
	buildArgs func(Snapshot, string, bool) []string,
) (*proc.Process, Extension, error) {
	if err := validateManaged(open, snapshot.ExtraArgs); err != nil {
		return nil, Extension{}, err
	}
	req := open.Request
	id := req.BackendID
	if id == "" {
		fresh, err := uuid.NewRandom()
		if err != nil {
			return nil, Extension{}, err
		}
		id = fresh.String()
	} else if err := uuid.Validate(id); err != nil {
		return nil, Extension{}, fmt.Errorf("invalid saved Pi session ID: %w", err)
	}
	dir, err := os.MkdirTemp("", "subfleet-pi-*")
	if err != nil {
		return nil, Extension{}, err
	}
	ext := Extension{
		ID:           id,
		Nonce:        rand.Text(),
		WakeCommand:  wakeCommandPrefix + strings.ToLower(rand.Text()),
		dir:          dir,
		instructions: snapshot.Instructions,
	}
	// Never put guidance on argv; enforce managed tool filters in the extension so CLI --tools
	// does not deactivate required direct MCP bridge tools before qualification.
	cliSnapshot := snapshot
	cliSnapshot.Instructions = ""
	cliSnapshot.HasTools = false
	cliSnapshot.Tools = nil
	cliSnapshot.ExcludeTools = nil
	args := buildArgs(cliSnapshot, id, req.BackendID != "")
	var restoreBranch bool
	if req.BackendID != "" {
		args, restoreBranch = restoreSelection(args)
	}
	if err = ext.install(snapshot, open, restoreBranch); err != nil {
		return nil, Extension{}, errors.Join(err, ext.Close())
	}
	args = append(args, argNoExtensions, argExtension, builtinCodemode, argExtension, builtinToolSearch,
		argExtension, filepath.Join(dir, extensionFile))
	for _, path := range snapshot.ManagedExtensions {
		args = append(args, argExtension, path)
	}
	if err = uc.NewBarrierEvent(uc.PrepareEffect, req.Epoch).Publish(ctx, events); err != nil {
		return nil, Extension{}, errors.Join(err, ext.Close())
	}
	const name, protocol = "Pi", "RPC"
	process, err := proc.StartProcess(
		ctx, name, protocol, snapshot.Executable, req.PhysicalCWD, args, snapshot.Env, proc.ManagedEnv(open.Proof),
	)
	if process == nil {
		return nil, Extension{}, errors.Join(err, ext.Close())
	}
	return process, ext, err
}

// restoreSelection strips thinking and conditionally model/provider flags on cold resume.
// Pi normally restores its own selection. An inline key requires the original
// CLI model/provider pair; restore the branch selection over RPC in that case.
func restoreSelection(args []string) ([]string, bool) {
	inline := false
	for i := range optionFlags(args) {
		if args[i] == argAPIKey {
			inline = i+1 < len(args) && args[i+1] != ""
		}
	}
	const flagAndValue = 2
	kept, start := args[:0], 0
	for i := range optionFlags(args) {
		switch args[i] {
		case ArgProvider, ArgModel:
			if inline {
				continue
			}
			fallthrough
		case ArgThinking:
			kept = append(kept, args[start:i]...)
			start = min(i+flagAndValue, len(args))
		}
	}
	return append(kept, args[start:]...), inline
}

// install writes the initial guidance file and configured extension module into the temp directory.
func (e Extension) install(snapshot Snapshot, open uc.ManagedOpen, restoreBranch bool) error {
	exe, args, err := proc.ManagedBridge(open.DaemonURL)
	if err != nil {
		return err
	}
	path := filepath.Join(e.dir, guidanceFile)
	if writeErr := os.WriteFile(path, []byte(open.Guidance), privateFileMode); writeErr != nil {
		return writeErr
	}
	for name, source := range map[string]string{coordinatorFile: coordinatorSource, delegationFile: delegationSource} {
		if writeErr := os.WriteFile(filepath.Join(e.dir, name), []byte(source), privateFileMode); writeErr != nil {
			return writeErr
		}
	}
	config, err := json.Marshal(map[string]any{
		"command": exe, "args": args,
		"proofEnv": env.ManagedProofEnv, "nonce": e.Nonce, "guidance": path,
		"wakeCommand":   e.WakeCommand,
		"restoreBranch": restoreBranch,
		"timeout":       ManagedBridgeTimeout.Seconds(),
		"hasTools":      snapshot.HasTools,
		"tools":         snapshot.Tools,
		"excludeTools":  snapshot.ExcludeTools,
	})
	if err != nil {
		return err
	}
	const module = "const config = %s;\n%s"
	source := fmt.Appendf(nil, module, config, extensionSource)
	return os.WriteFile(filepath.Join(e.dir, extensionFile), source, privateFileMode)
}
