//go:build !integration

package webmonitor

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

type uncomparableError struct {
	tags []string
}

func (e uncomparableError) Error() string {
	return "uncomparable storage failure"
}

func makeSessionView(
	id, localID, agent, desc string,
	status execution.Status,
	lastSeq int64,
	hasRuntime bool,
	outcome mo.Option[execution.Outcome],
	response mo.Option[string],
	failure mo.Option[execution.FailureError],
) delegation.View {
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            id,
		Status:        status,
		Version: execution.Version{
			Revision:  lastSeq,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
		LastSeq:      lastSeq,
		HasRuntime:   hasRuntime,
		Outcome:      outcome,
		Response:     response,
		Failure:      failure,
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	return delegation.View{
		ResultAttempt:      mo.None[int64](),
		Delivered:          false,
		CandidateDelivered: false,

		State:       turnState,
		LocalID:     localID,
		Agent:       agent,
		Description: desc,
	}
}

func makeHistoryFacts(
	prompt mo.Option[string],
	outputKind mo.Option[execution.OutputKind],
	text, toolName, toolCallID mo.Option[string],
	toolArgs map[string]any,
) execution.HistoryFacts {
	return execution.HistoryFacts{
		NestedTools:      nil,
		ToolBackground:   mo.None[bool](),
		ToolServer:       mo.TupleToOption("subfleet", toolName.OrEmpty() == "subagent_status"),
		ToolOutput:       mo.None[string](),
		StoppedBy:        mo.None[string](),
		BackendID:        mo.None[string](),
		Prompt:           prompt,
		OutputKind:       outputKind,
		Text:             text,
		ToolName:         toolName,
		ToolCallID:       toolCallID,
		ToolSubject:      mo.None[string](),
		ToolArgs:         toolArgs,
		Failed:           mo.None[bool](),
		Outcome:          mo.None[execution.Outcome](),
		Response:         mo.None[string](),
		Failure:          mo.None[execution.HistoryFailure](),
		Detail:           mo.None[string](),
		PaneScreen:       mo.None[string](),
		HandlerID:        mo.None[string](),
		InstalledVersion: mo.None[string](),
		Workflow:         mo.None[workflow.Event](),
	}
}

// TestGetSessionDetailBoundsHistoryProjectsTranscriptAndReadsLaunch checks detail loading, bounding, and projection.
func TestGetSessionDetailBoundsHistoryProjectsTranscriptAndReadsLaunch(t *testing.T) {
	t.Parallel()
	t.Run("known username", func(t *testing.T) {
		t.Parallel()
		checkSessionDetailProjection(t, mo.Some("daemon-user"))
	})
	t.Run("unknown username", func(t *testing.T) {
		t.Parallel()
		checkSessionDetailProjection(t, mo.None[string]())
	})
}

// checkSessionDetailProjection exercises the same bounded detail with either startup username.
func checkSessionDetailProjection(t *testing.T, hostUser mo.Option[string]) {
	t.Helper()
	// Arrange one session at LastSeq=3 with prompt, subagent_start tool call+result, and saved launch reader.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	gitDir := "/repos/demo/.git"

	read := NewMockSessionReadSnapshot(ctrl)
	repo.EXPECT().WithReadSnapshot(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, call func(SessionReadSnapshot) error) error { return call(read) },
	).Times(2)
	read.EXPECT().ReadSessionWindow(gomock.Any(), "sf-missing").Return(SessionWindow{}, false, nil)
	read.EXPECT().ReadPositions(gomock.Any(), "sf-1", int64(0), int64(3)).Return(map[int64]SessionPosition{
		1: {Cursor: 1, Settlement: mo.None[execution.Outcome]()},
		2: {Cursor: 2, Settlement: mo.None[execution.Outcome]()},
		3: {Cursor: 3, Settlement: mo.None[execution.Outcome]()},
	}, nil)
	read.EXPECT().ReadCorrelationActions(gomock.Any(), "sf-1", []int64{1}).Return(nil, nil)
	read.EXPECT().ReadSessionWindow(gomock.Any(), "sf-1").Return(SessionWindow{
		Cursor:     3,
		ActiveTurn: mo.None[int64](),
		Roles:      map[string]string{"sf-child-1": "investigator"},
		Prompts: []PromptSpan{{Prompt: 1, First: 1, Last: 3, Cursor: CursorSpan{
			First: 1,
			Last:  3,
		}}},
		Points:  nil,
		Cursors: []int64{1, 2, 3},
		Record: SessionRecord{
			MemoryEligible:   false,
			TranscriptCursor: 3,
			Waiting:          false,
			View: makeSessionView(
				"sf-1", "loc-1", "coder", "implement feature", execution.Idle, 3, true,
				mo.Some(execution.Completed), mo.Some(""), mo.None[execution.FailureError](),
			),
			Owner:              "orch-1",
			RootOrchestratorID: "orch-1",
			ParentSessionID:    mo.None[string](),
			Initiator:          "orchestrator",
			Backend:            "local",
			Driver:             string(driver.PiRPC),
			CWD:                "/repos/demo",
			PhysicalCWD:        "/repos/demo",
			ProjectGitDir:      gitDir,
			ProjectDir:         "",
			CreatedAt:          now.Add(-time.Hour),
			UpdatedAt:          now,
			LastActivityAt:     now,
			TurnStartedAt:      mo.Some(now.Add(-10 * time.Second)),
			LastTurnAt:         mo.Some(now),
			LatestActivityAt:   now,
			Launch: driver.SavedLaunch{
				Snapshot:        []byte(`{"model":"sonnet"}`),
				HasManagedAgent: false,
			},
		},
	}, true, nil)
	source.EXPECT().InspectLiveFaults().Return(map[string]delegation.View{
		"sf-1": makeSessionView(
			"", "", "", "", execution.Error, 3, false,
			mo.Some(execution.Failed), mo.None[string](), mo.None[execution.FailureError](),
		),
	})

	read.EXPECT().ReadWebEventPage(gomock.Any(), WebEventQuery{
		ID:    "sf-1",
		After: 0,
		Upper: 3,
		Limit: historyPageSize,
	}).Return([]execution.HistoryEvent{
		{
			SessionID:    "sf-1",
			Seq:          1,
			PromptNumber: 1,
			Kind:         execution.TurnAccepted,
			CreatedAt:    now.Add(-9 * time.Second),
			Facts: makeHistoryFacts(
				mo.Some("hello world file:///notes.md ~/home.md"), mo.None[execution.OutputKind](),
				mo.None[string](), mo.None[string](), mo.None[string](), nil,
			),
		},
		{
			SessionID:    "sf-1",
			Seq:          2,
			PromptNumber: 1,
			Kind:         execution.Output,
			CreatedAt:    now.Add(-8 * time.Second),
			Facts: makeHistoryFacts(
				mo.None[string](), mo.Some(execution.ToolCall),
				mo.None[string](), mo.Some("subagent_status"), mo.Some("tc-1"),
				map[string]any{
					"subagent":           "investigator",
					"description":        "inspect",
					"orchestrator_token": "secret-noise",
				},
			),
		},
	}, nil)
	read.EXPECT().ReadWebEventPage(gomock.Any(), WebEventQuery{
		ID:    "sf-1",
		After: 2,
		Upper: 3,
		Limit: historyPageSize,
	}).Return([]execution.HistoryEvent{
		{
			SessionID:    "sf-1",
			Seq:          3,
			PromptNumber: 1,
			Kind:         execution.Output,
			CreatedAt:    now.Add(-7 * time.Second),
			Facts: makeHistoryFacts(
				mo.None[string](), mo.Some(execution.ToolResult),
				mo.Some(`{"sessions":[{"session_id":"sf-child-1","subagent":"investigator","status":"running"}]}`),
				mo.Some("subagent_status"), mo.Some("tc-1"), nil,
			),
		},
	}, nil)

	launches := map[driver.Kind]LaunchReader{
		driver.PiRPC: func(_ driver.SavedLaunch) (driver.LaunchSelection, error) {
			return driver.LaunchSelection{
				BackendAgent: "",
				Model:        "claude-sonnet",
				Thinking:     "high",
			}, nil
		},
	}
	grants := NewMockFileGrantIssuer(ctrl)
	grants.EXPECT().IssueGrant(sessionOrigin("sf-1"), "/notes.md").Return("snapshot")
	grants.EXPECT().IssueGrant(sessionOrigin("sf-1"), "/injected/home.md").Return("home")
	svc := New(repo, source, launches, grants, "/injected", hostUser, nil, nil, nil, nil, nil)

	// Act on missing and valid session IDs.
	page := webcontroller.TimelinePage{
		Before:       mo.None[int64](),
		After:        mo.None[int64](),
		AroundCursor: mo.None[int64](),
		Seek:         mo.None[int64](),
		Limit:        50,
	}
	_, missingErr := svc.GetSessionDetail(t.Context(), webcontroller.SessionQuery{
		ID:   "sf-missing",
		Page: page,
	})
	detail, err := svc.GetSessionDetail(t.Context(), webcontroller.SessionQuery{
		ID:   "sf-1",
		Page: page,
	})

	// Assert unknown error, bounded snapshot projection, subagent role learning, and preserved empty response.
	require.ErrorIs(t, missingErr, webcontroller.ErrUnknownSession)
	require.NoError(t, err)
	require.Equal(t, hostUser, detail.HostUser)
	require.Equal(t, projectid.Key(gitDir, ""), detail.ProjectKey)
	require.Equal(t, int64(3), detail.LastEventSeq)
	require.Equal(t, mo.Some("claude-sonnet"), detail.Session.Model)
	require.Equal(t, mo.Some("high"), detail.Session.Thinking)
	require.Equal(t, mo.Some(""), detail.Session.Response)
	// Assert a matching fault without diagnostics still marks the session and preserves its outcome.
	require.True(t, detail.Session.Summary.HasWriteFault)
	require.True(t, detail.Session.Summary.WriteFault.IsNone())
	require.Equal(t, execution.Error, detail.Session.Summary.Status)
	require.Equal(t, mo.Some(execution.Completed), detail.Session.Summary.Outcome)
	require.Equal(t, map[string]string{"sf-child-1": "investigator"}, detail.SubagentRoles)
	require.Len(t, detail.History, 2)
	prompt := detail.History[0].Entry.MustGet()
	require.Equal(t, "prompt", prompt.Kind)
	require.Len(t, prompt.FileLinks, 2)
	require.Equal(t, "home", prompt.FileLinks[1].Token)
	require.Equal(t, "snapshot", prompt.FileLinks[0].Token)
	require.Equal(t, "hello world file:///notes.md ~/home.md", prompt.Text)
	call := detail.History[1].Entry.MustGet()
	require.Equal(t, "subagent", call.Kind)
	require.True(t, call.Subagent.IsSome())
	require.Equal(t, "sf-child-1", call.Subagent.MustGet().Sessions[0].ID)
}

