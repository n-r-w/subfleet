package execution

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

// SavedLaunch restores immutable launch data and the latest committed turn number.
type SavedLaunch struct {
	GitCommonDir   mo.Option[string] // Shared Git common directory recorded at start, if inside a repository.
	Accepted       bool              // At least one turn was durably accepted.
	Request        LaunchRequest     // Base launch request fields reused across continuations.
	Prepared       PreparedLaunch    // Immutable driver binding selected for the session.
	Backend        string            // Configured backend name used for launch.
	Initiator      string            // Operator or parent agent identity that started the session.
	Model          string            // Configured model name at launch time.
	Thinking       string            // Configured thinking level at launch time.
	IdleTTLSeconds int               // Idle handle lifetime in seconds; zero disables eviction.
	PromptNumber   int64             // Latest committed prompt sequence number.
	CleanupBlocked bool              // Previous runtime cleanup failed while the conversation remained resumable.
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
