package quota

import (
	"slices"
	"time"

	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
)

// TopBar summary slot limit and warning threshold for Workbench projection.
const (
	maxSummaryWindows = 2
	warningPercent    = 25
)

// windowBucket identifies summary reduction buckets by known duration or fallback key.
type windowBucket struct {
	// duration is the positive duration of the bucket, if known.
	duration time.Duration
	// fallback is the identifier of an unknown-duration bucket.
	fallback string
}

// summarizeTopBar projects up to two representative bottleneck windows for the Workbench TopBar.
func summarizeTopBar(groups []domainquota.Group) []domainquota.Window {
	windows := bottleneckWindows(groups)
	if len(windows) <= maxSummaryWindows {
		slices.SortStableFunc(windows, domainquota.CompareWindows)
		return windows
	}
	worst := slices.MinFunc(windows, domainquota.CompareRemaining)
	slices.SortStableFunc(windows, domainquota.CompareWindows)
	other := complementaryWindow(windows, slices.Index(windows, worst))
	out := []domainquota.Window{worst, other}
	slices.SortStableFunc(out, domainquota.CompareWindows)
	return out
}

// bottleneckWindows keeps one worst observation per bucket in bucket encounter order.
func bottleneckWindows(groups []domainquota.Group) []domainquota.Window {
	positions := make(map[windowBucket]int)
	var windows []domainquota.Window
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
			case domainquota.CompareRemaining(window, windows[i]) < 0:
				windows[i] = window
			}
		}
	}
	return windows
}

// complementaryWindow selects the worst additional warning, or the opposite duration boundary.
func complementaryWindow(sorted []domainquota.Window, worst int) domainquota.Window {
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
