package projectgroup

import (
	"errors"
	"fmt"
)

// invalidNameFormat describes the allowed length of a normalized project group name.
const invalidNameFormat = "project group name must contain 1 to %d characters"

// Catalog invariant and lookup failures for project groups.
var (
	ErrNotFound       = errors.New("project group not found")
	ErrInvalidName    = fmt.Errorf(invalidNameFormat, maxNameRunes)
	ErrDuplicateName  = errors.New("project group name already exists")
	ErrInvalidGroupID = errors.New("project group id must not be blank")
)
