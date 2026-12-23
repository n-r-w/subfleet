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
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
	"github.com/n-r-w/subfleet/internal/usecase/transcript"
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
		Attempt:    execution.Acknowledged,
		LastSeq:    lastSeq,
		HasRuntime: hasRuntime,
		Outcome:    outcome,
		Response:   response,
		Failure:    failure,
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

// TestListProjectsDerivesIdentityAndSortsDeterministically checks git/.git/bare/dir derivation and sort tie-breakers.
func TestListProjectsDerivesIdentityAndSortsDeterministically(t *testing.T) {
	t.Parallel()
	// Arrange projects covering standard .git, bare git dir, plain dir, active priority, and identical timestamps.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)

	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	source.EXPECT().InspectLiveFaults().Return(
		map[string]delegation.View{
			"sf-fault": makeSessionView(
				"sf-fault", "", "", "", execution.Error, 7, false,
				mo.None[execution.Outcome](), mo.None[string](), mo.None[execution.FailureError](),
			),
		},
	)
	repo.EXPECT().ListProjects(gomock.Any(), []FaultOverride{
		{SessionID: "sf-fault", Expected: execution.Version{
			Revision:  7,
			AttemptID: 1,
		}, Status: execution.Error},
	}).Return([]ProjectRow{
		{
			ProjectGitDir:    "",
			ProjectDir:       "/srv/plain-b",
			TotalCount:       2,
			ActiveCount:      0,
			ErrorCount:       0,
			FaultCount:       0,
			LatestActivityAt: now,
		},
		{
			ProjectGitDir:    "",
			ProjectDir:       "/srv/plain-a",
			TotalCount:       2,
			ActiveCount:      0,
			ErrorCount:       0,
			FaultCount:       0,
			LatestActivityAt: now,
		},
		{
			ProjectGitDir:    "/repos/alpha/.git",
			ProjectDir:       "",
			TotalCount:       5,
			ActiveCount:      1,
			ErrorCount:       1,
			FaultCount:       1,
			LatestActivityAt: now.Add(-1 * time.Hour),
		},
		{
			ProjectGitDir:    "/repos/bare.git",
			ProjectDir:       "",
			TotalCount:       1,
			ActiveCount:      0,
			ErrorCount:       0,
			FaultCount:       0,
			LatestActivityAt: now.Add(5 * time.Minute),
		},
	}, nil)

	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "")

	// Act by listing projects through MonitorUsecase.
	projects, err := svc.ListProjects(t.Context())

	// Assert active-first, newest activity, key ASC tie-break, and canonical name/path/kind derivation.
	require.NoError(t, err)
	require.Len(t, projects, 4)

	require.Equal(t, webcontroller.ProjectKindGit, projects[0].Kind)
	require.Equal(t, "alpha", projects[0].Name)
	require.Equal(t, "/repos/alpha", projects[0].Path)
	require.Equal(t, projectid.Key("/repos/alpha/.git", ""), projects[0].Key)

	require.Equal(t, webcontroller.ProjectKindGit, projects[1].Kind)
	require.Equal(t, "bare.git", projects[1].Name)
	require.Equal(t, "/repos/bare.git", projects[1].Path)

	require.Less(t, projects[2].Key, projects[3].Key)
	require.Equal(t, webcontroller.ProjectKindDir, projects[2].Kind)
	require.Equal(t, webcontroller.ProjectKindDir, projects[3].Kind)
}

