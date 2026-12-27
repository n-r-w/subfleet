package memory

// QueryError describes an invalid memory query with safe caller guidance.
type QueryError struct {
	// Hint is a fixed correction that never includes caller input or diagnostics.
	Hint string
}

// NewQueryError attaches a safe, fixed correction to an invalid query.
func NewQueryError(hint string) QueryError { return QueryError{Hint: hint} }

// Error describes the failed validation.
func (e QueryError) Error() string { return ErrInvalidQuery.Error() + ": " + e.Hint }

// Unwrap identifies the validation failure category.
func (e QueryError) Unwrap() error { return ErrInvalidQuery }
