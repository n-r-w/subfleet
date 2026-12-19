// Package catalog describes configured agent availability.
package catalog

// Availability reports the outcome of checking a backend's local prerequisites.
type Availability struct {
	// Version is the detected CLI or runtime version string.
	Version string
	// HandlerID identifies the driver or handler that performed the check.
	HandlerID string
	// Failure holds the error when the backend is unavailable.
	Failure error
	// Warning records a non-fatal compatibility or setup warning.
	Warning string
}
