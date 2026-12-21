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
	stopAgentTool   = "subagent_stop"
)

// UnwrapLazy separates the identity and arguments in an Antigravity lazy wrapper.
func UnwrapLazy(name string, args map[string]any) (server, tool string, flat map[string]any, ok bool) {
	tool, _ = args[toolKey].(string)
	tool = strings.TrimSpace(tool)
	server, hasServer := args[serverKey].(string)
	_, hasArgs := args[argsKey]
	if tool == "" || !hasServer && !hasArgs && !strings.HasPrefix(name, LazyTitlePrefix) {
		return "", "", nil, false
	}
	server = strings.TrimSpace(server)
	if server != "" {
		tool = strings.TrimPrefix(tool, namePrefix+server+nameSeparator)
	}
	inner, _ := args[argsKey].(map[string]any)
	return server, tool, NormalizeArgs(inner), true
}

// EagerIdentity strips the display prefix from an eager name and identifies only exact Subfleet tools.
func EagerIdentity(name string) (server, tool string, ok bool) {
	name = strings.TrimSpace(strings.TrimPrefix(name, RunPrefix))
	if !strings.HasPrefix(name, namePrefix) {
		return "", "", false
	}
	const subfleet = client.SubfleetServerKey
	tool, qualified := strings.CutPrefix(name, namePrefix+subfleet+nameSeparator)
	if qualified && isSubfleetTool(tool) {
		return subfleet, tool, true
	}
	return "", name, true
}

// isSubfleetTool checks whether a name is an actual Subfleet MCP operation.
func isSubfleetTool(tool string) bool {
	switch tool {
	case initTool, listAgentsTool, agentStatusTool, stopAgentTool:
		return true
	default:
		const subfleet = client.SubfleetServerKey
		return subfleetmcp.WorkflowMutationOp(subfleet, tool) != "" ||
			subfleetmcp.WorkflowReadOp(subfleet, tool) != "" ||
			subfleetmcp.IsVerifiedDelegation(subfleet, tool)
	}
}

// Subject chooses the standard argument subject before the Antigravity tool summary.
func Subject(args map[string]any) string {
	return cmp.Or(common.DefaultToolSubject(args), strings.TrimSpace(common.ToolSubject(args, summaryKey)))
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

// promoteKey copies the first present alias into an absent target and removes aliases.
func promoteKey(args map[string]any, target string, aliases ...string) {
	_, hasTarget := args[target]
	for _, alias := range aliases {
		val, ok := args[alias]
		if !ok {
			continue
		}
		if !hasTarget {
			args[target] = val
			hasTarget = true
		}
		delete(args, alias)
	}
}