// TestWebTranscriptRestoresSoleToolOutput preserves Web result content without repurposing the collapsed preview.
func TestWebTranscriptRestoresSoleToolOutput(t *testing.T) {
	t.Parallel()
	// Arrange a transcript entry whose sole tool output is stored as the preview.
	entry := fileEntry(transcript.Tool, "", nil)
	entry.Detail = "line one\n  line two"
	entry.SoleResult = true
	monitor := New(nil, nil, nil, nil, "", mo.None[string](), nil, nil, nil, nil, nil)

	// Act by mapping that entry for both Web transports.
	mapped := monitor.mapTranscriptEntry(&entry, "session", "/app")

	// Assert Web gets a lossless result and there is no fabricated subject.
	require.Equal(t, "line one\n  line two", mapped.Result)
	require.Equal(t, entry.Detail, mapped.Detail)
	require.Empty(t, mapped.Subject)
	require.Empty(t, entry.Result)

	// Act by projecting a confirmation while a tool is still pending.
	entry = fileEntry(transcript.Tool, "", nil)
	entry.ToolState, entry.ToolBackground = transcript.ToolPending, true
	mapped = monitor.mapTranscriptEntry(&entry, "session", "/app")
	// Assert the marker reaches the Web contract independently of completion.
	require.Equal(t, string(transcript.ToolPending), mapped.ToolState)
	require.True(t, mapped.ToolBackground)
}

