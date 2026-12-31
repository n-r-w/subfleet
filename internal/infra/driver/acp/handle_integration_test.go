//go:build integration

package acp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/catalog"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/infra/driver/manageddef"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// AllowPreparation acknowledges setup for controlled peers whose tests do not inspect the event stream.
func AllowPreparation(t *testing.T) chan<- executionuc.DriverEvent {
	t.Helper()
	events := make(chan executionuc.DriverEvent)
	ctx := t.Context()
	go func() {
		for {
			select {
			case ev := <-events:
				if ev.Ack != nil {
					ev.Ack <- nil
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	return events
}

// newBaselineMockProfile configures a mockgen-backed Profile with standard ACP defaults for handle integration tests.
func newBaselineMockProfile(t *testing.T) *MockProfile {
	t.Helper()
	ctrl := gomock.NewController(t)
	p := NewMockProfile(ctrl)
	p.EXPECT().CheckAvailability(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, bin string, env map[string]string) catalog.Availability {
			if _, err := proc.LookPath(bin, env); err != nil {
				return catalog.Availability{
					Version:   "",
					HandlerID: "",
					Failure:   err,
					Warning:   "",
				}
			}
			return catalog.Availability{
				Version:   "",
				HandlerID: "standard-acp",
				Failure:   nil,
				Warning:   "",
			}
		},
	).AnyTimes()
	p.EXPECT().BindLaunch(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, bin, _ string, env map[string]string, _ []string) (Binding, error) {
			if _, err := proc.LookPath(bin, env); err != nil {
				return Binding{}, err
			}
			return Binding{
				HandlerID:        "standard-acp",
				InstalledVersion: "",
			}, nil
		},
	).AnyTimes()
	p.EXPECT().ValidateBinding(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	p.EXPECT().PrepareSession(gomock.Any()).DoAndReturn(func(LaunchContext) (Session, error) {
		sess := NewMockSession(ctrl)
		sess.EXPECT().LaunchArgs().Return(nil, nil).AnyTimes()
		sess.EXPECT().BeforeTurn().AnyTimes()
		sess.EXPECT().NewBlockFilter().Return(func(_ execution.OutputKind, text string) (string, bool) {
			return text, true
		}).AnyTimes()
		sess.EXPECT().ClassifyTurn(gomock.Any()).DoAndReturn(
			func(in submission.TurnInput) submission.TurnOutcome {
				return submission.StandardClassify(in)
			},
		).AnyTimes()
		sess.EXPECT().Close().Return(nil).AnyTimes()
		return sess, nil
	}).AnyTimes()
	p.EXPECT().ClientCapabilities().Return(handshake.HeadlessCapabilities()).AnyTimes()
	p.EXPECT().SupportsNativeInstructions(gomock.Any(), gomock.Any()).Return(false).AnyTimes()
	p.EXPECT().SessionMeta(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	p.EXPECT().SupportsSteering(gomock.Any()).Return(false).AnyTimes()
	p.EXPECT().PreferResume().Return(false).AnyTimes()
	p.EXPECT().ReapplyOptionsOnResume().Return(false).AnyTimes()
	p.EXPECT().NormalizeToolCall(gomock.Any()).DoAndReturn(
		func(in updates.ToolCallPayload) updates.ToolCallPayload { return in },
	).AnyTimes()
	p.EXPECT().NormalizeToolResult(gomock.Any()).Return(updates.NormalizedToolResult{}).AnyTimes()
	return p
}

// TestStalledHandshakeTimeoutStderrAndIdempotentClose verifies timeout stderr attachment and idempotent Close().
func TestStalledHandshakeTimeoutStderrAndIdempotentClose(t *testing.T) {
	t.Parallel()

	// Arrange a stalling shell peer that writes a non-JSON banner, live stderr diagnostics, and blocks.
	dir := t.TempDir()
	bin := filepath.Join(dir, "stall-acp")
	script := "#!/bin/sh\necho 'not-json-banner'\necho 'live-stderr-diagnostic' >&2\nexec sleep 30\n"
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))

	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Generic: {Label: "test-acp", DefaultEnv: nil, Profile: newBaselineMockProfile(t)},
	}, "test")
	svc.timeouts = timeouts{
		Handshake: 120 * time.Millisecond,
		Session:   120 * time.Millisecond,
		Cancel:    120 * time.Millisecond,
	}

	prepared, err := svc.PrepareLaunch(t.Context(), executionuc.LaunchSettings{
		Initiator:      "host",
		Agent:          "worker",
		Depth:          1,
		IdleTTLSeconds: 0,
		Role:           workerRole(),
		Backend: policy.Backend{
			Driver:    driver.ACP,
			Profile:   driver.Generic,
			Bin:       bin,
			ExtraArgs: nil,
			Env:       nil,
			Settings:  nil,
		},
		ServerSettings: nil,
		ManagedAgent:   "",
	}, dir)
	require.NoError(t, err)

	events := AllowPreparation(t)
	h, err := svc.Launch(t.Context(), prepared, executionuc.LaunchRequest{
		AttemptID:    71,
		ID:           "sess-stall",
		PhysicalCWD:  dir,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		BackendID:    "",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}, events)
	require.NoError(t, err)

	// Act: Submit triggers lazy initialize which must fail within the bounded timeout with live stderr.
	start := time.Now()
	submitErr := h.Submit(t.Context(), executionuc.Input{
		Trailing:  nil,
		AttemptID: 71,
		Images:    nil,
		Text:      "hello",
		Context:   "",
	}, false)
	elapsed := time.Since(start)

	// Assert bounded timeout error preserves live stderr diagnostics and Close() is idempotent.
	require.Error(t, submitErr)
	require.Contains(t, submitErr.Error(), "initialize")
	require.Contains(t, submitErr.Error(), "live-stderr-diagnostic")
	require.Less(t, elapsed, 2*time.Second)

	require.NoError(t, h.Close())
	require.NoError(t, h.Close(), "repeated Close() must be idempotent")
}

