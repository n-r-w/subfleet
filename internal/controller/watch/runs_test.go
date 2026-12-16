//go:build !integration

package watch

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// TestRunNavigation checks compact paging and selection independently of the pinned, paused journal.
func TestRunNavigation(t *testing.T) {
	t.Parallel()
	// Arrange a long paused journal and a newer closure behind an active run.
	ctrl := gomock.NewController(t)
	m, journals := newTestModel(t, ctrl, "/project")
	m.Update(tea.WindowSizeMsg{Width: 24, Height: 16})
	stream, _ := newWatchTestStream(t)
	m.subscribe = func(Journal) *journalStream { return stream }
	m.key("p")
	m.Update(collection{
		sessions: []viewdata.Session{watchTestSession("sf-7", 10)},
		err:      nil,
	})
	apply := journals[m.selection.journal]
	m.Update(received{
		stream: stream,
		batch: Batch{
			Apply:    func() { apply(8, watchTestAnswerEntry(strings.Repeat("passage\n\n", 20))) },
			Admitted: false,
			Err:      nil,
			Closed:   false,
		},
	})
	m.move(historyPane, -4)
	top := m.selection.viewport.top
	require.Positive(t, top)
	run := viewdata.WorkflowRun{
		Agent:          mo.Some("reviewer"),
		Initiator:      "parent",
		OrchestratorID: mo.None[string](),
		RunID:          "ONE",
		WorkflowID:     "draft",
		StageID:        "check",
		StageSummary:   mo.None[string](),
		Description:    mo.None[string](),
		Status:         viewdata.WorkflowRunActive,
		Revision:       2,
		CWD:            "/alias",
		PhysicalCWD:    "/very/long/physical/path/WORKTREE",
		GitCommonDir:   mo.Some("/git"),
		CreatedAt:      time.Unix(1, 0).UTC(),
		UpdatedAt:      time.Unix(2, 0).UTC(),
		SessionID:      mo.Some("sf-88"),
		SuccessorID:    mo.None[string](),
		Events:         nil,
	}
	closed := run
	closed.Agent = mo.Some("qa")
	closed.RunID, closed.WorkflowID = "TWO", "new"
	closed.Status, closed.UpdatedAt = viewdata.WorkflowRunReplaced, time.Unix(3, 0).UTC()
	closed.SuccessorID = mo.Some("ONE")
	// Act by opening workflow details and evicting the journal from discovery.
	m.Update(runCollection{
		runs: []viewdata.WorkflowRun{run, closed},
		err:  nil,
	})
	m.key("w")
	m.Update(collection{})
	// Assert the latest summary is not the first active row and the selected details page to the end.
	frame := func() string { return ansi.Strip(m.View().Content) }
	require.Contains(t, frame(), "new")
	var pages strings.Builder
	for range 8 {
		previous := frame()
		pages.WriteString(previous)
		m.key("pgdown")
		if frame() == previous {
			break
		}
	}
	visible := strings.Join(strings.Fields(pages.String()), "")
	for _, fact := range []string{
		"draft", "check", "reviewer", "parent", "sf-88", "/alias", "WORKTREE", "/git", "00:01Z", "00:02Z",
	} {
		require.Contains(t, visible, fact)
	}
	// Act by paging back and moving the run while it changes position on refresh.
	for range 8 {
		m.key("pgup")
	}
	require.Contains(t, frame(), "draft")
	m.key("down")
	run.Status = viewdata.WorkflowRunExited
	m.Update(runCollection{
		runs: []viewdata.WorkflowRun{closed, run},
		err:  nil,
	})
	m.Update(runCollection{
		runs: nil,
		err:  io.ErrUnexpectedEOF,
	})
	// Assert refresh failure retains the chosen run and never moves or reopens history.
	require.Contains(t, frame(), io.ErrUnexpectedEOF.Error())
	require.Contains(t, frame(), "new")
	require.NotContains(t, frame(), "draft")
	require.Same(t, stream, m.selection.stream)
	require.Equal(t, int64(8), m.selection.journal.Cursor())
	require.Equal(t, top, m.selection.viewport.top)
	// Act by interrupting history while the journal is paused outside discovery.
	m.Update(received{
		stream: stream,
		batch: Batch{
			Apply:    nil,
			Admitted: false,
			Err:      io.EOF,
			Closed:   true,
		},
	})
	resumed, _ := newWatchTestStream(t)
	m.subscribe = func(journal Journal) *journalStream {
		require.Equal(t, int64(8), journal.Cursor())
		return resumed
	}
	m.Update(collection{})
	m.Update(received{
		stream: resumed,
		batch: Batch{
			Apply:    func() { apply(9, watchTestAnswerEntry("new event")) },
			Admitted: false,
			Err:      nil,
			Closed:   false,
		},
	})
	// Assert replay advances the cursor without moving the reading position.
	require.Equal(t, int64(9), m.selection.journal.Cursor())
	require.Equal(t, top, m.selection.viewport.top)
	// Act on actual denial of the run collection only.
	m.Update(runCollection{
		runs: nil,
		err:  fmt.Errorf("%w: denied", ErrDenied),
	})
	// Assert the affected data clears, but the omitted journal stays pinned.
	require.NotContains(t, frame(), "new")
	require.Same(t, resumed, m.selection.stream)
}

