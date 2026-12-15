package driver

// SavedLaunch contains the opaque driver snapshot and whether the role used a generated definition.
type SavedLaunch struct {
	Snapshot        []byte
	HasManagedAgent bool
}

// LaunchSelection holds the original named backend agent and explicit model, empty if not known.
type LaunchSelection struct {
	BackendAgent string
	Model        string
}
