//go:build integration

// Package acp provides the controlled standard ACP CLI peer and fixture helpers for E2E tests.
package acp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

const (
	// PeerDispatchEnv enables the ACP peer subprocess entry point inside the test binary.
	PeerDispatchEnv = "ACP_FIXTURE_PEER"
	// ChildDispatchEnv enables the detached child subprocess entry point inside the test binary.
	ChildDispatchEnv = "ACP_FIXTURE_CHILD"

	// Observation and scenario filenames stored inside each peer working directory.
	commandGate   = "acp-commands.fifo"
	requestsFile  = "acp-requests"
	pidsFile      = "acp-pids"
	childPidsFile = "acp-child-pids"
	scenarioFile  = "scenario"
	metaFile      = "acp-meta"
)

// Fixture owns the ACP fixture executable and project directories for one E2E case.
type Fixture struct {
	// dir is the physical case directory holding wrappers and peer projects.
	dir string
}

// New prepares fixture state for one test case without installing the executable yet.
func New(dir string) *Fixture {
	return &Fixture{dir: dir}
}

// Install writes the executable wrapper that launches TestACPFixturePeer as an ACP CLI.
func (f *Fixture) Install(_ context.Context, _ struct{}) (any, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	const wrapper = `#!/bin/sh
set -eu
if [ "$#" -ge 1 ] && [ "$1" = "--version" ]; then
  echo "custom-acp-cli build 99"
  exit 0
fi
if [ "${SUBFLEET_MANAGED_PROOF+x}" != x ]; then
  [ -n "${SUBFLEET_CALLER:-}" ] && [ -n "${SUBFLEET_DEPTH:-}" ] && [ -n "${SUBFLEET_SESSION_ID:-}" ]
fi
printf '%%s\n' "$$" >> acp-pids
GORACE=atexit_sleep_ms=0 ACP_FIXTURE_PEER=1 ACP_FIXTURE_EXE=%s exec %s -test.run='^TestACPFixturePeer$'
`
	content := fmt.Appendf(nil, wrapper, quote(exe), quote(exe))
	return nil, testfs.WriteExecutable(filepath.Join(f.dir, "acp-fixture"), content)
}

// Workdir creates an isolated project directory configured with one ACP peer scenario.
func (f *Fixture) Workdir(_ context.Context, in struct {
	Scenario string `json:"scenario"`
},
) (any, error) {
	cwd, err := os.MkdirTemp(f.dir, "acp-project-")
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(cwd, scenarioFile), []byte(in.Scenario), 0o600); err != nil {
		return nil, err
	}
	return map[string]string{"cwd": cwd, "directory": filepath.Base(cwd)}, nil
}

// Observe returns recorded JSON-RPC methods, metadata markers, and whether peer/child PIDs exited.
func (*Fixture) Observe(_ context.Context, in struct {
	CWD           string `json:"cwd"`
	AwaitMethod   string `json:"await_method"`
	AwaitRelease  bool   `json:"await_release"`
	CheckChildren bool   `json:"check_children"`
},
) (any, error) {
	reqsRaw, _ := os.ReadFile(filepath.Join(in.CWD, requestsFile))
	reqs := strings.Fields(string(reqsRaw))
	if in.AwaitMethod != "" && !strings.Contains(" "+strings.Join(reqs, " ")+" ", " "+in.AwaitMethod+" ") {
		return nil, fmt.Errorf("ACP fixture peer has not received %q yet", in.AwaitMethod)
	}
	metaRaw, _ := os.ReadFile(filepath.Join(in.CWD, metaFile))
	pidsRaw, err := os.ReadFile(filepath.Join(in.CWD, pidsFile))
	if err != nil {
		return nil, err
	}
	gone, err := harness.ProcessesGone(string(pidsRaw))
	if err != nil {
		return nil, err
	}
	childrenGone := true
	if in.CheckChildren {
		childRaw, childErr := os.ReadFile(filepath.Join(in.CWD, childPidsFile))
		if childErr != nil {
			return nil, childErr
		}
		childrenGone, err = harness.ProcessesGone(string(childRaw))
		if err != nil {
			return nil, err
		}
	}
	if in.AwaitRelease && (!gone || !childrenGone) {
		return nil, errors.New("ACP fixture peer or child process has not been released")
	}
	return map[string]any{
		"requests":      reqs,
		"meta":          strings.Fields(string(metaRaw)),
		"gone":          gone,
		"children_gone": childrenGone,
	}, nil
}

