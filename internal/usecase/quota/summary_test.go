//go:build !integration

package quota

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
)

// TestSummarizeTopBar selects up to two TopBar bottleneck buckets independently of provider group order.
func TestSummarizeTopBar(t *testing.T) {
	t.Parallel()
	// Arrange healthy and warning windows, repeated known and unknown bucket keys, and reset ties.
	short := summaryWindow("short", time.Hour, 80)
	middle := summaryWindow("middle", 2*time.Hour, 40)
	long := summaryWindow("long", 3*time.Hour, 70)
	warning := summaryWindow("warning", time.Hour, 25)
	worse := summaryWindow("worse", 3*time.Hour, 20)
	worst := summaryWindow("worst", 2*time.Hour, 10)
	later := summaryWindow("later", time.Hour, 50)
	later.ResetAt = mo.Some(time.Unix(2, 0))
	early := summaryWindow("early", time.Hour, 50)
	early.ResetAt = mo.Some(time.Unix(1, 0))
	first := early
	first.Label = "first encountered"
	earlier := summaryWindow("earlier", 2*time.Hour, 50)
	earlier.ResetAt = early.ResetAt
	last := summaryWindow("long", 3*time.Hour, 50)
	unscheduled := summaryWindow("unscheduled", time.Hour, 50)
	x := summaryWindow("x", 0, 70)
	y := summaryWindow("y", 0, 60)
	betterX := summaryWindow("x", 0, 90)
	for _, tc := range []struct {
		name   string
		groups []domainquota.Group
		want   []domainquota.Window
	}{
		{"empty", nil, nil},
		{"single", []domainquota.Group{summaryGroup(short)}, []domainquota.Window{short}},
		{"middle bottleneck", []domainquota.Group{summaryGroup(long, short, middle)}, []domainquota.Window{middle, long}},
		{"long bottleneck", []domainquota.Group{summaryGroup(short, worse, middle)}, []domainquota.Window{short, worse}},
		{"two warnings", []domainquota.Group{summaryGroup(warning, worse, worst)}, []domainquota.Window{worst, worse}},
		{
			"warning duration tie",
			[]domainquota.Group{summaryGroup(warning, summaryWindow("long", long.Duration, 25), worst)},
			[]domainquota.Window{warning, worst},
		},
		{
			"reset and encounter tie",
			[]domainquota.Group{summaryGroup(later, first), summaryGroup(unscheduled, early, long)},
			[]domainquota.Window{first, long},
		},
		{
			"reset across durations",
			[]domainquota.Group{summaryGroup(short, later, earlier, last)},
			[]domainquota.Window{earlier, last},
		},
		{"unknown buckets", []domainquota.Group{summaryGroup(y, betterX), summaryGroup(x)}, []domainquota.Window{x, y}},
		{"known before unknown", []domainquota.Group{summaryGroup(x, short)}, []domainquota.Window{short, x}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by summarizing the windows across groups.
			got := summarizeTopBar(tc.groups)
			// Assert that only the expected representatives remain in display order.
			require.Equal(t, tc.want, got)
		})
	}
}

func summaryWindow(key string, duration time.Duration, remaining int) domainquota.Window {
	return domainquota.Window{
		Key:              key,
		Label:            key,
		Duration:         duration,
		RemainingPercent: remaining,
		ResetAt:          mo.None[time.Time](),
	}
}

func summaryGroup(windows ...domainquota.Window) domainquota.Group {
	return domainquota.Group{
		ID:          "",
		Name:        "",
		Description: mo.None[string](),
		Windows:     windows,
	}
}
