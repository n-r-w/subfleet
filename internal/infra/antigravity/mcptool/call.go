// Package mcptool normalizes the MCP wire conventions shared by the Antigravity profiles.
package mcptool

import (
	"cmp"
	"maps"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// Antigravity prefixes and keys for eager calls and lazy wrappers.
const (
	RunPrefix       = "Run "      // RunPrefix introduces the name in eager ACP titles.
	LazyTitlePrefix = "MCP Tool " // LazyTitlePrefix introduces the name in lazy ACP titles.
	namePrefix      = "mcp_"
	nameSeparator   = "_"
	aliasLength     = 8
	serverKey       = "ServerName"
	toolKey         = "ToolName"
	argsKey         = "Arguments"
	summaryKey      = "toolSummary"
)

// Subfleet MCP names not covered by the workflow or verified delegation classifiers.
const (
	initTool        = "init"
	listAgentsTool  = "subagent_list"
	agentStatusTool = "subagent_status"
)

// UnwrapLazy separates the identity and arguments in an Antigravity lazy wrapper.
func UnwrapLazy(name string, args map[string]any) (server, tool string, flat map[string]any, ok bool) {
	tool, _ = args[toolKey].(string)
	tool = strings.TrimSpace(tool)
	server, hasServer := args[serverKey].(string)
	// ToolName and Arguments alone can belong to a third-party dispatch tool.
	const lazyCall = "call_mcp_tool"
	if tool == "" || !hasServer && name != lazyCall && !strings.HasPrefix(name, LazyTitlePrefix) {
		return "", "", nil, false
	}
	server = strings.TrimSpace(server)
	if server != "" {
		tool = strings.TrimPrefix(tool, namePrefix+server+nameSeparator)
	}
	if isSubfleetServer(server) && isSubfleetTool(tool) {
		server = client.SubfleetServerKey
	}
	inner, _ := args[argsKey].(map[string]any)
	return server, tool, inner, true
}

// EagerIdentity strips the display prefix from an eager name and identifies only exact Subfleet tools.
func EagerIdentity(name string) (server, tool string, ok bool) {
	name = strings.TrimSpace(strings.TrimPrefix(name, RunPrefix))
	if !strings.HasPrefix(name, namePrefix) {
		return "", "", false
	}
	const subfleet = client.SubfleetServerKey
	tool, qualified := strings.CutPrefix(name, namePrefix+subfleet+nameSeparator)
	if qualified {
		if isSubfleetTool(tool) {
			return subfleet, tool, true
		}
		// Only the known session alias can extend the canonical namespace.
		suffix, operation, scoped := strings.Cut(tool, nameSeparator)
		if scoped && isSubfleetServer(subfleet+nameSeparator+suffix) && isSubfleetTool(operation) {
			return subfleet, operation, true
		}
	}
	return "", name, true
}

// isSubfleetServer recognizes the canonical name and Antigravity's session-local alias.
func isSubfleetServer(server string) bool {
	if server == client.SubfleetServerKey {
		return true
	}
	suffix, scoped := strings.CutPrefix(server, client.SubfleetServerKey+nameSeparator)
	if !scoped || len(suffix) != aliasLength {
		return false
	}
	for i := range len(suffix) {
		b := suffix[i]
		if (b < '0' || b > '9') && (b < 'a' || b > 'f') {
			return false
		}
	}
	return true
}

// isSubfleetTool checks whether a name is an actual Subfleet MCP operation.
func isSubfleetTool(tool string) bool {
	switch tool {
	case initTool, listAgentsTool, agentStatusTool:
		return true
	default:
		const subfleet = client.SubfleetServerKey
		return subfleetmcp.WorkflowMutationOp(subfleet, tool) != "" ||
			subfleetmcp.WorkflowReadOp(subfleet, tool) != "" ||
			subfleetmcp.MemoryOp(subfleet, tool) != "" ||
			subfleetmcp.IsVerifiedDelegation(subfleet, tool)
	}
}

// Subject chooses the standard argument subject before the Antigravity tool summary.
func Subject(args map[string]any) string {
	return cmp.Or(
		common.DefaultToolSubject(args),
		common.ToolSubject(args, commandTitleKey, commandSnakeKey, commandCamelKey),
		strings.TrimSpace(common.ToolSubject(args, summaryKey)),
	)
}

// Argument keys and native aliases handled by both profiles.
const (
	commandKey         = "command"
	commandTitleKey    = "CommandLine"
	commandSnakeKey    = "command_line"
	commandCamelKey    = "commandLine"
	workingDirKey      = "working_dir"
	cwdKey             = "Cwd"
	workingDirTitleKey = "WorkingDirectory"
	outputKey          = "output"
	outputCamelKey     = "combinedOutput"
	outputSnakeKey     = "combined_output"
	exitCodeKey        = "exit_code"
	exitCodeCamelKey   = "exitCode"
)

// NormalizeArgs maps Antigravity command, working directory, output, and exit code aliases.
func NormalizeArgs(in map[string]any) map[string]any {
	out := maps.Clone(in)
	promoteKey(out, commandKey, commandTitleKey, commandSnakeKey, commandCamelKey)
	promoteKey(out, workingDirKey, cwdKey, workingDirTitleKey)
	promoteKey(out, outputKey, outputCamelKey, outputSnakeKey)
	promoteKey(out, exitCodeKey, exitCodeCamelKey)
	return out
}

// promoteKey moves one alias only when the canonical key is free; competing fields are evidence.
func promoteKey(args map[string]any, target string, aliases ...string) {
	if _, exists := args[target]; exists {
		return
	}
	for _, alias := range aliases {
		val, ok := args[alias]
		if !ok {
			continue
		}
		args[target] = val
		delete(args, alias)
		return
	}
}