// InstallAntigravity writes a fake agy executable in an isolated no-tmux-bin directory.
func (f *Fixture) InstallAntigravity(_ context.Context, in struct {
	Version      string `json:"version"`
	ModelCatalog string `json:"model_catalog"`
},
) (any, error) {
	version := strings.TrimSpace(in.Version)
	if version == "" {
		version = "1.6.6"
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	binDir := filepath.Join(f.dir, "no-tmux-bin")
	if err = os.MkdirAll(binDir, 0o700); err != nil {
		return nil, err
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	probeLog := filepath.Join(f.dir, agyProbeEnvLog)
	probesDir := filepath.Join(f.dir, "probes")
	modelsProbeLog := filepath.Join(probesDir, "agy.log")
	modelsErrFile := filepath.Join(f.dir, "agy-models-error.txt")
	modelsOverrideFile := filepath.Join(f.dir, "agy-models-override.tsv")
	const wrapper = `#!/bin/sh
set -eu
if command -v tmux >/dev/null 2>&1; then
  echo "unexpected tmux on PATH" >&2
  exit 99
fi
if [ "$#" -ge 1 ] && [ "$1" = "--version" ]; then
  printf '%%s\n' "${AGY_CLI_DISABLE_AUTO_UPDATE:-unset}" >> %s
  echo "antigravity CLI version: %s"
  exit 0
fi
if [ "${1:-}" = "models" ]; then
  if [ -d %s ]; then printf 'models\n' >> %s; fi
  if [ -r %s ]; then
    while IFS= read -r line || [ -n "$line" ]; do printf '%%s\n' "$line" >&2; done < %s
    if [ -n "${AGY_TEST_API_KEY:-}" ]; then printf ' key=%%s\n' "$AGY_TEST_API_KEY" >&2; fi
    exit 1
  fi
  if [ -r %s ]; then
    while IFS= read -r line || [ -n "$line" ]; do printf '%%s\n' "$line"; done < %s
    exit 0
  fi
  printf '%%s' %s
  exit 0
fi
if [ "${1:-}" = "usage" ]; then
  exit 1
fi
# Managed ACP binds its MCP credentials on the session bridge, not in the peer environment.
scenario=''
if [ -r scenario ]; then IFS= read -r scenario < scenario || true; fi
case "$scenario" in
  managed-*) ;;
  *) [ -n "${SUBFLEET_CALLER:-}" ] && [ -n "${SUBFLEET_DEPTH:-}" ] && [ -n "${SUBFLEET_SESSION_ID:-}" ] ;;
esac
printf '%%s\n' "$$" >> acp-pids
printf '%%s\n' "${AGY_CLI_DISABLE_AUTO_UPDATE:-unset}" >> acp-env
printf '%%s\n' "$*" >> acp-args
log_file=""
prev=""
for a in "$@"; do
  if [ "$prev" = "--log-file" ]; then
    log_file="$a"
    break
  fi
  prev="$a"
done
export GORACE=atexit_sleep_ms=0 ACP_ANTIGRAVITY_FIXTURE_PEER=1 ACP_AGY_LOG_FILE="$log_file" ACP_FIXTURE_EXE=%s
exec %s -test.run='^TestACPAntigravityFixturePeer$'
`
	content := fmt.Appendf(
		nil,
		wrapper,
		quote(probeLog),
		version,
		quote(probesDir),
		quote(modelsProbeLog),
		quote(modelsErrFile),
		quote(modelsErrFile),
		quote(modelsOverrideFile),
		quote(modelsOverrideFile),
		quote(in.ModelCatalog),
		quote(exe),
		quote(exe),
	)
	return nil, testfs.WriteExecutable(filepath.Join(binDir, "agy"), content)
}

// SeedStaleLog creates a leftover file under <state_dir>/acp-logs to verify startup sweeping.
func (f *Fixture) SeedStaleLog(_ context.Context, in struct {
	Name string `json:"name"`
},
) (any, error) {
	logsDir := filepath.Join(f.dir, "state", "acp-logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		return nil, err
	}
	return nil, os.WriteFile(filepath.Join(logsDir, in.Name), []byte("stale"), 0o600)
}

// CheckLogsDir returns sorted filenames currently present in <state_dir>/acp-logs.
func (f *Fixture) CheckLogsDir(_ context.Context, _ struct{}) (any, error) {
	logsDir := filepath.Join(f.dir, "state", "acp-logs")
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]any{"files": []string{}}, nil
		}
		return nil, err
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		files = append(files, entry.Name())
	}
	slices.Sort(files)
	return map[string]any{"files": files}, nil
}