// TestListProjectSessionsResolvesKeyAndOverlaysLiveFault verifies key lookup, unknown project error, and fault overlay.
func TestListProjectSessionsResolvesKeyAndOverlaysLiveFault(t *testing.T) {
	t.Parallel()
	// Arrange one known project with a committed failure + live write fault and one unknown project lookup.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)

	now := time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC)
	gitDir := "/repos/demo/.git"
	key := projectid.Key(gitDir, "")

	committedErr := execution.FailureError{
		Code:           "turn_failed",
		Cause:          errors.New("original turn failure"),
		Uncertain:      false,
		MayHaveEffects: false,
	}
	writeFaultErr := execution.FailureError{
		Code:           "storage_error",
		Cause:          errors.New("disk full"),
		Uncertain:      true,
		MayHaveEffects: true,
	}

	faultMap := map[string]delegation.View{
		"sf-1": makeSessionView(
			"sf-1", "", "", "", execution.Error, 3, false,
			mo.Some(execution.Failed), mo.None[string](), mo.Some(writeFaultErr),
		),
		"sf-2": makeSessionView(
			"sf-2", "", "", "", execution.Error, 2, false,
			mo.Some(execution.Failed), mo.None[string](), mo.Some(writeFaultErr),
		),
	}

	source.EXPECT().InspectLiveFaults().Return(faultMap)
	repo.EXPECT().ListProjects(gomock.Any(), gomock.Any()).Return([]ProjectRow{
		{
			ProjectGitDir:    gitDir,
			ProjectDir:       "",
			TotalCount:       2,
			ActiveCount:      0,
			ErrorCount:       0,
			FaultCount:       0,
			LatestActivityAt: now,
		},
	}, nil)

	source.EXPECT().InspectLiveFaults().Return(faultMap)
	repo.EXPECT().ListProjects(gomock.Any(), gomock.Any()).Return([]ProjectRow{
		{
			ProjectGitDir:    gitDir,
			ProjectDir:       "",
			TotalCount:       2,
			ActiveCount:      0,
			ErrorCount:       2,
			FaultCount:       2,
			LatestActivityAt: now,
		},
	}, nil)
	repo.EXPECT().ListProjectSessions(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ any, q ProjectSessionsQuery) (ProjectSessionsResult, error) {
			require.Equal(t, gitDir, q.ProjectGitDir)
			require.Empty(t, q.ProjectDir)
			require.Len(t, q.Faults, 2)
			return ProjectSessionsResult{
				Found: true,
				Project: ProjectRow{
					ProjectGitDir:    gitDir,
					ProjectDir:       "",
					TotalCount:       2,
					ActiveCount:      0,
					ErrorCount:       2,
					FaultCount:       2,
					LatestActivityAt: now,
				},
				AvailableRoles: []string{"coder", "reviewer"},
				TotalMatching:  2,
				TotalGroups:    1,
				HasMore:        false,
				Sessions: []SessionRecord{
					{
						TranscriptCursor: 0,
						Waiting:          false,
						View: makeSessionView(
							"sf-1", "loc-1", "coder", "task 1", execution.Running, 3, false,
							mo.None[execution.Outcome](), mo.None[string](), mo.Some(committedErr),
						),
						Owner:              "orch-1",
						RootOrchestratorID: "orch-1",
						ParentSessionID:    mo.None[string](),
						Initiator:          "orchestrator",
						Backend:            "local",
						Driver:             "pi_rpc",
						CWD:                "/repos/demo",
						PhysicalCWD:        "/repos/demo",
						ProjectGitDir:      gitDir,
						ProjectDir:         "",
						CreatedAt:          now.Add(-time.Hour),
						UpdatedAt:          now,
						LastActivityAt:     now,
						TurnStartedAt:      mo.None[time.Time](),
						LastTurnAt:         mo.None[time.Time](),
						LatestActivityAt:   now,
						HasWriteFault:      true,
						ContextOnly:        false,
						Launch:             driver.SavedLaunch{},
					},
					{
						TranscriptCursor: 0,
						Waiting:          false,
						View: makeSessionView(
							"sf-2", "loc-2", "reviewer", "task 2", execution.Idle, 2, false,
							mo.Some(execution.Completed), mo.None[string](), mo.None[execution.FailureError](),
						),
						Owner:              "orch-1",
						RootOrchestratorID: "orch-1",
						ParentSessionID:    mo.None[string](),
						Initiator:          "orchestrator",
						Backend:            "local",
						Driver:             "pi_rpc",
						CWD:                "/repos/demo",
						PhysicalCWD:        "/repos/demo",
						ProjectGitDir:      gitDir,
						ProjectDir:         "",
						CreatedAt:          now.Add(-2 * time.Hour),
						UpdatedAt:          now.Add(-time.Minute),
						LastActivityAt:     now.Add(-time.Minute),
						TurnStartedAt:      mo.None[time.Time](),
						LastTurnAt:         mo.None[time.Time](),
						LatestActivityAt:   now.Add(-time.Minute),
						HasWriteFault:      true,
						ContextOnly:        false,
						Launch:             driver.SavedLaunch{},
					},
				},
			}, nil
		},
	)

	svc := New(repo, source, nil, NewMockFileGrantIssuer(ctrl), "")

	// Act for unknown project and known project.
	_, unknownErr := svc.ListProjectSessions(t.Context(), webcontroller.ProjectSessionsQuery{
		ProjectKey: "p_0000000000000000",
		Status:     mo.None[execution.Status](),
		Role:       mo.None[string](),
		Query:      mo.None[string](),
		Limit:      50,
		Offset:     0,
	})
	page, err := svc.ListProjectSessions(t.Context(), webcontroller.ProjectSessionsQuery{
		ProjectKey: key,
		Status:     mo.None[execution.Status](),
		Role:       mo.None[string](),
		Query:      mo.None[string](),
		Limit:      50,
		Offset:     0,
	})

	// Assert ErrUnknownProject on missing key and exact overlay semantics on known project.
	require.ErrorIs(t, unknownErr, webcontroller.ErrUnknownProject)
	require.NoError(t, err)
	require.Equal(t, key, page.Project.Key)
	require.Equal(t, int64(2), page.Summary.Total)
	require.Equal(t, int64(2), page.Summary.Errored)
	require.Equal(t, int64(2), page.Summary.Faulted)
	require.Equal(t, []string{"coder", "reviewer"}, page.AvailableRoles)
	require.Len(t, page.Sessions, 2)

	require.Equal(t, execution.Error, page.Sessions[0].Status)
	require.Equal(t, mo.Some(execution.Failed), page.Sessions[0].Outcome)
	require.True(t, page.Sessions[0].HasWriteFault)
	require.Equal(t, "turn_failed", page.Sessions[0].Failure.MustGet().Code)
	require.Equal(t, "storage_error", page.Sessions[0].WriteFault.MustGet().Code)

	require.Equal(t, execution.Error, page.Sessions[1].Status)
	require.Equal(t, mo.Some(execution.Completed), page.Sessions[1].Outcome)
	require.True(t, page.Sessions[1].HasWriteFault)
}

