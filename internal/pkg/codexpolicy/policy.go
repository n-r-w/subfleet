// Package codexpolicy defines Codex host tools blocked in delegated sessions.
package codexpolicy

import (
	"slices"
	"strings"
)

// Codex host tool names forbidden inside delegated sessions.
const (
	sendMessageToUserAsync = "send_message_to_user_async"
	requestUserInputAsync  = "request_user_input_async"
)

// blockedTools returns the list of Codex host tools blocked for delegated sessions.
func blockedTools() []string {
	return []string{sendMessageToUserAsync, requestUserInputAsync}
}

// Matcher returns the anchored PreToolUse matcher installed in Codex.
func Matcher() string {
	return "^(" + strings.Join(blockedTools(), "|") + ")$"
}

// IsBlocked reports whether a delegated session may not invoke the named tool.
func IsBlocked(name string) bool {
	return slices.Contains(blockedTools(), name)
}
