// Package readiness detects when an Antigravity pane is ready to accept input.
package readiness

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
)

// promptMarker identifies the native editor rather than model output alone.
var promptMarker = regexp.MustCompile(`(?m)(?:^|[\s│┃])>(?:[ \t]|$)`)

// startupOverlay identifies prompt-like screens that cannot accept input yet.
var startupOverlay = regexp.MustCompile(`(?i)Signing in\.{3}|esc to dismiss`)

// activeTurnFooter identifies an active Antigravity turn footer below the editor prompt.
var activeTurnFooter = regexp.MustCompile(`(?i)esc to cancel`)

// launchBlocker identifies native startup errors that require intervention rather than waiting.
var launchBlocker = regexp.MustCompile(`(?i)Agent Not Found|Do you trust the contents of this project\?`)

// CheckReady checks the visible editor footer and, during startup, startup blockers, overlays, and login refresh.
func CheckReady(screen, logPath string) (tmux.Readiness, error) {
	const shortcuts, editor = "? for shortcuts", "waiting for the Antigravity editor"
	footer, hasPrompt := editorFooter(screen)
	usable := hasPrompt && strings.Contains(footer, shortcuts) && !activeTurnFooter.MatchString(footer)
	if logPath == "" {
		return tmux.Readiness{
			Ready:      usable,
			WaitingFor: editor,
		}, nil
	}
	for line := range strings.SplitSeq(screen, "\n") {
		if launchBlocker.MatchString(line) {
			return tmux.Readiness{}, fmt.Errorf("blocked Antigravity startup: %s", line)
		}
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
		Ready:      usable && !startupOverlay.MatchString(screen),
		WaitingFor: editor,
	}, nil
}

// editorFooter extracts the visible lines below the last editor prompt line.
func editorFooter(screen string) (string, bool) {
	matches := promptMarker.FindAllStringIndex(screen, -1)
	if len(matches) == 0 {
		return "", false
	}
	tail := screen[matches[len(matches)-1][1]:]
	_, footer, found := strings.Cut(tail, "\n")
	if !found {
		return "", true
	}
	return footer, true
}
