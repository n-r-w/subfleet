package driver

// SavedLaunch contains the opaque driver snapshot and whether the role used a generated definition.
type SavedLaunch struct {
	Snapshot        []byte
	HasManagedAgent bool
}

// LaunchSelection holds the original named backend agent, explicit model, and thinking level, empty if not known.
type LaunchSelection struct {
	BackendAgent string
	Model        string
	Thinking     string
}
