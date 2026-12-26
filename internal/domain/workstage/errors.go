package workstage

import (
	"errors"
	"fmt"
)

// invalidNameFormat describes the allowed length of a normalized display name.
const invalidNameFormat = "work stage name must contain 1 to %d characters"

// Catalog invariant and lookup failures.
var (
	ErrInvalidName     = fmt.Errorf(invalidNameFormat, maxNameRunes)
	ErrInvalidCategory = errors.New("invalid work stage category")
	ErrDuplicateName   = errors.New("work stage name already exists")
	ErrUnknownStage    = errors.New("unknown work stage")
	ErrOrderMismatch   = errors.New("work stage order must include each current stage in the category exactly once")
)
