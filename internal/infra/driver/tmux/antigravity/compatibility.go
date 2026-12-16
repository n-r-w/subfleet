package antigravity

import (
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
)

// compatibility returns the Antigravity version parser and supported route table.
func compatibility(logsDir string) compat.Compatibility[tmux.Profile] {
	const (
		handler = "interactive-transcript-sqlite"
		first   = "1.5.20"
		second  = "1.5.21"
		third   = "1.5.22"

		fullName           = "antigravity CLI"
		name               = "antigravity"
		shortName          = "agy"
		versionSuffix      = " version"
		versionColonSuffix = versionSuffix + ":"
	)
	return compat.MustNewCompatibility(
		"",
		[]string{
			fullName + versionColonSuffix, fullName + versionSuffix, fullName,
			name + versionColonSuffix, name + versionSuffix, name,
			shortName + versionColonSuffix, shortName + versionSuffix, shortName,
		},
		[]compat.Route[tmux.Profile]{{
			Since:      first,
			HandlerID:  handler,
			Verified:   []string{first, second, third},
			Operations: defaultProfile(logsDir),
		}},
	)
}
