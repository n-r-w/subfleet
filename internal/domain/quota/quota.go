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
		slices.SortStableFunc(out[i].Windows, CompareWindows)
	}
	return out
}

// CompareRemaining ranks lower remaining quota and sooner scheduled resets first.
func CompareRemaining(a, b Window) int {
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

// CompareWindows orders positive durations before unknown durations, then compares keys and labels.
func CompareWindows(a, b Window) int {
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
