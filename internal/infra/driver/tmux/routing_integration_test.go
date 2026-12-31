//go:build integration

package tmux

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/n-r-w/subfleet/internal/domain/execution"

	"github.com/samber/mo"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// testProfileKind identifies the synthetic profile used by tmux integration tests.
const testProfileKind driver.ProfileKind = "custom-term"

// fakeTmuxFixture owns temporary executables, state files, and an isolated child process group.
type fakeTmuxFixture struct {
	dir                  string
	logsDir              string
	fakeTmux             string
	fakeCLI              string
	versionFile          string
	paneDeadFile         string
	keysFile             string
	argvFile             string
	displayCountFile     string
	paneMatchFile        string
	paneTarget           string
	paneMatch            string
	childDone            <-chan struct{}
	env                  map[string]string
	backendSettingsBytes []byte
	serverSettingsBytes  []byte
	agentSettingsBytes   []byte
}

// newFakeTmuxFixture creates a fake tmux + CLI environment with a fixture-owned process group.
func newFakeTmuxFixture(t *testing.T) *fakeTmuxFixture {
	t.Helper()
	dir := t.TempDir()
	logsDir := filepath.Join(dir, "logs")
	fakeTmux := filepath.Join(dir, "tmux")
	fakeCLI := filepath.Join(dir, "custom-cli")
	versionFile := filepath.Join(dir, "version")
	paneDeadFile := filepath.Join(dir, "pane-dead")
	keysFile := filepath.Join(dir, "keys")
	argvFile := filepath.Join(dir, "argv")
	displayCountFile := filepath.Join(dir, "display-count")
	paneMatchFile := filepath.Join(dir, "pane-match")

	require.NoError(t, os.WriteFile(versionFile, []byte("1.0.0\n"), 0o600))
	require.NoError(t, os.WriteFile(paneDeadFile, []byte("0"), 0o600))

	// Start a pipe-blocked child without CommandContext so handle cleanup runs before fallback teardown.
	pipeReader, pipeWriter, err := os.Pipe()
	require.NoError(t, err)
	//nolint:noctx // Fixture child lifetime must outlive t.Context() so handle cleanup exercises live group teardown.
	holdCmd := exec.Command("cat")
	holdCmd.Stdin = pipeReader
	//nolint:exhaustruct_v5 // The fixture child only requires its own process group.
	holdCmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	require.NoError(t, holdCmd.Start())
	require.NoError(t, pipeReader.Close())
	waitDone := make(chan struct{})
	go func() {
		defer close(waitDone)
		_ = holdCmd.Wait()
	}()
	t.Cleanup(func() {
		_ = pipeWriter.Close()
		_ = holdCmd.Process.Kill()
		<-waitDone
	})
	ownedPID := strconv.Itoa(holdCmd.Process.Pid)

	const paneTarget = "sf-aaaaaaaaaaaaaaaaaaaaaaaaaa"
	paneMatch := ownedPID + "|" + paneTarget + "|$1|@1|%1|" + ownedPID + "|/dev/pts/1"
	require.NoError(t, os.WriteFile(paneMatchFile, []byte(paneMatch), 0o600))

	tmuxScript := fmt.Sprintf(`#!/bin/sh
cmd=""
session_name=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-s" ] && [ -z "$session_name" ]; then
    session_name="$arg"
  fi
  prev="$arg"
  if [ -z "$cmd" ]; then
    case "$arg" in
      display-message|new-session|kill-pane|capture-pane|send-keys)
        cmd="$arg"
        ;;
      load-buffer|*paste-buffer*)
        cmd="input"
        ;;
      *send-keys*)
        cmd="send-keys"
        ;;
      *kill-pane*)
        cmd="kill-pane"
        ;;
    esac
  fi
done
match=$(cat %q)
case "$cmd" in
  new-session)
    printf '%%s\n' "$@" > %q
    if [ -n "$session_name" ]; then
      line="%s|${session_name}|\$1|@1|%%1|%s|/dev/pts/1|/tmp/subfleet-test"
      printf '%%s\n' "${line%%|*}" > %q
      printf '%%s\n' "$line"
    fi
    exit 0
    ;;
  display-message)
    printf '1\n' >> %q
    for arg in "$@"; do
      case "$arg" in
        *pane_dead*)
          dead=$(cat %q)
          printf '%%s|%%s|1|TERM\n' "$match" "$dead"
          exit 0
          ;;
        *socket_path*)
          printf '/tmp/subfleet-test|%%s\n' "$match"
          exit 0
          ;;
      esac
    done
    printf '%%s\n' "$match"
    ;;
  input|send-keys)
    printf '%%s\n' "$*" >> %q
    if [ "$cmd" = input ] && [ "$5" = load-buffer ]; then cat >/dev/null; fi
    exit 0
    ;;
  capture-pane)
    printf 'screen output\n'
    ;;
  kill-pane)
    printf '1' > %q
    exit 0
    ;;
esac
`, paneMatchFile, argvFile, ownedPID, ownedPID, paneMatchFile, displayCountFile, paneDeadFile, keysFile, paneDeadFile)
	require.NoError(t, testfs.WriteExecutable(fakeTmux, []byte(tmuxScript)))

	cliScript := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then
  cat %q
  exit 0
fi
exit 0
`, versionFile)
	require.NoError(t, testfs.WriteExecutable(fakeCLI, []byte(cliScript)))

	backendSettingsBytes, err := json.Marshal(backendSettings{
		Columns:               80,
		Rows:                  24,
		AcknowledgmentTimeout: 5,
		PromptJitter:          0,
		ProfileSettings:       []byte(`{}`),
	})
	require.NoError(t, err)
	serverSettingsBytes, err := json.Marshal(serverSettings{Socket: "subfleet-test"})
	require.NoError(t, err)
	agentSettingsBytes := []byte(`{"use_agent":"named-agent"}`)

	return &fakeTmuxFixture{
		dir:                  dir,
		logsDir:              logsDir,
		fakeTmux:             fakeTmux,
		fakeCLI:              fakeCLI,
		versionFile:          versionFile,
		paneDeadFile:         paneDeadFile,
		keysFile:             keysFile,
		argvFile:             argvFile,
		displayCountFile:     displayCountFile,
		paneMatchFile:        paneMatchFile,
		paneTarget:           paneTarget,
		paneMatch:            paneMatch,
		childDone:            waitDone,
		env:                  map[string]string{"PATH": dir + ":" + os.Getenv("PATH")},
		backendSettingsBytes: backendSettingsBytes,
		serverSettingsBytes:  serverSettingsBytes,
		agentSettingsBytes:   agentSettingsBytes,
	}
}

// launchSettings builds LaunchSettings for this fixture with the provided extra_args.
func (f *fakeTmuxFixture) launchSettings(extraArgs []string) executionuc.LaunchSettings {
	return executionuc.LaunchSettings{
		Initiator:      "default",
		Agent:          "worker",
		Depth:          1,
		IdleTTLSeconds: 60,
		ServerSettings: f.serverSettingsBytes,
		ManagedAgent:   "",
		Role: config.Agent{
			MemoryScope:      memory.ScopeNone,
			MaxWaitSeconds:   mo.None[int](),
			Permissions:      config.Permissions{},
			InitialWorkflow:  mo.None[string](),
			Backend:          "b",
			Description:      "",
			Model:            "",
			Thinking:         "",
			Instructions:     "",
			InstructionsFile: "",
			Tools:            nil,
			ExcludeTools:     nil,
			Tags:             nil,
			IdleTTLSeconds:   0,
			Settings:         f.agentSettingsBytes,
		},
		Backend: config.Backend{
			Driver:    driver.TmuxSession,
			Profile:   testProfileKind,
			Bin:       f.fakeCLI,
			ExtraArgs: extraArgs,
			Env:       f.env,
			Settings:  f.backendSettingsBytes,
		},
	}
}

// displayCount returns the number of display-message invocations recorded by the fake tmux script.
func (f *fakeTmuxFixture) displayCount(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(f.displayCountFile)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	require.NoError(t, err)
	return strings.Count(string(data), "\n")
}

// drainEvents consumes DriverEvents and acknowledges durability barriers until stopped.
func drainEvents(ctx context.Context, t *testing.T, events <-chan executionuc.DriverEvent) {
	t.Helper()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-events:
				if ev.Ack != nil {
					ev.Ack <- nil
				}
			}
		}
	}()
}

// TestTwoRouteTmuxProbingAndValidation verifies probing, cross-route resume, validation, Launch argv, and cleanup.
func TestTwoRouteTmuxProbingAndValidation(t *testing.T) {
	t.Parallel()
	// Arrange a two-route tmux service where v1 rejects --v2-only and v2 rejects --v1-only and --agent-conflict.
	f := newFakeTmuxFixture(t)
	ctrl := gomock.NewController(t)
	v1 := NewMockProfile(ctrl)
	v1.EXPECT().ValidateLaunch(gomock.Any()).DoAndReturn(
		func(lc LaunchContext) error {
			if slices.Contains(lc.ExtraArgs, "--v2-only") {
				return errors.New("--v2-only unsupported on 1.0.0")
			}
			return nil
		},
	).AnyTimes()
	v1.EXPECT().PrepareSession(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ string, lc LaunchContext) (Session, error) {
			s := NewMockSession(ctrl)
			s.EXPECT().State().Return([]byte(`{}`), nil).AnyTimes()
			s.EXPECT().Arguments().Return(append([]string{"--v1"}, lc.ExtraArgs...), nil).AnyTimes()
			s.EXPECT().Close().Return(nil).AnyTimes()
			return s, nil
		},
	).AnyTimes()

	v2 := NewMockProfile(ctrl)
	v2.EXPECT().ValidateLaunch(gomock.Any()).DoAndReturn(
		func(lc LaunchContext) error {
			if slices.Contains(lc.ExtraArgs, "--v1-only") {
				return errors.New("--v1-only unsupported on 2.0.0")
			}
			if (lc.ManagedAgent != "" || len(lc.RoleSettings) != 0) &&
				slices.Contains(lc.ExtraArgs, "--agent-conflict") {
				return errors.New("--agent-conflict disallowed when agent selected")
			}
			return nil
		},
	).AnyTimes()
	v2.EXPECT().PrepareSession(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ string, lc LaunchContext) (Session, error) {
			s := NewMockSession(ctrl)
			args := []string{"--v2"}
			if lc.BackendID != "" {
				args = append(args, "--resume", lc.BackendID)
			}
			args = append(args, lc.ExtraArgs...)
			s.EXPECT().State().Return([]byte(`{}`), nil).AnyTimes()
			s.EXPECT().Arguments().Return(args, nil).AnyTimes()
			s.EXPECT().Close().Return(nil).AnyTimes()
			return s, nil
		},
	).AnyTimes()

	table, err := compat.NewCompatibility("0.9.0", nil, []compat.Route[Profile]{
		{Since: "1.0.0", HandlerID: "v1-term", Verified: []string{"1.0.0"}, Operations: v1},
		{Since: "2.0.0", HandlerID: "v2-term", Verified: []string{"2.0.0"}, Operations: v2},
	})
	require.NoError(t, err)
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		testProfileKind: {
			Label:         "CustomTerm",
			DefaultEnv:    nil,
			Compatibility: table,
		},
	})

	// Act and Assert minimum rejection, silent best-effort routing, and unregistered profile availability error.
	settings := f.launchSettings([]string{"--v1-only"})
	require.NoError(t, os.WriteFile(f.versionFile, []byte("0.8.0\n"), 0o600))
	require.ErrorContains(
		t,
		svc.CheckAvailability(t.Context(), settings.Backend).Failure,
		"minimum supported version 0.9.0",
	)

	require.NoError(t, os.WriteFile(f.versionFile, []byte("1.0.1\n"), 0o600))
	warnAvail := svc.CheckAvailability(t.Context(), settings.Backend)
	require.NoError(t, warnAvail.Failure)
	require.Equal(t, "v1-term", warnAvail.HandlerID)
	require.Equal(t, "1.0.1", warnAvail.Version)
	require.Empty(t, warnAvail.Warning)

	missingBackend := settings.Backend
	missingBackend.Profile = "missing"
	require.ErrorContains(
		t,
		svc.CheckAvailability(t.Context(), missingBackend).Failure,
		`unknown terminal profile "missing"`,
	)

	// Act and Assert route-specific ValidateExtraArgs in PrepareLaunch and incompatible PrepareResume.
	require.NoError(t, os.WriteFile(f.versionFile, []byte("1.0.0\n"), 0o600))
	_, err = svc.PrepareLaunch(t.Context(), f.launchSettings([]string{"--v2-only"}), f.dir)
	require.ErrorContains(t, err, "--v2-only unsupported on 1.0.0")

	preparedV1, err := svc.PrepareLaunch(t.Context(), f.launchSettings([]string{"--v1-only"}), f.dir)
	require.NoError(t, err)
	require.Equal(t, "v1-term", preparedV1.HandlerID)

	require.NoError(t, os.WriteFile(f.versionFile, []byte("2.0.0\n"), 0o600))
	_, err = svc.PrepareResume(t.Context(), preparedV1, f.dir)
	require.ErrorContains(t, err, "--v1-only unsupported on 2.0.0")

	_, err = svc.PrepareLaunch(t.Context(), f.launchSettings([]string{"--agent-conflict"}), f.dir)
	require.ErrorContains(t, err, "--agent-conflict disallowed when agent selected")

	// Act by performing compatible cross-route PrepareResume (1.0.0 -> 2.0.0) and launching with saved BackendID.
	require.NoError(t, os.WriteFile(f.versionFile, []byte("1.0.0\n"), 0o600))
	compatV1, err := svc.PrepareLaunch(t.Context(), f.launchSettings(nil), f.dir)
	require.NoError(t, err)
	require.Equal(t, "v1-term", compatV1.HandlerID)

	require.NoError(t, os.WriteFile(f.versionFile, []byte("2.0.0\n"), 0o600))
	resumedV2, err := svc.PrepareResume(t.Context(), compatV1, f.dir)
	require.NoError(t, err)
	require.Equal(t, "v2-term", resumedV2.HandlerID)
	require.NoError(t, svc.ValidateSaved(resumedV2))

	events := make(chan executionuc.DriverEvent, 16)
	drainCtx, stopDrain := context.WithCancel(t.Context())
	defer stopDrain()
	drainEvents(drainCtx, t, events)

	h, err := svc.Launch(t.Context(), resumedV2, executionuc.LaunchRequest{
		ID:           "sf-launch",
		AttemptID:    17,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		PhysicalCWD:  f.dir,
		BackendID:    "conv-saved-1",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}, events)
	require.NoError(t, err)

	// Assert fake tmux new-session received the v2 profile's tokenized native argv with saved BackendID.
	argvData, err := os.ReadFile(f.argvFile)
	require.NoError(t, err)
	tokens := strings.Split(strings.TrimSpace(string(argvData)), "\n")
	idx := slices.Index(tokens, "--v2")
	require.NotEqual(t, -1, idx)
	require.Equal(t, []string{"--v2", "--resume", "conv-saved-1"}, tokens[idx:idx+3])

	// Act and Assert handle Close terminates the live fixture child and marks the fake pane dead.
	require.NoError(t, h.Close())
	<-f.childDone
	deadState, err := os.ReadFile(f.paneDeadFile)
	require.NoError(t, err)
	require.Equal(t, "1", string(deadState))
}

// TestProfileDefaultEnvMergedIntoProbeAndLaunch verifies DefaultEnv reaches probe and launch with overrides.
func TestProfileDefaultEnvMergedIntoProbeAndLaunch(t *testing.T) {
	t.Parallel()
	// Arrange a fake CLI that records the PROFILE_FLAG env var seen during --version probing.
	f := newFakeTmuxFixture(t)
	probeEnvFile := filepath.Join(f.dir, "probe-env")
	cliScript := fmt.Sprintf(
		"#!/bin/sh\nprintf '%%s\\n' \"${PROFILE_FLAG-unset}\" > %q\ncat %q\n",
		probeEnvFile,
		f.versionFile,
	)
	require.NoError(t, testfs.WriteExecutable(f.fakeCLI, []byte(cliScript)))

	ctrl := gomock.NewController(t)
	sess := NewMockSession(ctrl)
	sess.EXPECT().State().Return([]byte(`{}`), nil).AnyTimes()
	sess.EXPECT().Arguments().Return([]string{"--run"}, nil).AnyTimes()
	sess.EXPECT().Close().Return(nil).AnyTimes()
	prof := NewMockProfile(ctrl)
	prof.EXPECT().ValidateLaunch(gomock.Any()).Return(nil).AnyTimes()
	prof.EXPECT().PrepareSession(gomock.Any(), gomock.Any()).Return(sess, nil).AnyTimes()
	table, err := compat.NewCompatibility("", nil, []compat.Route[Profile]{
		{Since: "1.0.0", HandlerID: "v1-term", Verified: []string{"1.0.0"}, Operations: prof},
	})
	require.NoError(t, err)

	svc := New(map[driver.ProfileKind]ProfileRegistration{
		testProfileKind: {
			Label:         "CustomTerm",
			DefaultEnv:    map[string]string{"PROFILE_FLAG": "true"},
			Compatibility: table,
		},
	})

	// Act by probing availability and preparing launch without an operator override.
	defaultSettings := f.launchSettings(nil)
	avail := svc.CheckAvailability(t.Context(), defaultSettings.Backend)
	require.NoError(t, avail.Failure)
	seenProbe, err := os.ReadFile(probeEnvFile)
	require.NoError(t, err)
	require.Equal(t, "true", strings.TrimSpace(string(seenProbe)))

	preparedDefault, err := svc.PrepareLaunch(t.Context(), defaultSettings, f.dir)
	require.NoError(t, err)
	var defaultSnap launchSnapshot
	require.NoError(t, json.Unmarshal(preparedDefault.Snapshot, &defaultSnap))
	require.Equal(t, "true", defaultSnap.Env["PROFILE_FLAG"])

	// Act by overriding PROFILE_FLAG explicitly in backend.Env (including empty string) and preparing launch.
	overrideSettings := f.launchSettings(nil)
	overrideSettings.Backend.Env = map[string]string{
		"PATH":         defaultSettings.Backend.Env["PATH"],
		"PROFILE_FLAG": "false",
	}
	availOverride := svc.CheckAvailability(t.Context(), overrideSettings.Backend)
	require.NoError(t, availOverride.Failure)
	seenOverride, err := os.ReadFile(probeEnvFile)
	require.NoError(t, err)
	require.Equal(t, "false", strings.TrimSpace(string(seenOverride)))

	preparedOverride, err := svc.PrepareLaunch(t.Context(), overrideSettings, f.dir)
	require.NoError(t, err)
	var overrideSnap launchSnapshot
	require.NoError(t, json.Unmarshal(preparedOverride.Snapshot, &overrideSnap))
	require.Equal(t, "false", overrideSnap.Env["PROFILE_FLAG"])

	// Assert Launch passes both snapshot Env and the SUBFLEET_TMUX_LAUNCH marker to tmux new-session.
	events := make(chan executionuc.DriverEvent, 16)
	drainCtx, stopDrain := context.WithCancel(t.Context())
	defer stopDrain()
	drainEvents(drainCtx, t, events)

	h, err := svc.Launch(t.Context(), preparedDefault, executionuc.LaunchRequest{
		ID:           "sf-env",
		AttemptID:    17,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		PhysicalCWD:  f.dir,
		BackendID:    "",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}, events)
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Close() })

	argvData, err := os.ReadFile(f.argvFile)
	require.NoError(t, err)
	tokens := strings.Split(strings.TrimSpace(string(argvData)), "\n")
	require.Contains(t, tokens, "PROFILE_FLAG=true")
	var hasLaunchMarker bool
	for _, tok := range tokens {
		if strings.HasPrefix(tok, launchMarkerEnv+"=sf-") {
			hasLaunchMarker = true
			break
		}
	}
	require.True(t, hasLaunchMarker)
}
