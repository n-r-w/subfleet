//go:build integration

// Package quota provides isolated stub CLIs, FIFO gates, and invocation counters for subscription quota E2E tests.
package quota

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// Fixture directory, executable, and gate target constants.
const (
	stateSubdir         = "quota-fixture"
	sentinelBinSubdir   = "sentinel-bin"
	sentinelCounterFile = "sentinel.invocations"
	sentinelBinaryName  = "unconfigured-quota-cli"
	agyStubBinary       = "agy-quota-stub"
	codexStubBinary     = "codex-quota-stub"
	agyTmuxDataDir      = "agy-tmux-data"
	agyTmuxAgentsDir    = "agy-tmux-agents"
	piNativeDir         = "pi-native"
	gateTargetAgy       = "agy"
	gateTargetCodex     = "codex_default"
	gateReleaseToken    = "g\n"
)

// Fixture owns isolated quota stub CLIs, FIFO gates, and invocation trackers for one test case.
type Fixture struct {
	// t registers cleanup for open FIFO descriptors.
	t *testing.T
	// dir is the physical case directory containing configuration and executables.
	dir string
	// stateDir holds stub state, payloads, invocation logs, and FIFO gates.
	stateDir string
	// agyGate holds the Antigravity FIFO open so releases never block before stub entry.
	agyGate *os.File
	// codexGate holds the default Codex FIFO open so releases never block before stub entry.
	codexGate *os.File
}

// New prepares a quota fixture handle without installing executables yet.
func New(t *testing.T, dir string) *Fixture {
	return &Fixture{
		t:         t,
		dir:       dir,
		stateDir:  filepath.Join(dir, stateSubdir),
		agyGate:   nil,
		codexGate: nil,
	}
}