// TestRunsPanelListChronologyAndSessionJump checks the runs list, chronology pane, expand toggle, and Enter jump.
func TestRunsPanelListChronologyAndSessionJump(t *testing.T) {
	t.Parallel()

	// Arrange a wide terminal with one delegated run and one standalone run, each with transition history.
	ctrl := gomock.NewController(t)
	m, _ := newTestModel(t, ctrl, "/project")
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	stream, _ := newWatchTestStream(t)
	var openedID string
	origOpenJournal := m.openJournal
	m.openJournal = func(id string) Journal {
		openedID = id
		return origOpenJournal(id)
	}
	m.subscribe = func(Journal) *journalStream {
		return stream
	}
	sess := watchTestSession("sf-42", 10)
	m.Update(collection{
		sessions: []viewdata.Session{sess},
		err:      nil,
	})
	ts := time.Date(2026, 12, 14, 15, 4, 5, 0, time.UTC)
	delegated := viewdata.WorkflowRun{
		RunID:          "run-del",
		WorkflowID:     "subagent-analysis",
		StageID:        "deliver",
		StageSummary:   mo.Some("Deliver the verified analysis"),
		Description:    mo.None[string](),
		Status:         viewdata.WorkflowRunActive,
		Revision:       2,
		Initiator:      "orchestrator",
		OrchestratorID: mo.None[string](),
		Agent:          mo.Some("analyst"),
		SessionID:      mo.Some("sf-42"),
		SuccessorID:    mo.None[string](),
		CWD:            "/very/long/project/workspace",
		PhysicalCWD:    "/very/long/project/workspace",
		GitCommonDir:   mo.Some("/very/long/project/.git"),
		CreatedAt:      ts,
		UpdatedAt:      ts.Add(time.Minute),
		Events: []viewdata.WorkflowEvent{
			{
				RunID:      "run-del",
				WorkflowID: "subagent-analysis",
				Revision:   1,
				Kind:       viewdata.WorkflowInitial,
				From:       mo.None[viewdata.WorkflowStage](),
				To: mo.Some(viewdata.WorkflowStage{
					ID:      "synthesize",
					Summary: "Synthesize findings",
				}),
				Ground:              mo.None[string](),
				Basis:               mo.None[string](),
				Reason:              mo.None[string](),
				SuccessorID:         mo.None[string](),
				SuccessorWorkflowID: mo.None[string](),
				SuccessorStage:      mo.None[viewdata.WorkflowStage](),
				CreatedAt:           ts,
			},
			{
				RunID:      "run-del",
				WorkflowID: "subagent-analysis",
				Revision:   2,
				Kind:       viewdata.WorkflowTransition,
				From: mo.Some(viewdata.WorkflowStage{
					ID:      "synthesize",
					Summary: "Synthesize findings",
				}),
				To: mo.Some(viewdata.WorkflowStage{
					ID:      "deliver",
					Summary: "Deliver the verified analysis",
				}),
				Ground:              mo.None[string](),
				Basis:               mo.Some("Checked all call sites"),
				Reason:              mo.None[string](),
				SuccessorID:         mo.None[string](),
				SuccessorWorkflowID: mo.None[string](),
				SuccessorStage:      mo.None[viewdata.WorkflowStage](),
				CreatedAt:           ts.Add(time.Minute),
			},
		},
	}
	standalone := viewdata.WorkflowRun{
		RunID:          "run-stand",
		WorkflowID:     "plan",
		StageID:        "done",
		StageSummary:   mo.Some("Plan ready"),
		Description:    mo.None[string](),
		Status:         viewdata.WorkflowRunExited,
		Revision:       2,
		Initiator:      "orchestrator",
		OrchestratorID: mo.None[string](),
		Agent:          mo.None[string](),
		SessionID:      mo.None[string](),
		SuccessorID:    mo.None[string](),
		CWD:            "/very/long/standalone/path",
		PhysicalCWD:    "/very/long/standalone/path",
		GitCommonDir:   mo.None[string](),
		CreatedAt:      ts,
		UpdatedAt:      ts.Add(2 * time.Minute),
		Events: []viewdata.WorkflowEvent{
			{
				RunID:      "run-stand",
				WorkflowID: "plan",
				Revision:   1,
				Kind:       viewdata.WorkflowActivate,
				From:       mo.None[viewdata.WorkflowStage](),
				To: mo.Some(viewdata.WorkflowStage{
					ID:      "done",
					Summary: "Plan ready",
				}),
				Ground:              mo.None[string](),
				Basis:               mo.None[string](),
				Reason:              mo.None[string](),
				SuccessorID:         mo.None[string](),
				SuccessorWorkflowID: mo.None[string](),
				SuccessorStage:      mo.None[viewdata.WorkflowStage](),
				CreatedAt:           ts,
			},
			{
				RunID:      "run-stand",
				WorkflowID: "plan",
				Revision:   2,
				Kind:       viewdata.WorkflowExit,
				From: mo.Some(viewdata.WorkflowStage{
					ID:      "done",
					Summary: "Plan ready",
				}),
				To:                  mo.None[viewdata.WorkflowStage](),
				Ground:              mo.None[string](),
				Basis:               mo.None[string](),
				Reason:              mo.Some("User approved plan"),
				SuccessorID:         mo.None[string](),
				SuccessorWorkflowID: mo.None[string](),
				SuccessorStage:      mo.None[viewdata.WorkflowStage](),
				CreatedAt:           ts.Add(2 * time.Minute),
			},
		},
	}
	m.Update(runCollection{
		runs: []viewdata.WorkflowRun{delegated, standalone},
		err:  nil,
	})

	// Act by opening the runs view in default (collapsed) mode.
	m.key("w")
	frame := func() string { return ansi.Strip(m.View().Content) }
	collapsed := frame()

	// Assert both runs are visible in the left list and the selected run's chronology is shown without path clutter.
	for _, want := range []string{
		"Runs (2)",
		"subagent-analysis · deliver",
		"plan · done",
		"standalone",
		"From: synthesize · Synthesize findings",
		"To: deliver · Deliver the verified analysis",
		"Basis: Checked all call sites",
		"Enter: session",
	} {
		require.Contains(t, collapsed, want)
	}
	require.NotContains(t, collapsed, "run-del")
	require.NotContains(t, collapsed, "run-stand")
	require.NotContains(t, collapsed, "Directory: /very/long/project/workspace")
	require.NotContains(t, collapsed, "Git: /very/long/project/.git")

	// Act by pressing p to reveal technical paths and identifiers.
	m.key("p")
	expanded := frame()
	require.Contains(t, expanded, "Run: run-del")
	require.Contains(t, expanded, "Session: sf-42")
	require.Contains(t, expanded, "Directory: /very/long/project/workspace")
	require.Contains(t, expanded, "Git: /very/long/project/.git")
	m.key("p")

	// Act by selecting the standalone run and pressing Enter.
	m.key("down")
	require.Contains(t, frame(), "Reason: User approved plan")
	m.key("enter")
	// Assert Enter on a standalone run stays in runsView.
	require.Equal(t, runsView, m.view)

	// Act by moving back to the delegated run and pressing Enter.
	m.key("up")
	m.key("enter")
	// Assert Enter switches to sessionsView focused on the linked session's journal.
	require.Equal(t, sessionsView, m.view)
	require.Equal(t, historyPane, m.focus)
	require.Equal(t, "sf-42", openedID)
}

