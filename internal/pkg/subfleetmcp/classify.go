package subfleetmcp

import (
	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

// Canonical workflow mutation tool names.
const (
	activate   = "workflow_activate"
	transition = "workflow_transition"
	exit       = "workflow_exit"
)

// IsSubfleet reports whether the canonical MCP server identity denotes Subfleet.
func IsSubfleet(server string) bool { return server == client.SubfleetServerKey }

// WorkflowMutationOp returns the canonical mutating operation or an empty string.
func WorkflowMutationOp(server, tool string) string {
	if IsSubfleet(server) {
		switch tool {
		case activate, transition, exit:
			return tool
		}
	}
	return ""
}

// WorkflowReadOp returns the canonical read operation or an empty string.
func WorkflowReadOp(server, tool string) WorkflowCallOp {
	op := WorkflowCallOp(tool)
	if IsSubfleet(server) {
		switch op {
		case Inspect, Find, List:
			return op
		}
	}
	return ""
}

// IsVerifiedDelegation reports whether a Subfleet tool can produce a verified delegation action.
func IsVerifiedDelegation(server, tool string) bool {
	return IsSubfleet(server) && (tool == delegation.Start || tool == delegation.Send || tool == delegation.Wait)
}