// Install writes isolated Antigravity, Codex, and sentinel stubs plus the mixed-backend daemon configuration.
func (f *Fixture) Install(_ context.Context, _ struct{}) (any, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	sentinelBin := filepath.Join(f.dir, sentinelBinSubdir)
	for _, dir := range []string{
		f.stateDir,
		sentinelBin,
		filepath.Join(f.dir, codexAPIHomeDir),
		filepath.Join(f.dir, codexWorkHomeDir),
		filepath.Join(f.dir, agyTmuxDataDir),
		filepath.Join(f.dir, agyTmuxAgentsDir),
		filepath.Join(f.dir, piNativeDir),
	} {
		if err = os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	if err = writeStaticAgyPayloads(f.stateDir); err != nil {
		return nil, err
	}
	if err = f.initDefaultModes(); err != nil {
		return nil, err
	}
	if err = f.openGates(); err != nil {
		return nil, err
	}
	if err = testfs.WriteExecutable(filepath.Join(f.dir, agyStubBinary), buildAgyStubScript(f.stateDir)); err != nil {
		return nil, err
	}
	if err = testfs.WriteExecutable(
		filepath.Join(f.dir, codexStubBinary),
		buildCodexStubScript(f.stateDir, exe),
	); err != nil {
		return nil, err
	}
	sentinelCounter := filepath.Join(f.stateDir, sentinelCounterFile)
	if err = WriteSentinelExecutable(filepath.Join(sentinelBin, sentinelBinaryName), sentinelCounter); err != nil {
		return nil, err
	}

	envPath := sentinelBin + string(os.PathListSeparator) + os.Getenv("PATH")
	if err = harness.WriteConfig(f.dir, buildMixedQuotaConfig(envPath)); err != nil {
		return nil, err
	}
	return map[string]string{
		"cwd":             f.dir,
		"sentinel_bin":    sentinelBin,
		"codex_work_home": filepath.Join(f.dir, codexWorkHomeDir),
	}, nil
}

// ConfigureRequest updates one or more stub modes atomically for subsequent probes.
type ConfigureRequest struct {
	// AgyMode selects the Antigravity stub mode (healthy, recovered, fail, gate).
	AgyMode string `json:"agy_mode"`
	// AgyAfterGate selects the Antigravity mode served after the FIFO gate releases.
	AgyAfterGate string `json:"agy_after_gate"`
	// CodexDefaultMode selects the default Codex home mode (healthy, signed_out, api_key, gate).
	CodexDefaultMode string `json:"codex_default_mode"`
	// CodexDefaultAfterGate selects the default Codex mode served after the FIFO gate releases.
	CodexDefaultAfterGate string `json:"codex_default_after_gate"`
	// CodexAPIMode selects the API-key Codex home mode.
	CodexAPIMode string `json:"codex_api_mode"`
	// CodexWorkMode selects the secondary work Codex home mode.
	CodexWorkMode string `json:"codex_work_mode"`
}

// Configure atomically updates requested Antigravity and Codex stub state files.
func (f *Fixture) Configure(_ context.Context, in ConfigureRequest) (any, error) {
	updates := []struct {
		path  string
		value string
	}{
		{path: filepath.Join(f.stateDir, agyModeFile), value: in.AgyMode},
		{path: filepath.Join(f.stateDir, agyAfterGateFile), value: in.AgyAfterGate},
		{path: codexModePath(f.stateDir, profileDefault), value: in.CodexDefaultMode},
		{path: codexAfterGatePath(f.stateDir, profileDefault), value: in.CodexDefaultAfterGate},
		{path: codexModePath(f.stateDir, profileAPI), value: in.CodexAPIMode},
		{path: codexModePath(f.stateDir, profileWork), value: in.CodexWorkMode},
	}
	for _, item := range updates {
		if item.value == "" {
			continue
		}
		if err := writeAtomicFile(item.path, item.value); err != nil {
			return nil, err
		}
	}
	return struct{}{}, nil
}

// ReleaseGateRequest selects which blocked probe FIFO gates to unblock.
type ReleaseGateRequest struct {
	// Targets names the gates to release ("agy", "codex_default").
	Targets []string `json:"targets"`
}

// ReleaseGate writes one release token into each requested probe gate FIFO.
func (f *Fixture) ReleaseGate(_ context.Context, in ReleaseGateRequest) (any, error) {
	for _, target := range in.Targets {
		var gate *os.File
		switch target {
		case gateTargetAgy:
			gate = f.agyGate
		case gateTargetCodex:
			gate = f.codexGate
		default:
			return nil, fmt.Errorf("unknown quota gate target %q", target)
		}
		if gate == nil {
			return nil, fmt.Errorf("quota gate %q was not initialized", target)
		}
		if err := gate.SetWriteDeadline(time.Now().Add(harness.Timeout)); err != nil {
			return nil, err
		}
		if _, err := gate.WriteString(gateReleaseToken); err != nil {
			return nil, err
		}
	}
	return struct{}{}, nil
}

// Observe reports probe counts, gate entries, Codex protocol assertions, sentinel invocations, and config digest.
func (f *Fixture) Observe(_ context.Context, _ struct{}) (any, error) {
	configRaw, err := os.ReadFile(filepath.Join(f.dir, "subfleet.yaml"))
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(configRaw)
	codexMethods := readNonEmptyLines(codexMethodsPath(f.stateDir, profileDefault))
	excludeDetails := countNonEmptyLines(codexExcludeDetailsPath(f.stateDir, profileDefault)) > 0
	sawThreadStart := countNonEmptyLines(codexThreadStartPath(f.stateDir, profileDefault)) > 0
	return map[string]any{
		"agy_invocations":                        countNonEmptyLines(filepath.Join(f.stateDir, agyInvocationsFile)),
		"agy_entered":                            countNonEmptyLines(filepath.Join(f.stateDir, agyEnteredFile)),
		"codex_default_probes":                   countNonEmptyLines(codexProbesPath(f.stateDir, profileDefault)),
		"codex_default_entered":                  countNonEmptyLines(codexEnteredPath(f.stateDir, profileDefault)),
		"codex_api_probes":                       countNonEmptyLines(codexProbesPath(f.stateDir, profileAPI)),
		"codex_work_probes":                      countNonEmptyLines(codexProbesPath(f.stateDir, profileWork)),
		"sentinel_invocations":                   countNonEmptyLines(filepath.Join(f.stateDir, sentinelCounterFile)),
		"codex_default_exclude_details_observed": excludeDetails,
		"codex_default_saw_thread_start":         sawThreadStart,
		"codex_default_methods":                  codexMethods,
		"config_sha256":                          hex.EncodeToString(digest[:]),
	}, nil
}

// WriteSentinelExecutable installs a shell executable that records any invocation to counterPath and fails.
func WriteSentinelExecutable(binPath, counterPath string) error {
	const script = `#!/bin/sh
set -eu
printf '1\n' >> %s
printf 'unexpected invocation of unconfigured executable: %%s\n' "$0" >&2
exit 99
`
	return testfs.WriteExecutable(binPath, fmt.Appendf(nil, script, shellQuote(counterPath)))
}

// CountLines returns the number of non-empty lines recorded in path, or 0 when the file does not exist.
func CountLines(path string) int {
	return countNonEmptyLines(path)
}

// writeStaticAgyPayloads writes the immutable Antigravity JSON responses into stateDir.
func writeStaticAgyPayloads(stateDir string) error {
	if err := writeAtomicFile(filepath.Join(stateDir, agyHealthyFile), agyHealthyJSON); err != nil {
		return err
	}
	return writeAtomicFile(filepath.Join(stateDir, agyRecoveredFile), agyRecoveredJSON)
}

// initDefaultModes seeds initial stub modes for Antigravity and all Codex homes.
func (f *Fixture) initDefaultModes() error {
	defaults := []struct {
		path  string
		value string
	}{
		{path: filepath.Join(f.stateDir, agyModeFile), value: ModeHealthy},
		{path: filepath.Join(f.stateDir, agyAfterGateFile), value: ModeRecovered},
		{path: codexModePath(f.stateDir, profileDefault), value: ModeHealthy},
		{path: codexAfterGatePath(f.stateDir, profileDefault), value: ModeHealthy},
		{path: codexModePath(f.stateDir, profileAPI), value: ModeAPIKey},
		{path: codexModePath(f.stateDir, profileWork), value: ModeWorkHealthy},
	}
	for _, item := range defaults {
		if err := writeAtomicFile(item.path, item.value); err != nil {
			return err
		}
	}
	return nil
}

// openGates creates and opens the Antigravity and Codex probe FIFOs in read-write mode.
func (f *Fixture) openGates() error {
	agyGate, err := openFIFO(f.t, filepath.Join(f.stateDir, agyGateFIFO))
	if err != nil {
		return err
	}
	codexGate, err := openFIFO(f.t, codexGateFIFOPath(f.stateDir, profileDefault))
	if err != nil {
		return err
	}
	f.agyGate = agyGate
	f.codexGate = codexGate
	return nil
}

// openFIFO creates a named pipe at path and opens it read-write with test cleanup.
func openFIFO(t *testing.T, path string) (*os.File, error) {
	t.Helper()
	if err := unix.Mkfifo(path, 0o600); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { require.NoError(t, file.Close()) })
	return file, nil
}

