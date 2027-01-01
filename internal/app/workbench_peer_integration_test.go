//go:build integration

package app

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

type fixtureOpen struct {
	request        uc.ManagedOpen
	events         chan<- uc.DriverEvent
	commandStarted <-chan struct{}
	steerStarted   <-chan struct{}
}

// saveCrashImage takes a transactionally consistent database snapshot, including the WAL.
func saveCrashImage(t *testing.T, ctx context.Context, from, to string) {
	t.Helper()
	const file = "subfleet.db"
	db, err := sql.Open("sqlite", filepath.Join(from, file))
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	_, err = db.ExecContext(ctx, "VACUUM INTO ?", filepath.Join(to, file))
	require.NoError(t, err)
}

func managedWorkspace(t *testing.T) (dir, flows, cfgPath string) {
	t.Helper()
	dir = t.TempDir()
	flows = t.TempDir()
	require.NoError(
		t,
		os.WriteFile(
			filepath.Join(flows, "audit.yml"),
			[]byte("description: Audit\nstages: [{id: work, initial: true, final: true, goal: Review, prompt: Check}]"),
			0o600,
		),
	)
	require.NoError(
		t,
		os.WriteFile(
			filepath.Join(flows, "build.yml"),
			[]byte("description: Build\nstages: [{id: work, initial: true, final: true, goal: Build, prompt: Build}]"),
			0o600,
		),
	)
	cfgPath = filepath.Join(dir, "subfleet.yaml")
	require.NoError(t, os.WriteFile(cfgPath, fmt.Appendf(nil, `server: {port: 0, state_dir: state}
workflows_dir: %q
backends:
  root: {type: codex}
  fake: {type: pi, bin: %q}
agents: {worker: {backend: fake, description: Worker}}
orchestrator:
  agents: [worker]
  workflows: [audit, build]
  managed: {review: {backend: root, model: test, instructions: Shared}}
`, flows, writeFakePiCLI(t, dir)), 0o600))

	return dir, flows, cfgPath
}

func provisionalTarget(scenario string) bool {
	return scenario == "stop-tool" || scenario == "stop-tool-observed" ||
		scenario == "stop-unproven" || scenario == "provisional-ok"
}