// PublishCommands releases the resumed peer's first command inventory.
func (*Fixture) PublishCommands(_ context.Context, in struct {
	CWD string `json:"cwd"`
},
) (any, error) {
	gate, err := os.OpenFile(filepath.Join(in.CWD, commandGate), os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	_, err = gate.Write([]byte{1})
	return nil, errors.Join(err, gate.Close())
}

// ObserveAntigravity returns recorded requests, metadata, args, env, probe env, and process exit status.
func (f *Fixture) ObserveAntigravity(_ context.Context, in struct {
	CWD           string `json:"cwd"`
	AwaitMethod   string `json:"await_method"`
	AwaitRelease  bool   `json:"await_release"`
	CheckChildren bool   `json:"check_children"`
},
) (any, error) {
	reqsRaw, _ := os.ReadFile(filepath.Join(in.CWD, requestsFile))
	reqs := strings.Fields(string(reqsRaw))
	if in.AwaitMethod != "" && !strings.Contains(" "+strings.Join(reqs, " ")+" ", " "+in.AwaitMethod+" ") {
		return nil, fmt.Errorf("Antigravity ACP peer has not received %q yet", in.AwaitMethod)
	}
	metaRaw, _ := os.ReadFile(filepath.Join(in.CWD, metaFile))
	argsRaw, _ := os.ReadFile(filepath.Join(in.CWD, agyArgsFile))
	envRaw, _ := os.ReadFile(filepath.Join(in.CWD, agyEnvFile))
	probeEnvRaw, _ := os.ReadFile(filepath.Join(f.dir, agyProbeEnvLog))
	logPathsRaw, _ := os.ReadFile(filepath.Join(in.CWD, agyLogPathFile))
	pidsRaw, err := os.ReadFile(filepath.Join(in.CWD, pidsFile))
	if err != nil {
		return nil, err
	}
	pidFields := strings.Fields(string(pidsRaw))
	gone, err := harness.ProcessesGone(string(pidsRaw))
	if err != nil {
		return nil, err
	}
	priorGone := true
	if len(pidFields) > 1 {
		priorGone, err = harness.ProcessesGone(strings.Join(pidFields[:len(pidFields)-1], "\n"))
		if err != nil {
			return nil, err
		}
	}
	childrenGone := true
	if in.CheckChildren {
		childRaw, childErr := os.ReadFile(filepath.Join(in.CWD, childPidsFile))
		if childErr != nil {
			return nil, childErr
		}
		childrenGone, err = harness.ProcessesGone(string(childRaw))
		if err != nil {
			return nil, err
		}
	}
	if in.AwaitRelease && (!gone || !childrenGone) {
		return nil, errors.New("Antigravity ACP peer or child process has not been released")
	}
	return map[string]any{
		"requests":      reqs,
		"meta":          strings.Fields(string(metaRaw)),
		"args":          strings.Split(strings.TrimSpace(string(argsRaw)), "\n"),
		"env":           strings.Fields(string(envRaw)),
		"probe_env":     strings.Fields(string(probeEnvRaw)),
		"log_paths":     strings.Fields(string(logPathsRaw)),
		"gone":          gone,
		"prior_gone":    priorGone,
		"peer_count":    len(pidFields),
		"children_gone": childrenGone,
	}, nil
}