// TestBackendPATHResolutionOnLaunchAndResume verifies binary lookup via backend PATH on launch and resume.
func TestBackendPATHResolutionOnLaunchAndResume(t *testing.T) {
	t.Parallel()

	// Arrange a binary only on backend PATH (not on daemon PATH).
	dir := t.TempDir()
	binDir := filepath.Join(dir, "custom-bin")
	require.NoError(t, os.Mkdir(binDir, 0o700))
	binName := "acp-only-on-backend-path"
	script := "#!/bin/sh\necho 'started-from-backend-path' >&2\nexec sleep 30\n"
	require.NoError(t, testfs.WriteExecutable(filepath.Join(binDir, binName), []byte(script)))

	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Generic: {Label: "test-acp", DefaultEnv: nil, Profile: newBaselineMockProfile(t)},
	}, "test")
	svc.timeouts = timeouts{
		Handshake: 100 * time.Millisecond,
		Session:   100 * time.Millisecond,
		Cancel:    100 * time.Millisecond,
	}

	env := map[string]string{"PATH": binDir + string(os.PathListSeparator) + os.Getenv("PATH")}
	avail := svc.CheckAvailability(t.Context(), policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Generic,
		Bin:       binName,
		ExtraArgs: nil,
		Env:       env,
		Settings:  nil,
	})
	require.NoError(t, avail.Failure)

	// Act: PrepareLaunch, Launch, and PrepareResume + cold Launch using only backend PATH.
	prepared, err := svc.PrepareLaunch(t.Context(), executionuc.LaunchSettings{
		Initiator:      "host",
		Agent:          "worker",
		Depth:          1,
		IdleTTLSeconds: 0,
		Role:           workerRole(),
		Backend: policy.Backend{
			Driver:    driver.ACP,
			Profile:   driver.Generic,
			Bin:       binName,
			ExtraArgs: nil,
			Env:       env,
			Settings:  nil,
		},
		ServerSettings: nil,
		ManagedAgent:   "",
	}, dir)
	require.NoError(t, err)

	events := AllowPreparation(t)
	h1, err := svc.Launch(t.Context(), prepared, executionuc.LaunchRequest{
		AttemptID:    71,
		ID:           "sess-path-1",
		PhysicalCWD:  dir,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		BackendID:    "",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}, events)
	require.NoError(t, err)
	require.NoError(t, h1.Close())

	resumed, err := svc.PrepareResume(t.Context(), prepared, dir)
	require.NoError(t, err)
	h2, err := svc.Launch(t.Context(), resumed, executionuc.LaunchRequest{
		AttemptID:    82,
		ID:           "sess-path-1",
		PhysicalCWD:  dir,
		Agent:        "worker",
		Depth:        1,
		Epoch:        2,
		BackendID:    "s1",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}, events)
	require.NoError(t, err)
	require.NoError(t, h2.Close())
}

