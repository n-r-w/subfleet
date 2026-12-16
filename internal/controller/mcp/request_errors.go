package mcp

// invalidToolArgumentError is advice produced by MCP input validation itself.
type invalidToolArgumentError string

// Error returns the correction for this MCP input.
func (e invalidToolArgumentError) Error() string { return string(e) }