// TestRunSummaryFormatting checks the compact workflow header across active, closed, delegated, and standalone runs.
func TestRunSummaryFormatting(t *testing.T) {
	t.Parallel()

	// Arrange representative runs with full 26-character ULIDs that must stay out of the header summary.
	const (
		delegatedRunID  = "TJLHG3CIJIVSMJGHGQIEH7U6D6"
		standaloneRunID = "01JABCDEFGHJKMNPQRSTVWXYZ1"
		replacedRunID   = "01JABCDEFGHJKMNPQRSTVWXYZ2"
	)
	baseTime := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	makeRun := func(
		runID, workflow, stage string,
		status viewdata.WorkflowRunStatus,
		agent, sessionID mo.Option[string],
		updatedAt time.Time,
	) viewdata.WorkflowRun {
		return viewdata.WorkflowRun{
			Agent:          agent,
			CreatedAt:      baseTime,
			CWD:            "/project",
			Description:    mo.None[string](),
			Events:         nil,
			GitCommonDir:   mo.None[string](),
			Initiator:      "orchestrator",
			OrchestratorID: mo.None[string](),
			PhysicalCWD:    "/project",
			Revision:       1,
			RunID:          runID,
			SessionID:      sessionID,
			StageID:        stage,
			StageSummary:   mo.None[string](),
			Status:         status,
			SuccessorID:    mo.None[string](),
			UpdatedAt:      updatedAt,
			WorkflowID:     workflow,
		}
	}

	cases := []struct {
		name      string
		pane      runPane
		want      string
		forbidden []string
	}{
		{
			name: "pending",
			pane: runPane{},
			want: " w runs… ",
			forbidden: []string{
				delegatedRunID,
			},
		},
		{
			name: "unavailable",
			pane: runPane{
				workflowPane: workflowPane[viewdata.WorkflowRun]{
					loaded: true,
					items:  nil,
					index:  0,
					top:    0,
					err:    io.ErrUnexpectedEOF,
				},
			},
			want: " w runs ! ",
			forbidden: []string{
				delegatedRunID,
			},
		},
		{
			name: "empty",
			pane: runPane{
				workflowPane: workflowPane[viewdata.WorkflowRun]{
					loaded: true,
					items:  nil,
					index:  0,
					top:    0,
					err:    nil,
				},
			},
			want: " w runs: 0 active ",
			forbidden: []string{
				delegatedRunID,
			},
		},
		{
			name: "active delegated omits duplicate status and run id",
			pane: runPane{
				workflowPane: workflowPane[viewdata.WorkflowRun]{
					loaded: true,
					items: []viewdata.WorkflowRun{
						makeRun(
							delegatedRunID,
							"subagent-analysis",
							"gather",
							viewdata.WorkflowRunActive,
							mo.Some("analyst"),
							mo.Some("sf-1"),
							baseTime.Add(time.Minute),
						),
					},
					index: 0,
					top:   0,
					err:   nil,
				},
			},
			want: " w 1 active · analyst: subagent-analysis/gather ",
			forbidden: []string{
				delegatedRunID,
				"gather active",
			},
		},
		{
			name: "active standalone uses standalone owner without duplicate status",
			pane: runPane{
				workflowPane: workflowPane[viewdata.WorkflowRun]{
					loaded: true,
					items: []viewdata.WorkflowRun{
						makeRun(
							standaloneRunID,
							"task",
							"scope",
							viewdata.WorkflowRunActive,
							mo.None[string](),
							mo.None[string](),
							baseTime.Add(time.Minute),
						),
					},
					index: 0,
					top:   0,
					err:   nil,
				},
			},
			want: " w 1 active · standalone: task/scope ",
			forbidden: []string{
				standaloneRunID,
				"scope active",
			},
		},
		{
			name: "exited run keeps status suffix",
			pane: runPane{
				workflowPane: workflowPane[viewdata.WorkflowRun]{
					loaded: true,
					items: []viewdata.WorkflowRun{
						makeRun(
							delegatedRunID,
							"subagent-analysis",
							"deliver",
							viewdata.WorkflowRunExited,
							mo.Some("analyst"),
							mo.Some("sf-2"),
							baseTime.Add(2*time.Minute),
						),
					},
					index: 0,
					top:   0,
					err:   nil,
				},
			},
			want: " w 0 active · analyst: subagent-analysis/deliver exited ",
			forbidden: []string{
				delegatedRunID,
			},
		},
		{
			name: "replaced latest run keeps status while counting active runs",
			pane: runPane{
				workflowPane: workflowPane[viewdata.WorkflowRun]{
					loaded: true,
					items: []viewdata.WorkflowRun{
						makeRun(
							delegatedRunID,
							"subagent-analysis",
							"gather",
							viewdata.WorkflowRunActive,
							mo.Some("analyst"),
							mo.Some("sf-1"),
							baseTime.Add(time.Minute),
						),
						makeRun(
							replacedRunID,
							"draft",
							"check",
							viewdata.WorkflowRunReplaced,
							mo.Some("reviewer"),
							mo.Some("sf-3"),
							baseTime.Add(3*time.Minute),
						),
					},
					index: 0,
					top:   0,
					err:   nil,
				},
			},
			want: " w 1 active · reviewer: draft/check replaced ",
			forbidden: []string{
				delegatedRunID,
				replacedRunID,
			},
		},
		{
			name: "delegated run without agent falls back to session id",
			pane: runPane{
				workflowPane: workflowPane[viewdata.WorkflowRun]{
					loaded: true,
					items: []viewdata.WorkflowRun{
						makeRun(
							delegatedRunID,
							"plan",
							"verify",
							viewdata.WorkflowRunFailed,
							mo.None[string](),
							mo.Some("sf-7"),
							baseTime.Add(time.Minute),
						),
					},
					index: 0,
					top:   0,
					err:   nil,
				},
			},
			want: " w 0 active · sf-7: plan/verify failed ",
			forbidden: []string{
				delegatedRunID,
			},
		},
		{
			name: "standalone run with orchestrator id shows orch-N in summary",
			pane: runPane{
				workflowPane: workflowPane[viewdata.WorkflowRun]{
					loaded: true,
					items: []viewdata.WorkflowRun{
						{
							Agent:          mo.None[string](),
							CreatedAt:      baseTime,
							CWD:            "/project",
							Description:    mo.Some("Audit auth flow"),
							Events:         nil,
							GitCommonDir:   mo.None[string](),
							Initiator:      "orchestrator",
							OrchestratorID: mo.Some("orch-7"),
							PhysicalCWD:    "/project",
							Revision:       1,
							RunID:          standaloneRunID,
							SessionID:      mo.None[string](),
							StageID:        "plan",
							StageSummary:   mo.None[string](),
							Status:         viewdata.WorkflowRunActive,
							SuccessorID:    mo.None[string](),
							UpdatedAt:      baseTime.Add(time.Minute),
							WorkflowID:     "review",
						},
					},
					index: 0,
					top:   0,
					err:   nil,
				},
			},
			want: " w 1 active · orch-7: review/plan ",
			forbidden: []string{
				standaloneRunID,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by rendering the workflow header summary.
			got := tc.pane.summary()
			// Assert the summary matches the expected compact wording without raw run identifiers.
			require.Equal(t, tc.want, got)
			for _, bad := range tc.forbidden {
				require.NotContains(t, got, bad)
			}
		})
	}
}

