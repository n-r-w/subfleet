//go:build integration

package harness

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// runID identifies the base32 value supplied by crypto/rand.Text in workflow follow-ups.
var runID = regexp.MustCompile(`\b[A-Z2-7]{26,}\b`)

// FindRunID extracts the delivered run reference independently of the surrounding instructions.
func FindRunID(message string) string { return runID.FindString(message) }

// Task records probe input and extracts the ordinary task for controlled peers.
func Task(message string) string {
	task := message
	prefix, text, separated := strings.CutLast(task, " | ")
	if separated && (strings.HasSuffix(prefix, "}") || runID.MatchString(prefix)) {
		task = text
	}
	if strings.HasPrefix(task, "probe:") || strings.HasSuffix(task, " native turn") {
		if err := os.WriteFile("session-id", []byte(os.Getenv("SUBFLEET_SESSION_ID")), 0o600); err != nil {
			return err.Error()
		}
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
	id, err := os.ReadFile(filepath.Join(cwd, "session-id"))
	if err != nil {
		return nil, err
	}
	body := last.Message
	result := map[string]any{"session_id": string(id), "task": body}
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
