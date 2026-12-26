package chat

// BackgroundProgress is the latest observation of pending work in an active managed attempt.
// A zero value is an authoritative working snapshot with no pending work.
type BackgroundProgress struct {
	// Waiting reports whether the request has paused for a background result.
	Waiting bool
	// Subagents counts pending direct subagents, excluding ready results.
	Subagents int32
	// Commands counts pending commands, excluding ready results.
	Commands int32
}