// TestFlushBeforeProcessExitAndCancelDrain verifies buffered chunks flush before terminal stream loss.
func TestFlushBeforeProcessExitAndCancelDrain(t *testing.T) {
	t.Parallel()

	// Arrange a peer that completes initialize/session/new, emits one text chunk, then exits abruptly.
	dir := t.TempDir()
	bin := filepath.Join(dir, "abrupt-exit-acp")
	chunkLine := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-abrupt",` +
		`"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"partial-before-crash"}}}}`
	script := "#!/bin/sh\n" +
		"IFS= read -r _\n" +
		`printf '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{}}}\n'` + "\n" +
		"IFS= read -r _\n" +
		`printf '{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-abrupt"}}\n'` + "\n" +
		"IFS= read -r _\n" +
		"printf '" + chunkLine + `\n'` + "\n" +
		"exit 1\n"
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))

	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Generic: {Label: "test-acp", DefaultEnv: nil, Profile: newBaselineMockProfile(t)},
	}, "test")
	prepared, err := svc.PrepareLaunch(t.Context(), executionuc.LaunchSettings{
		Initiator:      "host",
		Agent:          "worker",
		Depth:          1,
		IdleTTLSeconds: 0,
		Role:           workerRole(),
		Backend: policy.Backend{
			Driver:    driver.ACP,
			Profile:   driver.Generic,
			Bin:       bin,
			ExtraArgs: nil,
			Env:       nil,
			Settings:  nil,
		},
		ServerSettings: nil,
		ManagedAgent:   "",
	}, dir)
	require.NoError(t, err)

	events := make(chan executionuc.DriverEvent, 16)
	// Acknowledge barrier events asynchronously while collecting emitted events.
	var collected []executionuc.DriverEvent
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range events {
			collected = append(collected, ev)
			if ev.Ack != nil {
				ev.Ack <- nil
			}
			if ev.Kind == executionuc.ProcessExit || ev.Kind == executionuc.ObservationLost {
				return
			}
		}
	}()

	h, err := svc.Launch(t.Context(), prepared, executionuc.LaunchRequest{
		AttemptID:    71,
		ID:           "sess-abrupt",
		PhysicalCWD:  dir,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		BackendID:    "",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}, events)
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Close() })

	// Act: Submit prompt; peer streams one chunk then crashes.
	require.NoError(t, h.Submit(t.Context(), executionuc.Input{
		Trailing:  nil,
		AttemptID: 71,
		Images:    nil,
		Text:      "go",
		Context:   "",
	}, false))
	<-done

	// Assert partial-before-crash Output was flushed before ProcessExit.
	var foundOutput, foundExit bool
	for _, ev := range collected {
		if ev.Kind == executionuc.Output && ev.Progress.IsPresent() &&
			ev.Progress.MustGet().Kind == execution.Text &&
			strings.Contains(ev.Progress.MustGet().Text, "partial-before-crash") {
			foundOutput = true
		}
		if ev.Kind == executionuc.ProcessExit {
			require.True(t, foundOutput, "buffered output must be flushed before ProcessExit")
			foundExit = true
		}
	}
	require.True(t, foundExit)
}

