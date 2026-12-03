// Package catalog describes configured agent availability.
package catalog

// Availability reports the outcome of checking a backend's local prerequisites.
type Availability struct {
	Version   string
	HandlerID string
	Failure   error
	Warning   string
}
