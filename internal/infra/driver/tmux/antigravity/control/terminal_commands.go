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
	const (
		cmdAddDir        = "/add-dir"
		cmdAgents        = "/agents"
		cmdArtifact      = "/artifact"
		cmdBtw           = "/btw"
		cmdChangelog     = "/changelog"
		cmdClear         = "/clear"
		cmdConfig        = "/config"
		cmdContext       = "/context"
		cmdCopy          = "/copy"
		cmdCredentials   = "/credentials"
		cmdCredits       = "/credits"
		cmdDiff          = "/diff"
		cmdEffort        = "/effort"
		exit             = "/exit"
		cmdFeedback      = "/feedback"
		cmdFork          = "/fork"
		cmdHelp          = "/help"
		cmdHooks         = "/hooks"
		cmdKeybindings   = "/keybindings"
		cmdLogout        = "/logout"
		cmdMcp           = "/mcp"
		cmdMemory        = "/memory"
		cmdModel         = "/model"
		cmdOpen          = "/open"
		cmdPermissions   = "/permissions"
		cmdPlugin        = "/plugin"
		cmdProjects      = "/projects"
		cmdRemoteControl = "/remote-control"
		cmdRename        = "/rename"
		cmdResume        = "/resume"
		cmdRewind        = "/rewind"
		cmdSkills        = "/skills"
		cmdStatusline    = "/statusline"
		cmdTasks         = "/tasks"
		cmdTheme         = "/theme"
		cmdThinking      = "/thinking"
		cmdTitle         = "/title"
		cmdUpgrade       = "/upgrade"
		cmdUsage         = "/usage"
		cmdBranch        = "/branch"
		cmdCreds         = "/creds"
		cmdNew           = "/new"
		cmdQuit          = "/quit"
		cmdQuota         = "/quota"
		cmdSettings      = "/settings"
		cmdSwitch        = "/switch"
		cmdUndo          = "/undo"
	)
	if strings.TrimSpace(prompt) == exit {
		return false, fmt.Errorf("command %q closes the managed Antigravity pane", exit)
	}
	// The interactive terminal has no command inventory RPC. Match complete built-in names and aliases.
	fields := strings.Fields(prompt)
	if len(fields) == 0 {
		return false, nil
	}
	switch strings.ToLower(fields[0]) {
	case cmdAddDir,
		cmdAgents,
		cmdArtifact,
		cmdBtw,
		cmdChangelog,
		cmdClear,
		cmdConfig,
		cmdContext,
		cmdCopy,
		cmdCredentials,
		cmdCredits,
		cmdDiff,
		cmdEffort,
		exit,
		cmdFeedback,
		cmdFork,
		cmdHelp,
		cmdHooks,
		cmdKeybindings,
		cmdLogout,
		cmdMcp,
		cmdMemory,
		cmdModel,
		cmdOpen,
		cmdPermissions,
		cmdPlugin,
		cmdProjects,
		cmdRemoteControl,
		cmdRename,
		cmdResume,
		cmdRewind,
		cmdSkills,
		cmdStatusline,
		cmdTasks,
		cmdTheme,
		cmdThinking,
		cmdTitle,
		cmdUpgrade,
		cmdUsage,
		cmdBranch,
		cmdCreds,
		cmdNew,
		cmdQuit,
		cmdQuota,
		cmdSettings,
		cmdSwitch,
		cmdUndo:
		return true, nil
	}
	return false, nil
}
