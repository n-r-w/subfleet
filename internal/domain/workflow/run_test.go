//go:build !integration

package workflow

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestRunActiveStageProjection verifies active/non-active, full/brief, and final-stage projection behavior.
func TestRunActiveStageProjection(t *testing.T) {
	t.Parallel()

	def := Definition{
		ID:          "wf-1",
		Description: "Test workflow",
		Prompt:      mo.Some("Shared workflow instructions."),
		Initial:     "plan",
		Order:       []string{"plan", "done"},
		Stages: map[string]Stage{
			"plan": {
				ID:          "plan",
				Goal:        "Produce a plan",
				Prompt:      "Write a detailed plan.",
				Description: mo.Some("Planning stage"),
				Initial:     true,
				Final:       false,
				Outgoing:    map[string]int{"done": 0},
			},
			"done": {
				ID:          "done",
				Goal:        "Finish the task",
				Prompt:      "Wrap up and exit.",
				Description: mo.Some("Final stage"),
				Initial:     false,
				Final:       true,
				Outgoing:    map[string]int{"plan": 1},
			},
		},
		Transitions: []Transition{
			{From: "plan", To: "done", Type: advance, Grounds: nil},
			{From: "done", To: "plan", Type: rework, Grounds: nil},
		},
	}

	t.Run("active_non_final_full", func(t *testing.T) {
		t.Parallel()

		// Arrange an active run on the initial non-final stage.
		run := newTestRun(def, Active, []string{"plan"})

		// Act by projecting with full instructions.
		proj := run.ActiveStageProjection(true)

		// Assert goal, prompt, shared prompt, and eligible transitions are populated, while FinalActive is false.
		require.True(t, proj.Active)
		require.Equal(t, "plan", proj.ID)
		require.Equal(t, "Produce a plan", proj.Goal)
		require.Equal(t, "Write a detailed plan.", proj.Prompt)
		require.Equal(t, "Shared workflow instructions.", proj.SharedPrompt)
		require.False(t, proj.Final)
		require.False(t, proj.FinalActive)
		require.Len(t, proj.Transitions, 1)
		require.Equal(t, "done", proj.Transitions[0].To)
	})

	t.Run("active_non_final_brief", func(t *testing.T) {
		t.Parallel()

		// Arrange an active run on the initial stage.
		run := newTestRun(def, Active, []string{"plan"})

		// Act by projecting without full instructions.
		proj := run.ActiveStageProjection(false)

		// Assert goal and transitions remain while prompt and shared prompt are omitted.
		require.True(t, proj.Active)
		require.Equal(t, "plan", proj.ID)
		require.Equal(t, "Produce a plan", proj.Goal)
		require.Empty(t, proj.Prompt)
		require.Empty(t, proj.SharedPrompt)
		require.False(t, proj.Final)
		require.False(t, proj.FinalActive)
		require.Len(t, proj.Transitions, 1)
	})

	t.Run("active_final_stage", func(t *testing.T) {
		t.Parallel()

		// Arrange an active run on the final stage.
		run := newTestRun(def, Active, []string{"plan", "done"})

		// Act by projecting with full instructions.
		proj := run.ActiveStageProjection(true)

		// Assert both Final and FinalActive are true alongside full stage instructions.
		require.True(t, proj.Active)
		require.Equal(t, "done", proj.ID)
		require.Equal(t, "Finish the task", proj.Goal)
		require.Equal(t, "Wrap up and exit.", proj.Prompt)
		require.Equal(t, "Shared workflow instructions.", proj.SharedPrompt)
		require.True(t, proj.Final)
		require.True(t, proj.FinalActive)
		require.Len(t, proj.Transitions, 1)
		require.Equal(t, "plan", proj.Transitions[0].To)
	})

	t.Run("inactive_final_stage_suppresses_instructions_and_final_active", func(t *testing.T) {
		t.Parallel()

		// Arrange an exited run whose last stage was final.
		run := newTestRun(def, exited, []string{"plan", "done"})

		// Act by projecting with full instructions requested.
		proj := run.ActiveStageProjection(true)

		// Assert last stage ID and Final flag are retained, while instructions, transitions, and FinalActive are cleared.
		require.False(t, proj.Active)
		require.Equal(t, "done", proj.ID)
		require.Empty(t, proj.Goal)
		require.Empty(t, proj.Prompt)
		require.Empty(t, proj.SharedPrompt)
		require.True(t, proj.Final)
		require.False(t, proj.FinalActive)
		require.Empty(t, proj.Transitions)
	})
}

// TestReplaceSameWorkflow verifies a revised definition with the same ID cannot supersede a run.
func TestReplaceSameWorkflow(t *testing.T) {
	t.Parallel()
	// Arrange two publications of the same workflow.
	def := Definition{
		ID:          "audit",
		Description: "Audit",
		Prompt:      mo.None[string](),
		Initial:     "plan",
		Stages:      nil,
		Order:       nil,
		Transitions: nil,
	}
	run := def.Start()
	before := run
	def.Description = "Updated audit"

	// Act on the new publication.
	_, err := run.Replace(def, mo.Some("different task"))

	// Assert the original run remains active at its previous revision.
	require.ErrorIs(t, err, ErrSameWorkflow)
	require.Equal(t, before, run)
}

// newTestRun builds a minimal Run fixture at the given status and route.
func newTestRun(def Definition, status string, route []string) Run {
	return Run{
		ID:              "run-1",
		TaskDescription: "",
		Definition:      def,
		Revision:        1,
		Status:          status,
		Route:           route,
		Visited:         map[string]bool{"plan": true},
		LastGround:      mo.None[string](),
		LastBasis:       mo.None[string](),
		Reason:          mo.None[string](),
		Successor:       mo.None[string](),
		UpdatedAt:       time.Time{},
	}
}
