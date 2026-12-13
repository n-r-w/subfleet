//go:build integration

package harness

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// delivery separates the bearer from the task the controlled peer acts on.
var delivery = regexp.MustCompile(`^Subfleet session_token=(sfs_[a-f0-9]{64}) \| `)

// runID identifies the base32 value supplied by crypto/rand.Text in workflow follow-ups.
var runID = regexp.MustCompile(`\b[A-Z2-7]{26,}\b`)

// FindRunID extracts the delivered run reference independently of the surrounding instructions.
func FindRunID(message string) string { return runID.FindString(message) }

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
	task := message[len(match):]
	prefix, text, separated := strings.CutLast(task, " | ")
	if separated && (strings.HasSuffix(prefix, "}") || runID.MatchString(prefix)) {
		task = text
	}
	if strings.HasPrefix(task, "probe:") {
		data, err := json.Marshal(map[string]string{"message": message})
		if err != nil {
			return err.Error()
		}
		if err := os.WriteFile("delivered", data, 0o600); err != nil {
			return err.Error()
		}
	}
	return task
}

// ObserveDelivery reads the ordinary message received by a controlled peer.
func ObserveDelivery(cwd string) (any, error) {
	data, err := os.ReadFile(filepath.Join(cwd, "delivered"))
	if err != nil {
		return nil, err
	}
	var last struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(data, &last); err != nil {
		return nil, err
	}
	message := last.Message
	body := strings.TrimPrefix(message, delivery.FindString(message))
	result := map[string]any{"proof": Proof(message), "task": body}
	if context, task, ok := strings.CutLast(body, " | "); ok {
		result["task"] = task
		if start := strings.IndexByte(context, '{'); start >= 0 {
			var activation map[string]any
			if err := json.Unmarshal([]byte(context[start:]), &activation); err != nil {
				return nil, err
			}
			result["activation"] = activation
		} else {
			result["guidance"] = context
			result["run_id"] = FindRunID(context)
		}
	}
	return result, nil
}
