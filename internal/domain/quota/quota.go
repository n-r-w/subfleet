// Package quota models provider-independent subscription measurements.
package quota

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/samber/mo"
)

// DisplayMode specifies the orientation of a quota display.
type DisplayMode string

// Supported quota display orientations.
const (
	DisplayModeRemaining DisplayMode = "remaining"
	DisplayModeUsed      DisplayMode = "used"
)

// Credits describes credit availability without assuming a currency.
type Credits struct {
	// Unlimited indicates that credits have no reported limit.
	Unlimited bool
	// Balance is the provider's raw numeric balance, when reported.
	Balance mo.Option[string]
}

// Window measures the quota remaining over one time window.
type Window struct {
	// Key is the stable window identifier.
	Key string
	// Label names the window for display.
	Label string
	// Duration is the length of the window, or zero when unknown.
	Duration time.Duration
	// RemainingPercent ranges from zero to one hundred.
	RemainingPercent int
	// ResetAt is absent when no reset is scheduled or reported.
	ResetAt mo.Option[time.Time]
}

// Group contains windows that share a quota bucket.
type Group struct {
	// ID identifies the bucket for updates when the provider supplies an ID.
	ID string
	// Name is the display title, which may be empty for an unnamed bucket.
	Name string
	// Description provides additional context, such as covered models.
	Description mo.Option[string]
	// Windows lists the quota measurements in this group.
	Windows []Window
}

// CloneGroups returns a deep copy of groups and their window slices without reordering.
func CloneGroups(groups []Group) []Group {
	out := slices.Clone(groups)
	for i := range out {
		out[i].Windows = slices.Clone(out[i].Windows)
	}
	return out
}

// NormalizeGroups copies the groups and orders each copy's windows by duration.
func NormalizeGroups(groups []Group) []Group {
	out := CloneGroups(groups)
	for i := range out {
		slices.SortStableFunc(out[i].Windows, compareWindows)
	}
	return out
}

// SummarizeTopBar selects up to two representative bottleneck windows.
func SummarizeTopBar(groups []Group) []Window {
	windows := bottleneckWindows(groups)
	if len(windows) <= maxSummaryWindows {
		slices.SortStableFunc(windows, compareWindows)
		return windows
	}
	worst := slices.MinFunc(windows, compareRemaining)
	slices.SortStableFunc(windows, compareWindows)
	other := complementaryWindow(windows, slices.Index(windows, worst))
	out := []Window{worst, other}
	slices.SortStableFunc(out, compareWindows)
	return out
}

// Summary selection limits and quota health threshold.
const (
	maxSummaryWindows = 2
	warningPercent    = 25
)

// windowBucket identifies windows by known duration or, if unknown, by key.
type windowBucket struct {
	// duration is the positive duration of the bucket, if known.
	duration time.Duration
	// fallback is the identifier of an unknown-duration bucket.
	fallback string
}

// bottleneckWindows keeps one worst observation per bucket in bucket encounter order.
func bottleneckWindows(groups []Group) []Window {
	positions := make(map[windowBucket]int)
	var windows []Window
	for _, group := range groups {
		for _, window := range group.Windows {
			bucket := windowBucket{
				duration: window.Duration,
				fallback: "",
			}
			if window.Duration <= 0 {
				bucket = windowBucket{
					duration: 0,
					fallback: window.Key,
				}
			}
			i, exists := positions[bucket]
			switch {
			case !exists:
				positions[bucket] = len(windows)
				windows = append(windows, window)
			case compareRemaining(window, windows[i]) < 0:
				windows[i] = window
			}
		}
	}
	return windows
}

// complementaryWindow selects the worst additional warning, or the opposite duration boundary.
func complementaryWindow(sorted []Window, worst int) Window {
	second := -1
	for i, window := range sorted {
		if i == worst || window.RemainingPercent > warningPercent {
			continue
		}
		// The shortest wins ties because the candidates are already duration ordered.
		if second < 0 || window.RemainingPercent < sorted[second].RemainingPercent {
			second = i
		}
	}
	if second >= 0 {
		return sorted[second]
	}
	if worst == len(sorted)-1 {
		return sorted[0]
	}
	return sorted[len(sorted)-1]
}

// compareRemaining ranks lower quota and sooner scheduled resets first.
func compareRemaining(a, b Window) int {
	if order := cmp.Compare(a.RemainingPercent, b.RemainingPercent); order != 0 {
		return order
	}
	aReset, aOK := a.ResetAt.Get()
	bReset, bOK := b.ResetAt.Get()
	switch {
	case aOK && bOK:
		return aReset.Compare(bReset)
	case aOK:
		return -1
	case bOK:
		return 1
	default:
		return 0
	}
}

// compareWindows orders positive durations before unknown durations, then compares labels for equal buckets.
func compareWindows(a, b Window) int {
	aDuration, bDuration := max(a.Duration, 0), max(b.Duration, 0)
	switch {
	case aDuration == 0 && bDuration > 0:
		return 1
	case bDuration == 0 && aDuration > 0:
		return -1
	default:
		return cmp.Or(cmp.Compare(aDuration, bDuration), cmp.Compare(a.Key, b.Key), cmp.Compare(a.Label, b.Label))
	}
}

// Snapshot contains a subscription's measured quota.
type Snapshot struct {
	// UpdatedAt is the time the quota was observed.
	UpdatedAt time.Time
	// Plan is the reported subscription plan.
	Plan mo.Option[string]
	// Credits contains the reported credit availability.
	Credits mo.Option[Credits]
	// Groups contains the quota buckets reported for the subscription.
	Groups []Group
}

// PercentFromFraction converts a remaining fraction to a display percentage.
func PercentFromFraction(fraction float64) int {
	switch {
	case math.IsNaN(fraction) || fraction <= 0:
		return 0
	case fraction >= 1:
		return fullPercent
	default:
		// Only exact endpoints may report completely exhausted or completely full.
		return min(fullPercent-1, max(1, int(math.Round(fraction*fullPercent))))
	}
}

// PercentFromUsed converts a used percentage to a remaining percentage.
func PercentFromUsed(usedPercent int) int {
	return fullPercent - min(fullPercent, max(0, usedPercent))
}

// fullPercent is the upper bound of a quota measurement.
const fullPercent = 100
