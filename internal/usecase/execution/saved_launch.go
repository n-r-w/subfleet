package execution

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

// SavedLaunch restores immutable launch data and the latest committed turn number.
type SavedLaunch struct {
	GitCommonDir   mo.Option[string]
	Accepted       bool // At least one turn was durably accepted.
	Request        LaunchRequest
	Prepared       PreparedLaunch
	Backend        string
	Initiator      string
	Model          string
	Thinking       string
	IdleTTLSeconds int
	PromptNumber   int64
	CleanupBlocked bool
}

// origin recovers the recorded operator scope for session workflow failures.
func (s SavedLaunch) origin() delegation.Origin {
	return delegation.Origin{
		Initiator:    s.Initiator,
		PhysicalCWD:  s.Request.PhysicalCWD,
		GitCommonDir: s.GitCommonDir,
		CWD:          "",
	}
}