// buildCodexStubScript generates the shell wrapper dispatching Codex probes to TestCodexQuotaFixturePeer.
func buildCodexStubScript(stateDir, testExe string) []byte {
	const script = `#!/bin/sh
set -eu
if [ "$#" -ge 1 ] && [ "$1" = "--version" ]; then
  printf '%%s\n' %s
  exit 0
fi
if [ "$#" -lt 2 ] || [ "$1" != "app-server" ] || [ "$2" != "--stdio" ]; then
  printf 'unexpected codex arguments: %%s\n' "$*" >&2
  exit 2
fi
export GORACE=atexit_sleep_ms=0
export %s=1
export %s=%s
exec %s -test.run='^TestCodexQuotaFixturePeer$'
`
	return fmt.Appendf(
		nil,
		script,
		shellQuote(codexVersionLine),
		CodexPeerDispatchEnv,
		codexStateDirEnv,
		shellQuote(stateDir),
		shellQuote(testExe),
	)
}

// buildMixedQuotaConfig formats the initial mixed-backend subfleet.yaml for quota E2E tests.
func buildMixedQuotaConfig(envPath string) string {
	const tpl = `server: {port: 0, state_dir: state, max_depth: 2}

backends:
  antigravity:
    type: acp
    profile: antigravity
    bin: ./%s
    env:
      PATH: %q
  antigravity_tmux:
    type: tmux
    profile: antigravity
    bin: ./%s
    data_dir: %s
    agents_dir: %s
  codex:
    type: codex
    bin: ./%s
    env:
      CODEX_HOME: ""
      PATH: %q
  codex_api:
    type: codex
    bin: ./%s
    codex_home: %s
  pi:
    type: pi
    bin: ./pi-fixture
    session_dir: %s

agents:
  codex_worker:
    backend: codex
    description: Codex quota push worker
    mode: read-only

orchestrator:
  agents: [codex_worker]
`
	return fmt.Sprintf(
		tpl,
		agyStubBinary,
		envPath,
		agyStubBinary,
		agyTmuxDataDir,
		agyTmuxAgentsDir,
		codexStubBinary,
		envPath,
		codexStubBinary,
		codexAPIHomeDir,
		piNativeDir,
	)
}

// writeAtomicFile writes content to path via a sibling temporary file and atomic rename.
func writeAtomicFile(path, content string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// countNonEmptyLines counts non-whitespace lines in path, returning 0 when absent.
func countNonEmptyLines(path string) int {
	return len(readNonEmptyLines(path))
}

// readNonEmptyLines reads trimmed non-empty lines from path, returning an empty slice when absent.
func readNonEmptyLines(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}
		}
		return []string{}
	}
	lines := strings.Split(string(raw), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
