//go:build !integration

package render

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// TestHistoryHeader keeps state and scroll mode readable at minimum width without changing the task line.
func TestHistoryHeader(t *testing.T) {
	t.Parallel()
	// Arrange a focused, suspended session scrolled far from the live end.
	colors := testRenderTheme(t)
	session := renderTestSession("sf-34", 1)
	session.OrchestratorID = "orch-12"
	session.Backend = "long-backend"
	session.Model = mo.Some("fixture-provider/full-model")
	session.Status = viewdata.SessionSuspended
	session.Description = "separate task"
	const innerWidth = 22

	// Act by rendering the heading at the smallest supported width.
	rows := HistoryHeader(colors, &session, innerWidth, true, 1000)

	// Assert that the heading fits and ends with a scroll badge, with the task still on its own line.
	require.Len(t, rows, 2)
	plain := ansi.Strip(rows[0])
	require.Equal(t, innerWidth, ansi.StringWidth(plain))
	const scroll = "[SCROLL"
	beforeBadge, suffix, found := strings.Cut(plain, scroll)
	require.True(t, found, "scroll badge missing from %q", plain)
	badge := scroll + suffix
	require.Regexp(t, `^\[SCROLL(?: \+\d+)?\]$`, badge)
	require.Contains(t, rows[0], colors.Tint(badge, theme.ToneActivity))
	require.Equal(t, "separate task", ansi.Strip(rows[1]))

	// Assert that the ID pair is contiguous and the state is recognizable without prescribing its abbreviation.
	const pair = "12:34"
	label, found := strings.CutPrefix(strings.TrimSpace(beforeBadge), pair)
	require.True(t, found, "compact identity missing from %q", plain)
	label = strings.Trim(label, " ·")
	state := strings.TrimRight(strings.ToLower(label), ".…")
	require.GreaterOrEqual(t, len(state), len("sus"))
	require.True(
		t,
		strings.HasPrefix(string(viewdata.SessionSuspended), state),
		"unrecognizable suspended state %q",
		label,
	)
	require.Contains(t, rows[0], colors.Tint(pair, theme.ToneAccent))
	require.Contains(t, rows[0], colors.Tint(label, theme.ToneMuted))
}

// TestHistoryHeaderTones distinguishes the current state from launch details and live following.
func TestHistoryHeaderTones(t *testing.T) {
	t.Parallel()
	// Arrange a wide header with independent session and transcript facts.
	colors := testRenderTheme(t)
	session := renderTestSession("sf-1", 1)
	session.OrchestratorID = "orch-2"
	session.Backend = "fixture"
	session.Model = mo.Some("fixture-provider/full-model")
	const innerWidth = 98
	const pair = "orch-2: sf-1"
	for status, color := range map[viewdata.SessionStatus]theme.Tone{
		viewdata.SessionIdle:     theme.ToneSuccess,
		viewdata.SessionStarting: theme.ToneActivity,
		viewdata.SessionRunning:  theme.ToneActivity,
		viewdata.SessionError:    theme.ToneFailure,
	} {
		// Act by rendering the same selection with each current state while keyboard focus is on the list.
		session.Status = status
		rows := HistoryHeader(colors, &session, innerWidth, false, 0)

		// Assert that focus, launch details, state and follow mode have independent semantic styles.
		require.Contains(t, rows[0], colors.Tint(pair, theme.ToneText))
		require.Contains(t, rows[0], colors.Tint("worker", theme.ToneText))
		require.Contains(
			t,
			rows[0],
			colors.Tint("fixture", theme.ToneMuted)+colors.Tint(" [fixture-provider/full-model]", theme.ToneMuted),
		)
		require.Contains(t, rows[0], colors.Tint(string(status), color))
		require.Contains(t, rows[0], colors.Tint("[FOLLOW]", theme.ToneSuccess))
	}
}

func renderTestSession(id string, seq int64) viewdata.Session {
	return viewdata.Session{
		ID:             id,
		OrchestratorID: "owner",
		LocalSessionID: id,
		Initiator:      "host",
		Agent:          "worker",
		Backend:        "",
		BackendAgent:   mo.None[string](),
		Model:          mo.None[string](),
		Description:    "",
		CWD:            "",
		PhysicalCWD:    "",
		Status:         viewdata.SessionRunning,
		WriteFault:     mo.None[viewdata.WriteFault](),
		AttachHint:     mo.None[viewdata.AttachHint](),
		LastEventSeq:   seq,
		CreatedAt:      time.Time{},
		UpdatedAt:      time.Time{},
	}
}
