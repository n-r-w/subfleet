// Package launch owns Codex launch snapshots, argument validation, environment setup, and app-server startup.
package launch

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

const (
	// WorkspaceWrite allows writes in the project workspace.
	WorkspaceWrite = "workspace-write"
	// ReadOnly disables writes.
	ReadOnly = "read-only"
	// FullAccess selects the configured unrestricted native mode.
	FullAccess = "danger-full-access"
)

// shortConfig and longConfig match Codex's -c and --config override flags.
const (
	shortConfig = "-c"
	longConfig  = "--config"
)

// HomeEnv selects the Codex user directory for both version probes and launches.
const HomeEnv = "CODEX_HOME"

// BackendSettings stores the native Codex directory selected for this installation.
type BackendSettings struct {
	Home string `json:"codex_home"`
}

// AgentSettings stores the Codex sandbox mode selected for a role.
type AgentSettings struct {
	Mode string `json:"mode"`
}

// Snapshot keeps the executable and the immutable settings for native continuation.
type Snapshot struct {
	Executable   string            `json:"executable"`
	ExtraArgs    []string          `json:"extra_args"`
	Env          map[string]string `json:"env"`
	Mode         string            `json:"mode"`
	Model        string            `json:"model"`
	Effort       string            `json:"effort"`
	Instructions string            `json:"instructions"`
}

// Env applies the configured Codex home to both the probe and the app-server.
func Env(backend config.Backend) (map[string]string, error) {
	var options BackendSettings
	if err := json.Unmarshal(backend.Settings, &options); err != nil {
		return nil, fmt.Errorf("read Codex backend options: %w", err)
	}
	if options.Home == "" {
		return backend.Env, nil
	}
	env := make(map[string]string, len(backend.Env)+1)
	maps.Copy(env, backend.Env)
	env[HomeEnv] = options.Home
	return env, nil
}

// Capture resolves the selected role and installation without speaking to the native thread.
func Capture(settings executionuc.LaunchSettings) (Snapshot, error) {
	env, err := Env(settings.Backend)
	if err != nil {
		return Snapshot{}, err
	}
	executable, err := compat.LookPath(settings.Backend.Bin, env)
	if err != nil {
		return Snapshot{}, err
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		return Snapshot{}, fmt.Errorf("resolve Codex executable: %w", err)
	}
	role := settings.Role
	var options AgentSettings
	if decodeErr := json.Unmarshal(role.Settings, &options); decodeErr != nil {
		return Snapshot{}, fmt.Errorf("read Codex role settings: %w", decodeErr)
	}
	instructions, err := common.ReadInstructions(role.Instructions, role.InstructionsFile)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read Codex instructions: %w", err)
	}
	return Snapshot{
		Executable:   executable,
		ExtraArgs:    settings.Backend.ExtraArgs,
		Env:          env,
		Mode:         options.Mode,
		Model:        role.Model,
		Effort:       role.Thinking,
		Instructions: instructions,
	}, nil
}

// Decode validates saved runtime data without interpreting it as authored YAML.
func Decode(prepared executionuc.PreparedLaunch) (Snapshot, error) {
	var snapshot Snapshot
	if err := json.Unmarshal(prepared.Snapshot, &snapshot); err != nil {
		return Snapshot{}, fmt.Errorf("decode Codex launch snapshot: %w", err)
	}
	if !filepath.IsAbs(snapshot.Executable) {
		return Snapshot{}, fmt.Errorf("invalid saved Codex executable %q", snapshot.Executable)
	}
	switch snapshot.Mode {
	case ReadOnly, WorkspaceWrite, FullAccess:
	default:
		return Snapshot{}, fmt.Errorf("invalid saved Codex sandbox mode %q", snapshot.Mode)
	}
	return snapshot, nil
}

// StartAppServer starts the Codex stdio app-server subprocess.
func StartAppServer(ctx context.Context, snapshot Snapshot, req executionuc.LaunchRequest) (*proc.Process, error) {
	const name, appServer, stdio = "Codex", "app-server", "--stdio"
	args := append(append([]string(nil), snapshot.ExtraArgs...), appServer, stdio)
	return proc.StartProcess(
		ctx,
		name,
		appServer,
		snapshot.Executable,
		req.PhysicalCWD,
		args,
		snapshot.Env,
		proc.AgentEnv(req.Agent, req.ID, req.Depth),
	)
}

// ValidateExtraArgs protects the driver-owned transport and the configured role policy.
func ValidateExtraArgs(args []string) error {
	const conflict = "cannot override driver-owned Codex option %q with extra_args"
	for i := 0; i < len(args); i++ {
		arg := args[i]
		flag, _, _ := strings.Cut(arg, "=")
		switch flag {
		case "--", "--remote", "--remote-auth-token-env", "--listen", "--stdio", "app-server",
			"--profile", "--help", "-h", "--version", "-V", "--sandbox", "--ask-for-approval", "--full-auto",
			"--dangerously-bypass-approvals-and-sandbox":
			return fmt.Errorf(conflict, flag)
		}
		if slices.ContainsFunc([]string{"-p", "-s", "-a"}, func(short string) bool {
			return !strings.HasPrefix(arg, "--") && strings.HasPrefix(arg, short)
		}) {
			return fmt.Errorf(conflict, arg)
		}
		if value, end, ok := ConfigOperand(args, i); ok {
			i = end
			if err := validateConfigOverride(value); err != nil {
				return err
			}
		}
	}
	return nil
}

// ConfigOperand returns the override assignment and the index of its last argument.
func ConfigOperand(args []string, i int) (assignment string, end int, ok bool) {
	arg := args[i]
	flag, value, assigned := strings.Cut(arg, "=")
	switch {
	case flag == shortConfig || flag == longConfig:
		if !assigned && i+1 < len(args) {
			return args[i+1], i + 1, true
		}
		return value, i, true
	case strings.HasPrefix(arg, shortConfig):
		return strings.TrimPrefix(arg, shortConfig), i, true
	default:
		return "", i, false
	}
}

// validateConfigOverride requires an assignment outside the driver-owned policy roots.
func validateConfigOverride(assignment string) error {
	key, _, ok := strings.Cut(assignment, "=")
	key = strings.TrimSpace(key)
	if !ok || key == "" || strings.HasPrefix(key, "-") {
		return fmt.Errorf("extra_args config option for Codex requires key=value, got %q", assignment)
	}
	root, _, _ := strings.Cut(key, ".")
	root = strings.Trim(strings.TrimSpace(root), `"'`)
	switch root {
	case "approval_policy", "sandbox_mode", "approvals_reviewer", "sandbox_workspace_write", "profile", "permissions":
		return fmt.Errorf("cannot override Codex role policy %q with extra_args", root)
	}
	return nil
}