// TestManagedDefinitionRestoreOnColdLaunch verifies recreating a removed managed definition on Launch.
func TestManagedDefinitionRestoreOnColdLaunch(t *testing.T) {
	t.Parallel()

	// Arrange a saved PreparedLaunch carrying a captured managed definition whose file was deleted from disk.
	dir := t.TempDir()
	agentsDir := filepath.Join(dir, "agents")
	bin := filepath.Join(dir, "noop-acp")
	require.NoError(t, testfs.WriteExecutable(bin, []byte("#!/bin/sh\nexec sleep 5\n")))

	def := manageddef.ManagedDefinition{
		Name:      "subfleet-acp-worker-a1b2c3d4",
		Extension: ".md",
		Dir:       agentsDir,
		Content:   "---\nname: subfleet-acp-worker-a1b2c3d4\n---\nbody\n",
	}
	encodedDef, err := json.Marshal(def)
	require.NoError(t, err)

	snapBytes, err := json.Marshal(LaunchSnapshot{
		Profile:         driver.Generic,
		Executable:      bin,
		ExtraArgs:       nil,
		Env:             nil,
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    def.Name,
		BackendSettings: nil,
		RoleSettings:    nil,
	})
	require.NoError(t, err)

	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Generic: {Label: "test-acp", DefaultEnv: nil, Profile: newBaselineMockProfile(t)},
	}, "test")

	prepared := executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        "standard-acp",
		InstalledVersion: "",
		Snapshot:         snapBytes,
		ManagedAgent:     string(encodedDef),
	}

	// Assert ValidateSaved does not mutate disk.
	require.NoError(t, svc.ValidateSaved(prepared))
	_, statErr := os.Stat(def.Path())
	require.ErrorIs(t, statErr, os.ErrNotExist)

	req := executionuc.LaunchRequest{
		AttemptID:    71,
		ID:           "sess-restore-def",
		PhysicalCWD:  dir,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		BackendID:    "s1",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}

	// Act: deny the first preparation effect before restoring any captured files.
	events := make(chan executionuc.DriverEvent, 1)
	go func() {
		select {
		case ev := <-events:
			ev.Ack <- executionuc.ErrStaleHandle
		case <-t.Context().Done():
		}
	}()
	h, err := svc.Launch(t.Context(), prepared, req, events)
	if h != nil {
		_ = h.Close()
	}

	// Assert a stale launch did not materialize the definition.
	require.ErrorIs(t, err, executionuc.ErrStaleHandle)
	require.NoFileExists(t, def.Path())

	// Act: Launch recreates the missing managed definition file atomically.
	h, err = svc.Launch(t.Context(), prepared, req, AllowPreparation(t))
	require.NoError(t, err)
	require.NoError(t, h.Close())

	// Assert file was recreated on disk with exact content.
	got, err := os.ReadFile(def.Path())
	require.NoError(t, err)
	require.Equal(t, def.Content, string(got))

	// Act: Launch with a mismatched managed definition name fails.
	badSnap, err := json.Marshal(LaunchSnapshot{
		Profile:         driver.Generic,
		Executable:      bin,
		ExtraArgs:       nil,
		Env:             nil,
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "subfleet-acp-other-00000000",
		BackendSettings: nil,
		RoleSettings:    nil,
	})
	require.NoError(t, err)
	prepared.Snapshot = badSnap
	_, err = svc.Launch(t.Context(), prepared, executionuc.LaunchRequest{
		AttemptID:    71,
		ID:           "sess-bad-def",
		PhysicalCWD:  dir,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		BackendID:    "s1",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}, AllowPreparation(t))
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not match")
}

