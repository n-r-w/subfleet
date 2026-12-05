//go:build !integration

package watch

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/api/operator"
)

// TestHistoryHeader keeps state and scroll mode readable at minimum width without changing the task line.
func TestHistoryHeader(t *testing.T) {
	t.Parallel()
	// Arrange a focused, suspended session scrolled far from the live end.
	colors := testWatchTheme(t)
	session := watchTestSession("sf-34", 1)
	session.OrchestratorId = "orch-12"
	session.Backend = "long-backend"
	session.Model = new("fixture-provider/full-model")
	session.Status = operator.Suspended
	session.Description = "separate task"
	pane := bounds{
		x:       0,
		y:       1,
		width:   24,
		height:  7,
		headers: 2,
	}

	// Act by rendering the heading at the smallest supported width.
	rows := colors.historyHeader(&session, pane, true, 1000)

	// Assert that the heading fits and ends with a scroll badge, with the task still on its own line.
	require.Len(t, rows, 2)
	plain := ansi.Strip(rows[0])
	require.Equal(t, pane.innerWidth(), ansi.StringWidth(plain))
	const scroll = "[SCROLL"
	beforeBadge, suffix, found := strings.Cut(plain, scroll)
	require.True(t, found, "scroll badge missing from %q", plain)
	badge := scroll + suffix
	require.Regexp(t, `^\[SCROLL(?: \+\d+)?\]$`, badge)
	require.Contains(t, rows[0], colors.tint(badge, activity))
	require.Equal(t, "separate task", ansi.Strip(rows[1]))

	// Assert that the ID pair is contiguous and the state is recognizable without prescribing its abbreviation.
	const pair = "12:34"
	label, found := strings.CutPrefix(strings.TrimSpace(beforeBadge), pair)
	require.True(t, found, "compact identity missing from %q", plain)
	label = strings.Trim(label, " ·")
	state := strings.TrimRight(strings.ToLower(label), ".…")
	require.GreaterOrEqual(t, len(state), len("sus"))
	require.True(t, strings.HasPrefix(string(operator.Suspended), state), "unrecognizable suspended state %q", label)
	require.Contains(t, rows[0], colors.tint(pair, accent))
	require.Contains(t, rows[0], colors.tint(label, muted))
}

// TestHistoryHeaderTones distinguishes the current state from launch details and live following.
func TestHistoryHeaderTones(t *testing.T) {
	t.Parallel()
	// Arrange a wide header with independent session and transcript facts.
	colors := testWatchTheme(t)
	session := watchTestSession("sf-1", 1)
	session.OrchestratorId = "orch-2"
	session.Backend = "fixture"
	session.Model = new("fixture-provider/full-model")
	pane := bounds{
		x:       0,
		y:       1,
		width:   100,
		height:  7,
		headers: 2,
	}
	const pair = "orch-2: sf-1"
	for status, color := range map[operator.SessionStatus]tone{
		operator.Idle: success, operator.Starting: activity, operator.Running: activity, operator.Error: failure,
	} {
		// Act by rendering the same selection with each current state while keyboard focus is on the list.
		session.Status = status
		rows := colors.historyHeader(&session, pane, false, 0)

		// Assert that focus, launch details, state and follow mode have independent semantic styles.
		require.Contains(t, rows[0], colors.tint(pair, textTone))
		require.Contains(t, rows[0], colors.tint("worker", textTone))
		require.Contains(t, rows[0], colors.tint("fixture", muted)+colors.tint(" [fixture-provider/full-model]", muted))
		require.Contains(t, rows[0], colors.tint(string(status), color))
		require.Contains(t, rows[0], colors.tint("[FOLLOW]", success))
	}
}
