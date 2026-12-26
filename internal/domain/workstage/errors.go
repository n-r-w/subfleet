package workstage

import "errors"

// Catalog invariant and lookup failures.
var (
	ErrInvalidName     = errors.New("work stage name must contain 1 to 64 characters")
	ErrInvalidCategory = errors.New("invalid work stage category")
	ErrDuplicateName   = errors.New("work stage name already exists")
	ErrUnknownStage    = errors.New("unknown work stage")
	ErrOrderMismatch   = errors.New("work stage order must include each current stage in the category exactly once")
)