// TestLaunchFailureClosesPreparedSession verifies Launch closes the session on LaunchArgs or spawn errors.
func TestLaunchFailureClosesPreparedSession(t *testing.T) {
	t.Parallel()

	// Arrange an executable binary so LookPath succeeds before LaunchArgs and StartProcess fail.
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-bin")
	require.NoError(t, testfs.WriteExecutable(bin, []byte("#!/bin/sh\nexit 0\n")))

	snapBytes, err := json.Marshal(LaunchSnapshot{
		Profile:         driver.Generic,
		Executable:      bin,
		ExtraArgs:       nil,
		Env:             nil,
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	})
	require.NoError(t, err)
	prepared := executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        "standard-acp",
		InstalledVersion: "",
		Snapshot:         snapBytes,
		ManagedAgent:     "",
	}

	t.Run("closes session when LaunchArgs fails", func(t *testing.T) {
		t.Parallel()
		// Arrange a session whose LaunchArgs fails.
		ctrl := gomock.NewController(t)
		sess := NewMockSession(ctrl)
		sess.EXPECT().LaunchArgs().Return(nil, errors.New("bad args"))
		sess.EXPECT().Close().Return(nil).Times(1)
		prof := NewMockProfile(ctrl)
		prof.EXPECT().ValidateBinding(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
		prof.EXPECT().PrepareSession(gomock.Any()).Return(sess, nil)

		svc := New(map[driver.ProfileKind]ProfileRegistration{
			driver.Generic: {Label: "test-acp", DefaultEnv: nil, Profile: prof},
		}, "test")

		// Act by launching with the failing session.
		_, launchErr := svc.Launch(t.Context(), prepared, executionuc.LaunchRequest{
			AttemptID:    71,
			ID:           "sess-args-fail",
			PhysicalCWD:  dir,
			Agent:        "worker",
			Depth:        1,
			Epoch:        1,
			BackendID:    "",
			Observation:  "",
			SessionUsage: mo.None[execution.SessionUsage](),
		}, AllowPreparation(t))

		// Assert Launch returns the error and closes the prepared session.
		require.ErrorContains(t, launchErr, "bad args")
	})

	t.Run("closes session when StartProcess fails", func(t *testing.T) {
		t.Parallel()
		// Arrange a session whose process spawn fails due to a missing working directory.
		ctrl := gomock.NewController(t)
		sess := NewMockSession(ctrl)
		sess.EXPECT().LaunchArgs().Return(nil, nil)
		sess.EXPECT().Close().Return(nil).Times(1)
		prof := NewMockProfile(ctrl)
		prof.EXPECT().ValidateBinding(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
		prof.EXPECT().PrepareSession(gomock.Any()).Return(sess, nil)

		svc := New(map[driver.ProfileKind]ProfileRegistration{
			driver.Generic: {Label: "test-acp", DefaultEnv: nil, Profile: prof},
		}, "test")

		// Act by launching against a non-existent working directory.
		_, launchErr := svc.Launch(t.Context(), prepared, executionuc.LaunchRequest{
			AttemptID:    71,
			ID:           "sess-spawn-fail",
			PhysicalCWD:  filepath.Join(dir, "missing-cwd"),
			Agent:        "worker",
			Depth:        1,
			Epoch:        1,
			BackendID:    "",
			Observation:  "",
			SessionUsage: mo.None[execution.SessionUsage](),
		}, AllowPreparation(t))

		// Assert Launch returns the spawn error and closes the prepared session.
		require.Error(t, launchErr)
	})
}

// workerRole supplies the common generic role for the process fixtures.
func workerRole() policy.Agent {
	return policy.Agent{
		MemoryScope:      memory.ScopeNone,
		MaxWaitSeconds:   mo.None[int](),
		Permissions:      policy.Permissions{},
		InitialWorkflow:  mo.None[string](),
		Backend:          "std",
		Description:      "worker",
		Model:            "",
		Thinking:         "",
		Instructions:     "",
		InstructionsFile: "",
		Tools:            nil,
		ExcludeTools:     nil,
		Tags:             nil,
		IdleTTLSeconds:   0,
		Settings:         nil,
	}
}
