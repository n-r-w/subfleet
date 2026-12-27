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

// Canonical memory retrieval tool names.
const (
	memoryRecall   = "memory_recall"
	memoryGet      = "memory_get"
	memoryScan     = "memory_scan"
	memorySessions = "memory_sessions"
	memorySketch   = "memory_sketch"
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

// MemoryOp returns a canonical memory operation or an empty string.
func MemoryOp(server, tool string) string {
	if IsSubfleet(server) {
		switch tool {
		case memoryRecall, memoryGet, memoryScan, memorySessions, memorySketch:
			return tool
		}
	}
	return ""
}

// IsVerifiedDelegation reports whether a Subfleet tool can produce a verified delegation action.
func IsVerifiedDelegation(server, tool string) bool {
	return IsSubfleet(server) && delegation.IsVerifiedTool(tool)
}