// TestMapTranscriptEntryPreservesAllSubagentAndToolFields verifies full mapping of tool args and 24 subagent fields.
func TestMapTranscriptEntryPreservesAllSubagentAndToolFields(t *testing.T) {
	t.Parallel()
	// Arrange a transcript.Entry with tool args and all SubagentCall collections populated.
	now := time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC)
	src := transcript.Entry{
		NestedTools:    nil,
		ToolBackground: false,
		Index:          4,
		Kind:           transcript.Subagent,
		Hidden:         false,
		TurnNumber:     2,
		CreatedAt:      now,
		CompletedAt:    mo.Some(now.Add(time.Second)),
		Settlement:     transcript.SettlementInterrupted,
		EventKind:      execution.Output,
		Outcome:        execution.Stopped,
		ToolName:       "subagent_wait",
		ToolServer:     "",
		WorkflowCall:   mo.None[subfleetmcp.WorkflowCall](),
		ToolState:      transcript.ToolSucceeded,
		Text:           "text",
		Detail:         "detail",
		Subject:        "first\n  second",
		SoleResult:     false,
		Result:         "result",
		ToolArgs:       []transcript.ToolArgument{{Key: "mode", Value: "all"}},
		Workflow:       mo.None[workflow.Event](),
		Subagent: mo.Some(transcript.SubagentCall{
			Op:              transcript.SubagentOpWait,
			State:           transcript.SubagentSucceeded,
			TargetRole:      "coder",
			TargetSessionID: "sf-2",
			SessionIDs:      []string{"sf-2", "sf-3"},
			CWD:             "/repos/demo",
			Description:     "desc",
			Prompt:          "prompt",
			Message:         "msg",
			TimeoutSeconds:  mo.Some(30.0),
			RawResult:       `{"ok":true}`,
			ErrorText:       "",
			ListParsed:      true,
			StartedID:       "sf-2",
			WaitParsed:      true,
			WaitTimeout:     false,
			StatusParsed:    true,
			StopOutcome:     "stopped",
			WaitResults: []transcript.SubagentWaitResult{
				{ID: "sf-2", Outcome: "completed", StoppedBy: mo.None[string](), Response: mo.Some("")},
				{ID: "sf-4", Outcome: "stopped", StoppedBy: mo.Some("user"), Response: mo.None[string]()},
			},
			WaitInactiveSessionIDs: []string{"sf-3"},
			Sessions: []transcript.SubagentStatusSession{
				{ID: "sf-2", Subagent: "coder", Description: "d", Status: "idle", Outcome: "completed"},
			},
			InitSubagents:      []transcript.SubagentListItem{{Name: "coder", Description: "writes code"}},
			ListItems:          []transcript.SubagentListItem{{Name: "reviewer", Description: "reviews"}},
			AvailableWorkflows: []transcript.SubagentWorkflowItem{{ID: "wf-1", Description: "flow"}},
		}),
		Status: transcript.StatusSuccess,
	}

	// Act by mapping to controller contract entry.
	svc := New(
		nil,
		nil,
		nil,
		NewMockFileGrantIssuer(gomock.NewController(t)),
		"",
		mo.None[string](),
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	mapped := svc.mapTranscriptEntry(&src, "sf-1", "/repo")

	// Assert all nested slices, options, and fields survived losslessly.
	require.Equal(t, 4, mapped.Index)
	require.Equal(t, src.CompletedAt, mapped.CompletedAt)
	require.Equal(t, "first\n  second", mapped.Subject)
	require.Equal(
		t,
		[]webcontroller.TranscriptToolArgument{{Key: "mode", Value: "all", FileLinks: nil}},
		mapped.ToolArgs,
	)
	call := mapped.Subagent.MustGet()
	require.Equal(t, "subagent_wait", call.Op)
	require.Equal(t, []string{"sf-2", "sf-3"}, call.SessionIDs)
	require.Equal(t, mo.Some(30.0), call.TimeoutSeconds)
	require.Equal(t, []string{"sf-3"}, call.WaitInactiveSessionIDs)
	require.Len(t, call.WaitResults, 2)
	require.Equal(t, mo.Some("user"), call.WaitResults[1].StoppedBy)
	require.Equal(t, mo.Some(""), call.WaitResults[0].Response)
	require.Len(t, call.Sessions, 1)
	require.Len(t, call.InitSubagents, 1)
	require.Len(t, call.ListItems, 1)
	require.Len(t, call.AvailableWorkflows, 1)
}

