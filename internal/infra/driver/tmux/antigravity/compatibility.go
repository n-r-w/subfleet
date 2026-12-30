package antigravity

import (
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
)

// compatibility returns the Antigravity version parser and supported route table.
func compatibility(logsDir string) compat.Compatibility[tmux.Profile] {
	const (
		handler = "interactive-transcript-sqlite"
		minimum = "1.6.6"

		fullName           = "antigravity CLI"
		name               = "antigravity"
		shortName          = "agy"
		versionSuffix      = " version"
		versionColonSuffix = versionSuffix + ":"
	)
	return compat.MustNewCompatibility(
		minimum,
		[]string{
			fullName + versionColonSuffix, fullName + versionSuffix, fullName,
			name + versionColonSuffix, name + versionSuffix, name,
			shortName + versionColonSuffix, shortName + versionSuffix, shortName,
		},
		[]compat.Route[tmux.Profile]{{
			Since:      minimum,
			HandlerID:  handler,
			Verified:   []string{minimum},
			Operations: defaultProfile(logsDir),
		}},
	)
}
