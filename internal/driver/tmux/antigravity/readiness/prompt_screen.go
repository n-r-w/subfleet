// Package readiness detects when an Antigravity pane is ready to accept input.
package readiness

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/n-r-w/subfleet-go/internal/driver/tmux"
)

// promptMarker identifies the native editor rather than model output alone.
var promptMarker = regexp.MustCompile(`(?m)(?:^|[\s│┃])>(?:[ \t]|$)`)

// startupOverlay identifies prompt-like screens that cannot accept input yet.
var startupOverlay = regexp.MustCompile(`(?i)Signing in\.{3}|esc to dismiss`)

// launchBlocker identifies native startup errors that require intervention rather than waiting.
var launchBlocker = regexp.MustCompile(`(?i)Agent Not Found|Do you trust the contents of this project\?`)

// CheckReady checks the visible editor and the startup refresh marker for new panes.
func CheckReady(screen, logPath string) (tmux.Readiness, error) {
	for line := range strings.SplitSeq(screen, "\n") {
		if launchBlocker.MatchString(line) {
			return tmux.Readiness{}, fmt.Errorf("blocked Antigravity startup: %s", line)
		}
	}
	const shortcuts, editor = "? for shortcuts", "waiting for the Antigravity editor"
	usable := strings.Contains(screen, shortcuts) && promptMarker.MatchString(screen) &&
		!startupOverlay.MatchString(screen)
	if logPath == "" {
		return tmux.Readiness{
			Ready:      usable,
			WaitingFor: editor,
		}, nil
	}
	refreshed, detail, err := loginEvidence(logPath)
	if err != nil {
		return tmux.Readiness{}, err
	}
	if !refreshed {
		return tmux.Readiness{
			Ready:      false,
			WaitingFor: detail,
		}, nil
	}
	return tmux.Readiness{
		Ready:      usable,
		WaitingFor: editor,
	}, nil
}