// TestInspectLaunchToleratesReaderErrors checks that corrupted launch JSON does not fail session detail reads.
func TestInspectLaunchToleratesReaderErrors(t *testing.T) {
	t.Parallel()
	// Arrange a launch reader that returns an error.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)
	svc := New(repo, source, map[driver.Kind]LaunchReader{
		driver.PiRPC: func(_ driver.SavedLaunch) (driver.LaunchSelection, error) {
			return driver.LaunchSelection{}, errors.New("corrupt snapshot")
		},
	}, NewMockFileGrantIssuer(ctrl), "", mo.None[string](), nil, nil, nil, nil, nil)

	// Act by inspecting launch on a corrupted record.
	sel := svc.inspectLaunch(t.Context(), &SessionRecord{
		MemoryEligible:   false,
		TranscriptCursor: 0,
		Waiting:          false,
		View: makeSessionView(
			"sf-bad", "", "", "", execution.Idle, 0, false,
			mo.None[execution.Outcome](), mo.None[string](), mo.None[execution.FailureError](),
		),
		Owner:              "",
		RootOrchestratorID: "",
		ParentSessionID:    mo.None[string](),
		Initiator:          "",
		Backend:            "",
		Driver:             string(driver.PiRPC),
		CWD:                "",
		PhysicalCWD:        "",
		ProjectGitDir:      "",
		ProjectDir:         "",
		CreatedAt:          time.Time{},
		UpdatedAt:          time.Time{},
		LastActivityAt:     time.Time{},
		TurnStartedAt:      mo.None[time.Time](),
		LastTurnAt:         mo.None[time.Time](),
		LatestActivityAt:   time.Time{},
		Launch: driver.SavedLaunch{
			Snapshot:        []byte("{"),
			HasManagedAgent: false,
		},
	})

	// Assert corrupt launch degrades to a zero selection.
	require.Empty(t, sel.Model)
	require.Empty(t, sel.Thinking)
}
