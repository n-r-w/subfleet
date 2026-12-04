// Package antigravity interprets Antigravity's terminal and native state.
package antigravity

import "github.com/n-r-w/subfleet-go/internal/driver/common"

// Compatibility returns the Antigravity version parser and supported handler.
func (Profile) Compatibility() common.Compatibility {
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
	return common.Compatibility{
		HandlerID: handler,
		Minimum:   "",
		Verified:  []string{first, second, third},
		Prefixes: []string{
			fullName + versionColonSuffix, fullName + versionSuffix, fullName,
			name + versionColonSuffix, name + versionSuffix, name,
			shortName + versionColonSuffix, shortName + versionSuffix, shortName,
		},
	}
}
