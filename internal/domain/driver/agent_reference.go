package driver

// AgentReference carries the immutable launch and any materialized definition for the driver that interprets them.
type AgentReference struct {
	Driver     Kind
	Definition string
	Launch     string
}
