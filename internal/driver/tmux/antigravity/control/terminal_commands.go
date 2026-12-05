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

// ValidatePrompt rejects an input that would close the managed conversation instead of starting a turn.
func ValidatePrompt(prompt string) error {
	const exit = "/exit"
	if strings.TrimSpace(prompt) == exit {
		return fmt.Errorf("command %q closes the managed Antigravity pane", exit)
	}
	return nil
}
