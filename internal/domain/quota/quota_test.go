//go:build !integration

package quota

import (
	"math"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestPercentFromFraction preserves the distinction between exhausted, active and full windows.
func TestPercentFromFraction(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		input float64
		want  int
	}{
		{math.NaN(), 0}, {-0.1, 0}, {0, 0}, {0.001, 1}, {0.254, 25}, {0.255, 26}, {0.999, 99}, {1, 100}, {1.5, 100},
	} {
		// Act by converting the remaining fraction.
		got := PercentFromFraction(tc.input)
		// Assert the percentage respects the rounding and exhaustion bounds.
		require.Equal(t, tc.want, got, "fraction %v", tc.input)
	}
}

// TestPercentFromUsed inverts usage and bounds values outside the valid range.
func TestPercentFromUsed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ input, want int }{{math.MinInt, 100}, {30, 70}, {math.MaxInt, 0}} {
		// Act by converting the used percentage.
		got := PercentFromUsed(tc.input)
		// Assert a bounded remaining percentage.
		require.Equal(t, tc.want, got)
	}
}

// TestCloneGroups verifies deep-copy isolation while preserving existing group and window order.
func TestCloneGroups(t *testing.T) {
	t.Parallel()
	// Arrange groups with intentionally unsorted windows.
	long := window("long", 2*time.Hour, 80)
	short := window("short", time.Hour, 60)
	groups := []Group{group(long, short), group()}

	// Act by cloning the groups without sorting.
	got := CloneGroups(groups)

	// Assert the original order is preserved and mutating the clone does not affect the source.
	require.Equal(t, groups, got)
	got[0].Windows[0].Label = "changed"
	got[0].Windows = nil
	require.Equal(t, long, groups[0].Windows[0])
	require.Equal(t, short, groups[0].Windows[1])
}

// TestNormalizeGroups verifies ordering and independent window storage without reordering groups.
func TestNormalizeGroups(t *testing.T) {
	t.Parallel()
	// Arrange unordered windows including equal and unknown durations.
	unknown := window("unknown", 0, 80)
	long := window("long", 2*time.Hour, 80)
	short := window("a", time.Hour, 80)
	other := window("b", time.Hour, 80)
	byLabel := short
	byLabel.Label = "z"
	original := []Window{unknown, byLabel, long, other, short}
	groups := []Group{group(original...), group()}

	// Act by normalizing the snapshot groups.
	got := NormalizeGroups(groups)

	// Assert both sort tie-breaks and the independence of the clone.
	require.Len(t, got, 2)
	require.Equal(t, []Window{short, byLabel, other, long, unknown}, got[0].Windows)
	require.Equal(t, groups[1], got[1])
	got[0].Windows[0].Label = "changed"
	got[0].Windows = nil
	require.Equal(t, unknown, groups[0].Windows[0])
	require.Equal(t, short, groups[0].Windows[4])
}

// TestCompareRemaining orders lower remaining quota and sooner scheduled resets first.
func TestCompareRemaining(t *testing.T) {
	t.Parallel()
	// Arrange windows covering lower percentage, earlier reset, and missing reset ties.
	lower := window("lower", time.Hour, 40)
	early := window("early", time.Hour, 50)
	early.ResetAt = mo.Some(time.Unix(1, 0))
	later := window("later", time.Hour, 50)
	later.ResetAt = mo.Some(time.Unix(2, 0))
	unscheduled := window("unscheduled", time.Hour, 50)

	// Act and Assert each pairwise ranking case.
	require.Negative(t, CompareRemaining(lower, early))
	require.Negative(t, CompareRemaining(early, later))
	require.Negative(t, CompareRemaining(early, unscheduled))
	require.Positive(t, CompareRemaining(unscheduled, early))
	require.Zero(t, CompareRemaining(unscheduled, unscheduled))
}

func window(key string, duration time.Duration, remaining int) Window {
	return Window{
		Key:              key,
		Label:            key,
		Duration:         duration,
		RemainingPercent: remaining,
		ResetAt:          mo.None[time.Time](),
	}
}

func group(windows ...Window) Group {
	return Group{
		ID:          "",
		Name:        "",
		Description: mo.None[string](),
		Windows:     windows,
	}
}
