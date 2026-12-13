//go:build integration

package harness

import "regexp"

// delivery separates the bearer from the task the controlled peer acts on.
var delivery = regexp.MustCompile(`^Subfleet session_token=(sfs_[a-f0-9]{64}) \| `)

// Proof extracts the session credential seen on the peer's input channel.
func Proof(message string) string {
	matches := delivery.FindStringSubmatch(message)
	if len(matches) == 0 {
		return ""
	}
	return matches[1]
}

// Task returns the delivered task only when a session proof accompanied it.
func Task(message string) string {
	match := delivery.FindString(message)
	if match == "" {
		return "missing or malformed session credential"
	}
	return message[len(match):]
}