func managedPeer(
	t *testing.T,
	dir, scenario string,
) (peer *MockManagedDriver, opened chan fixtureOpen, submitted chan uc.Input, submittedDone chan error) {
	t.Helper()
	ctrl := gomock.NewController(t)
	peer = NewMockManagedDriver(ctrl)
	handle := NewMockAgentHandle(ctrl)
	var live uc.AgentHandle = handle
	if scenario == "steer-checkout-loss" {
		live = struct {
			*MockAgentHandle
			*MockManagedSteerer
		}{
			MockAgentHandle:    handle,
			MockManagedSteerer: NewMockManagedSteerer(ctrl),
		}
	}
	if scenario == "stop-images" || scenario == "auto-resume" {
		selector := NewMockManagedSelector(ctrl)
		if scenario == "auto-resume" {
			selector.EXPECT().SelectSettings(gomock.Any(), chat.Selection{
				Model:    "vision",
				Thinking: "",
			}).Return(nil)
		}
		live = struct {
			*MockAgentHandle
			*MockManagedSelector
		}{
			MockAgentHandle:     handle,
			MockManagedSelector: selector,
		}
	}
	commandStarted := make(chan struct{})
	steerStarted := make(chan struct{})
	steerEvents := make(chan chan<- uc.DriverEvent, 1)
	if strings.HasPrefix(scenario, "compact-") {
		compactor := NewMockManagedCompactor(ctrl)
		live = struct {
			*MockAgentHandle
			*MockManagedCompactor
		}{
			MockAgentHandle:      handle,
			MockManagedCompactor: compactor,
		}
		if scenario == "compact-steer" {
			steerer := NewMockManagedSteerer(ctrl)
			steerer.EXPECT().Steer(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
				func(ctx context.Context, action chat.Action, _ []chat.ImageInput) error {
					effect := uc.NewBarrierEvent(uc.TurnEffect, 1).ForAttempt(action.AttemptID)
					effect.ItemID = action.ID
					if err := effect.Publish(ctx, <-steerEvents); err != nil {
						return err
					}
					close(steerStarted)
					return nil
				},
			)
			live = struct {
				*MockAgentHandle
				*MockManagedCompactor
				*MockManagedSteerer
			}{
				MockAgentHandle:      handle,
				MockManagedCompactor: compactor,
				MockManagedSteerer:   steerer,
			}
		}
		switch scenario {
		case "compact-pending-stop", "compact-pending-drain", "compact-reopen-lost", "compact-reopen-removed",
			"compact-reopen-recover-removed", "compact-turn-failed", compactTurnRecoverRemoved:
			// These operations must never reach the native compactor.
		default:
			compactor.EXPECT().Compact(gomock.Any()).DoAndReturn(func(ctx context.Context) error {
				close(commandStarted)
				select {
				case err := <-submittedDone:
					return err
				case <-ctx.Done():
					return ctx.Err()
				}
			})
		}
	}
	if scenario == "commands" || scenario == "pause" || strings.HasPrefix(scenario, "stop-command") {
		native := NewMockManagedCommander(ctrl)
		live = struct {
			*MockAgentHandle
			*MockManagedCommander
		}{
			MockAgentHandle:      handle,
			MockManagedCommander: native,
		}
		if scenario == "commands" {
			native.EXPECT().Command(gomock.Any(), chat.Action{
				Binding:            mo.None[chat.PromptBinding](),
				ID:                 "native",
				Images:             []chat.Image{},
				Kind:               chat.Native,
				Text:               "/new foo",
				AttemptID:          0,
				CapabilityRevision: 2,
			}).Return(nil).Times(1)
		} else {
			native.EXPECT().Command(gomock.Any(), gomock.Cond(func(a chat.Action) bool { return a.ID == "slow" })).
				DoAndReturn(func(ctx context.Context, _ chat.Action) error {
					close(commandStarted)
					select {
					case err := <-submittedDone:
						return err
					case <-ctx.Done():
						return ctx.Err()
					}
				})
		}
	}
	prepared := uc.PreparedLaunch{
		Driver:           driver.CodexAppServer,
		HandlerID:        "fixture",
		InstalledVersion: "1",
		Snapshot:         []byte(`{}`),
		ManagedAgent:     "",
	}
	opened = make(chan fixtureOpen, 1)
	submitted = make(chan uc.Input, 1)
	submittedDone = make(chan error, 1)
	if scenario == "stop-before-resume" || scenario == "drain-before-resume" {
		// Fail an unexpected recovery before the fixture can block on bridge readiness.
		peer.EXPECT().ValidateSaved(prepared).Return(errors.New("unexpected recovery")).MaxTimes(1)
	}
	if scenario == "prepare" {
		peer.EXPECT().
			PrepareManaged(gomock.Any(), gomock.Any(), dir).
			Return(uc.PreparedLaunch{}, errors.New("fixture unavailable")).
			Times(1)
	}
	peer.EXPECT().PrepareManaged(gomock.Any(), gomock.Any(), dir).Return(prepared, nil).Times(1)
	openCall := peer.EXPECT().
		OpenManaged(gomock.Any(), prepared, gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, _ uc.PreparedLaunch, r uc.ManagedOpen,
			events chan<- uc.DriverEvent,
		) (uc.AgentHandle, error) {
			if scenario == "auto-resume" && r.Request.AttemptID == 3 {
				return nil, errors.New("resume failed")
			}
			if scenario == "compact-steer" {
				steerEvents <- events
			}
			select {
			case opened <- fixtureOpen{
				request:        r,
				events:         events,
				commandStarted: commandStarted,
				steerStarted:   steerStarted,
			}:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if scenario == "compact-reopen-removed" && r.Request.Epoch > 1 {
				select {
				case <-submittedDone:
					return nil, workspace.ErrWorktreeRemoved
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if r.Request.BackendID == "" && !provisionalTarget(scenario) {
				if err := uc.NewBackendBoundEvent(r.Request.Epoch, "native").Publish(ctx, events); err != nil {
					return nil, err
				}
			}
			return live, nil
		})
	if scenario == compactTurnRecoverRemoved {
		openCall.Times(1)
	} else {
		openCall.AnyTimes()
	}
	switch {
	case scenario == "archive-idle-close-error":
		handle.EXPECT().Close().Return(errors.New("managed close failed")).Times(1)
	case strings.HasPrefix(scenario, "archive-"):
		handle.EXPECT().Close().Return(nil).Times(1)
	default:
		handle.EXPECT().Close().Return(nil).AnyTimes()
	}
	switch scenario {
	case "stop", "stop-images", "compact-pending-stop":
		handle.EXPECT().Interrupt(gomock.Any()).Return(nil, nil)
	case "archive-stopped":
		event := uc.NewSettlementEvent(1, execution.Settlement{
			Response:     "",
			Failure:      context.Canceled,
			Stopped:      true,
			NonResumable: false,
		}).ForAttempt(1)
		handle.EXPECT().Interrupt(gomock.Any()).Return([]uc.DriverEvent{event}, nil)
	case "drain", "archive-drain", "compact-pending-drain":
		event := uc.NewSettlementEvent(1, execution.Settlement{
			Response:     "natural",
			Failure:      nil,
			Stopped:      false,
			NonResumable: false,
		}).ForAttempt(1)
		handle.EXPECT().Interrupt(gomock.Any()).Return([]uc.DriverEvent{event}, nil)
	case "stop-error", "stop-retained", "archive-interrupt-error":
		handle.EXPECT().Interrupt(gomock.Any()).Return(nil, errors.New("interrupt refused"))
	}
	submissions := 1
	if scenario == "stop-starting" || strings.HasPrefix(scenario, "compact-stop") ||
		scenario == "compact-archive" || scenario == "compact-delete" {
		submissions = 0
	}
	if scenario == "compact-idle" || scenario == "compact-busy" || scenario == "compact-steer" ||
		scenario == "compact-reopen-success" ||
		scenario == "compact-reopen-recover" {
		submissions = 2
	}
	if scenario == "fifo" {
		submissions = 6
	}
	if scenario == "pause" {
		submissions = 6
	}
	if scenario == "auto-resume" || scenario == "unsent" || scenario == "effect-first" || scenario == "wake-first" ||
		scenario == "steer-checkout-loss" {
		submissions++
	}
	handle.EXPECT().
		Submit(gomock.Any(), gomock.Any(), false).
		DoAndReturn(func(ctx context.Context, in uc.Input, _ bool) error {
			select {
			case submitted <- in:
			case <-ctx.Done():
				return ctx.Err()
			}
			select {
			case err := <-submittedDone:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		}).
		Times(submissions)

	if strings.HasPrefix(scenario, "compact-reopen-") {
		resumes := 1
		if scenario == "compact-reopen-recover" {
			resumes++
		}
		peer.EXPECT().ValidateSaved(prepared).Return(nil).Times(resumes)
		peer.EXPECT().PrepareResume(gomock.Any(), prepared, dir).Return(prepared, nil).Times(resumes)
		if scenario != "compact-reopen-removed" {
			handle.EXPECT().ConfirmResume(gomock.Any(), gomock.Any()).Return(nil).Times(resumes)
		}
	}
	if scenario == "auto-resume" {
		peer.EXPECT().ValidateSaved(prepared).Return(nil).Times(2)
		peer.EXPECT().PrepareResume(gomock.Any(), prepared, dir).Return(prepared, nil).Times(2)
		handle.EXPECT().ConfirmResume(gomock.Any(), gomock.Any()).Return(nil)
	}
	if scenario == "restart" || scenario == "unsent" || scenario == "drain" || scenario == "stop-images" ||
		scenario == "resume-before-stop" ||
		scenario == "stop-tool" || scenario == "stop-tool-observed" ||
		scenario == "provisional-ok" || scenario == "non-resumable" {
		peer.EXPECT().ValidateSaved(prepared).Return(nil).Times(1)
		peer.EXPECT().PrepareResume(gomock.Any(), prepared, dir).Return(prepared, nil).Times(1)
		handle.EXPECT().ConfirmResume(gomock.Any(), gomock.Any()).Return(nil).Times(1)
	}
	if scenario == "stop-unproven" {
		peer.EXPECT().ValidateSaved(prepared).Return(nil).Times(2)
		peer.EXPECT().PrepareResume(gomock.Any(), prepared, dir).Return(prepared, nil).Times(1)
		handle.EXPECT().ConfirmResume(gomock.Any(), gomock.Any()).Return(errors.New("provisional missing")).Times(1)
	}
	return peer, opened, submitted, submittedDone
}

func verifyTaskStream(
	t *testing.T,
	ctx context.Context,
	daemon *Service,
	client *operator.ClientWithResponses,
	id string,
	view *operator.WebTaskResponse,
) {
	t.Helper()
	// Assert title overrides, gap detection and resume from a terminal activity ID.
	renamed, e := client.RenameTaskWithResponse(ctx, id, operator.WebTitle{
		OperationId: "title",
		Title:       "Review",
	})
	require.NoError(t, e)
	require.NotNil(t, renamed.JSON202)
	current, err := client.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
	require.NoError(t, err)
	require.Equal(t, "Review", current.JSON200.Task.Title)
	gap, gapReader := openSSEStream(
		t,
		ctx,
		"http://"+daemon.Addr()+"/api/v1/web/stream?task="+id+"&after_seq=99999",
		"",
		nil,
	)
	requireSSEConnected(t, gapReader)
	for {
		f := readSSEFrame(t, gapReader)
		if f.event == "task_reset" {
			require.Empty(t, f.id)
			break
		}
	}
	require.NoError(t, gap.Body.Close())
	resp, r := openSSEStream(
		t,
		ctx,
		"http://"+daemon.Addr()+"/api/v1/web/stream?task="+id,
		"",
		http.Header{"Last-Event-ID": {fmt.Sprint(view.Cursor - 1)}},
	)
	defer func() { _ = resp.Body.Close() }()
	requireSSEConnected(t, r)
	for {
		f := readSSEFrame(t, r)
		if f.event == "task_activity" {
			var event operator.WebTaskActivity
			require.NoError(t, json.Unmarshal([]byte(f.data), &event))
			require.Equal(t, fmt.Sprint(view.Cursor), f.id)
			require.Equal(t, "[full](subfleet.yaml) [report](report.md)", *event.Chat.Text)
			require.NotNil(t, event.Chat.FileLinks)
			fold := slices.IndexFunc(view.Timeline, func(row operator.WebTaskActivity) bool {
				return row.EndCursor != nil && *row.EndCursor == event.Cursor
			})
			require.NotEqual(t, -1, fold)
			require.Equal(t, view.Timeline[fold].Chat.FileLinks, event.Chat.FileLinks)
			require.Len(t, *event.Chat.FileLinks, 2)
			link := (*event.Chat.FileLinks)[0]
			file, readErr := client.GetWebFileWithResponse(ctx, link.Token)
			require.NoError(t, readErr)
			require.NotNil(t, file.JSON200)
			require.Equal(t, filepath.Join(*view.Task.PhysicalCwd, "subfleet.yaml"), file.JSON200.Path)
			require.Equal(t, "reply", event.Chat.ItemId)

			// Arrange a linked report containing a relative reference to the same file.
			report := filepath.Join(*view.Task.PhysicalCwd, "report.md")
			require.NoError(t, os.WriteFile(report, []byte("[config](subfleet.yaml)"), 0o600))
			// Act by following the managed answer to Markdown.
			doc, readErr := client.GetWebFileWithResponse(ctx, (*event.Chat.FileLinks)[1].Token)
			require.NoError(t, readErr)
			require.NotNil(t, doc.JSON200)
			// Assert direct and nested links share the task origin and grant.
			require.NotNil(t, doc.JSON200.FileLinks)
			require.Len(t, *doc.JSON200.FileLinks, 1)
			require.Equal(t, link.Token, (*doc.JSON200.FileLinks)[0].Token)
			require.Equal(t, operator.WebFileOrigin{
				Kind: operator.WebFileOriginTask,
				Id:   id,
			}, doc.JSON200.Origin)
			require.Equal(t, doc.JSON200.Origin, file.JSON200.Origin)
			break
		}
	}
}

func exerciseManagedCalls(
	t *testing.T,
	ctx context.Context,
	scenario, dir string,
	open fixtureOpen,
	snapshot func() *operator.WebTaskResponse,
	barrier func(uc.DriverEventKind) error,
) {
	t.Helper()
	if scenario == "tool" || scenario == "restart" || scenario == "discovery" || provisionalTarget(scenario) {
		// Act before any driver output. Only an attributable effect can prove execution.
		session := connectManagedTestMCP(t, ctx, open.request.DaemonURL+mcpwire.Path, open.request.Proof)
		defer func() { _ = session.Close() }()
		callMCPTool(t, ctx, session, "init", map[string]any{})
		if scenario != "discovery" && scenario != "stop-unproven" && scenario != "provisional-ok" {
			callMCPTool(
				t,
				ctx,
				session,
				"subagent_start",
				map[string]any{
					"orchestrator_token": "managed",
					"subagent":           "worker",
					"cwd":                dir,
					"description":        "Child",
					"prompt":             "Go",
				},
			)
		}
		if scenario == "tool" {
			// Act through a verified wait before any parent output; the child work must not block on parent acceptance.
			callMCPTool(
				t,
				ctx,
				session,
				"subagent_wait",
				map[string]any{"orchestrator_token": "managed", "session_ids": []string{"sf-1"}},
			)
		}
		if scenario != "stop-tool" {
			require.NoError(t, barrier(uc.RefreshEvidence))
		}
		if scenario == "tool" {
			checkOutputBeforeWait(t, ctx, open, session, snapshot)
		}
	}
	if scenario == "workflow" {
		// Act with a committed workflow effect before native acceptance.
		session := connectManagedTestMCP(t, ctx, open.request.DaemonURL+mcpwire.Path, open.request.Proof)
		defer func() { _ = session.Close() }()
		run := snapshot().Workflows[0]
		callMCPTool(
			t,
			ctx,
			session,
			"workflow_exit",
			map[string]any{
				"orchestrator_token": "managed",
				"run_id":             run.RunId,
				"revision":           run.Revision,
				"reason":             "done",
			},
		)
		require.NoError(t, barrier(uc.RefreshEvidence))

		// Act on the bound connection with a different directory supplied by the assistant.
		callMCPTool(t, ctx, session, "workflow_activate", map[string]any{
			"orchestrator_token": "managed", "workflow_id": "build", "cwd": t.TempDir(),
		})
		found := callMCPTool(t, ctx, session, "workflow_find", map[string]any{
			"orchestrator_token": "managed", "cwd": dir,
		})

		// Assert the new run is discoverable in the reviewed physical workspace.
		require.Len(t, found["runs"], 1)
	}
}