// TestStandaloneRunOrchestratorAndDescriptionRendering verifies orch-N attribution and task description in runs panel.
func TestStandaloneRunOrchestratorAndDescriptionRendering(t *testing.T) {
	t.Parallel()

	// Arrange a standalone run attributed to orch-7 with a task description.
	now := time.Date(2026, 12, 14, 15, 30, 0, 0, time.UTC)
	run := viewdata.WorkflowRun{
		Agent:          mo.None[string](),
		CreatedAt:      now,
		CWD:            "/repo",
		Description:    mo.Some("Audit auth flow"),
		Events:         nil,
		GitCommonDir:   mo.None[string](),
		Initiator:      "orchestrator",
		OrchestratorID: mo.Some("orch-7"),
		PhysicalCWD:    "/repo",
		Revision:       2,
		RunID:          "01JRUN00000000000000000007",
		SessionID:      mo.None[string](),
		StageID:        "review",
		StageSummary:   mo.None[string](),
		Status:         viewdata.WorkflowRunActive,
		SuccessorID:    mo.None[string](),
		UpdatedAt:      now,
		WorkflowID:     "audit",
	}
	var pane runPane
	pane.apply([]viewdata.WorkflowRun{run}, nil, sameRun)
	colors, err := theme.Select(theme.Default)
	require.NoError(t, err)

	// Act by rendering the left list, collapsed detail header, and expanded detail metadata.
	listRows, _ := pane.listLines(bounds{
		x:       0,
		y:       0,
		width:   72,
		height:  10,
		headers: 1,
	}, true, colors)
	collapsedDetail, _ := pane.detailLines(bounds{
		x:       0,
		y:       0,
		width:   90,
		height:  12,
		headers: 3,
	}, true, false, colors)
	expandedDetail, _ := pane.detailLines(bounds{
		x:       0,
		y:       0,
		width:   90,
		height:  16,
		headers: 3,
	}, true, true, colors)

	// Assert orch-7 · standalone and the description appear in list, header, and expanded metadata.
	listText := ansi.Strip(strings.Join(listRows, "\n"))
	require.Contains(t, listText, "orch-7 · standalone")
	require.Contains(t, listText, "Audit auth flow")

	collapsedText := ansi.Strip(strings.Join(collapsedDetail, "\n"))
	require.Contains(t, collapsedText, "orch-7 · standalone")
	require.Contains(t, collapsedText, "Audit auth flow")

	expandedText := ansi.Strip(strings.Join(expandedDetail, "\n"))
	require.Contains(t, expandedText, "Orchestrator: orch-7")
	require.Contains(t, expandedText, "Description: Audit auth flow")
}
