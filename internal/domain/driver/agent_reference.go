package driver

// AgentReference carries the immutable launch and any materialized definition for the driver that interprets them.
type AgentReference struct {
	// Driver identifies the protocol adapter that interprets Definition and Launch.
	Driver Kind
	// Definition holds the materialized role definition when the driver uses one.
	Definition string
	// Launch holds the opaque immutable launch snapshot reference.
	Launch string
}
