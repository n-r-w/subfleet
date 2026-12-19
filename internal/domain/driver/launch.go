package driver

// SavedLaunch contains the opaque driver snapshot and whether the role used a generated definition.
type SavedLaunch struct {
	// Snapshot holds the serialized driver-specific launch configuration.
	Snapshot []byte
	// HasManagedAgent reports whether the role uses a generated driver agent definition.
	HasManagedAgent bool
}

// LaunchSelection holds the original named backend agent, explicit model, and thinking level, empty if not known.
type LaunchSelection struct {
	// BackendAgent is the driver-native agent name selected at launch.
	BackendAgent string
	// Model is the explicit model identifier selected at launch.
	Model string
	// Thinking is the explicit thinking level selected at launch.
	Thinking string
}
