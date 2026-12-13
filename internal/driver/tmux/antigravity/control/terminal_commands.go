// Package control validates Antigravity prompts and provides terminal control keys.
package control

import (
	"fmt"
	"strings"
)

// InterruptKey returns the tmux key name used to interrupt Antigravity.
func InterruptKey() string {
	const key = "Escape"
	return key
}

// ClassifyPrompt preserves interactive built-ins and rejects the reserved exit command.
func ClassifyPrompt(prompt string) (bool, error) {
	const exit = "/exit"
	if strings.TrimSpace(prompt) == exit {
		return false, fmt.Errorf("command %q closes the managed Antigravity pane", exit)
	}
	// The interactive terminal has no command inventory RPC. Match complete built-in names and aliases.
	fields := strings.Fields(prompt)
	if len(fields) == 0 {
		return false, nil
	}
	switch strings.ToLower(fields[0]) {
	case "/add-dir",
		"/agents",
		"/artifact",
		"/btw",
		"/changelog",
		"/clear",
		"/config",
		"/context",
		"/copy",
		"/credentials",
		"/credits",
		"/diff",
		"/effort",
		"/exit",
		"/feedback",
		"/fork",
		"/help",
		"/hooks",
		"/keybindings",
		"/logout",
		"/mcp",
		"/memory",
		"/model",
		"/open",
		"/permissions",
		"/plugin",
		"/projects",
		"/remote-control",
		"/rename",
		"/resume",
		"/rewind",
		"/skills",
		"/statusline",
		"/tasks",
		"/theme",
		"/thinking",
		"/title",
		"/upgrade",
		"/usage",
		"/branch",
		"/creds",
		"/new",
		"/quit",
		"/quota",
		"/settings",
		"/switch",
		"/undo":
		return true, nil
	}
	return false, nil
}
