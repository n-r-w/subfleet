package setup

import "strings"

// HookSubcommand is the command fragment identifying a managed hook.
type HookSubcommand string

// Matches accepts a fragment followed by a space, tab or the end of the command.
func (subcmd HookSubcommand) Matches(command string) bool {
	for {
		idx := strings.Index(command, string(subcmd))
		if idx < 0 {
			return false
		}
		after := command[idx+len(subcmd):]
		if after == "" || after[0] == ' ' || after[0] == '\t' {
			return true
		}
		command = command[idx+1:]
	}
}