// TestGetSessionDetailBoundsHistoryProjectsTranscriptAndReadsLaunch checks detail loading, bounding, and projection.
func TestGetSessionDetailBoundsHistoryProjectsTranscriptAndReadsLaunch(t *testing.T) {
	t.Parallel()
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
		Points: nil,
		Record: SessionRecord{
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
			HasWriteFault:      false,
			ContextOnly:        false,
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
	svc := New(repo, source, launches, grants, "/injected")

	// Act on missing and valid session IDs.
	page := webcontroller.TimelinePage{
		Before: mo.None[int64](),
		After:  mo.None[int64](),
		Limit:  50,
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
	// Arrange the shared transcript shape also used by watch: sole output is stored as the preview.
	entry := fileEntry(transcript.Tool, "", nil)
	entry.Detail = "line one\n  line two"
	entry.SoleResult = true
	monitor := New(nil, nil, nil, nil, "")

	// Act by mapping that entry for both Web transports.
	mapped := monitor.mapTranscriptEntry(&entry, "session", "/app")

	// Assert Web gets a lossless result and there is no fabricated subject.
	require.Equal(t, "line one\n  line two", mapped.Result)
	require.Equal(t, entry.Detail, mapped.Detail)
	require.Empty(t, mapped.Subject)
	require.Empty(t, entry.Result)
}

// TestMapTranscriptEntryPreservesAllSubagentAndToolFields verifies full mapping of tool args and 24 subagent fields.
func TestMapTranscriptEntryPreservesAllSubagentAndToolFields(t *testing.T) {
	t.Parallel()
	// Arrange a transcript.Entry with tool args and all SubagentCall collections populated.
	now := time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC)
	src := transcript.Entry{
		Index:        4,
		Kind:         transcript.Subagent,
		Hidden:       false,
		TurnNumber:   2,
		CreatedAt:    now,
		CompletedAt:  mo.Some(now.Add(time.Second)),
		Settlement:   transcript.SettlementInterrupted,
		EventKind:    execution.Output,
		Outcome:      execution.Stopped,
		ToolName:     "subagent_wait",
		ToolServer:   "",
		WorkflowCall: mo.None[subfleetmcp.WorkflowCall](),
		ToolState:    transcript.ToolSucceeded,
		Text:         "text",
		Detail:       "detail",
		Subject:      "first\n  second",
		SoleResult:   false,
		Result:       "result",
		ToolArgs:     []transcript.ToolArgument{{Key: "mode", Value: "all"}},
		Workflow:     mo.None[workflow.Event](),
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
	svc := New(nil, nil, nil, NewMockFileGrantIssuer(gomock.NewController(t)), "")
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
	// Arrange a launch reader that returns an error and a repo error check.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	source := NewMockSessionSource(ctrl)

	repoErr := errors.New("sqlite busy")
	source.EXPECT().InspectLiveFaults().Return(map[string]delegation.View{})
	repo.EXPECT().ListProjects(gomock.Any(), nil).Return(nil, repoErr)

	svc := New(repo, source, map[driver.Kind]LaunchReader{
		driver.PiRPC: func(_ driver.SavedLaunch) (driver.LaunchSelection, error) {
			return driver.LaunchSelection{}, errors.New("corrupt snapshot")
		},
	}, NewMockFileGrantIssuer(ctrl), "")

	// Act by inspecting launch on a corrupted record and calling ListProjects on repo error.
	sel := svc.inspectLaunch(t.Context(), &SessionRecord{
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
		HasWriteFault:      false,
		ContextOnly:        false,
		Launch: driver.SavedLaunch{
			Snapshot:        []byte("{"),
			HasManagedAgent: false,
		},
	})
	_, err := svc.ListProjects(t.Context())

	// Assert corrupt launch degrades to zero selection and repo error propagates.
	require.Empty(t, sel.Model)
	require.Empty(t, sel.Thinking)
	require.ErrorIs(t, err, repoErr)
}
