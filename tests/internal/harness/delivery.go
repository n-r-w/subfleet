//go:build integration

package harness

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// delivery identifies the credential field independently of the introductory text.
var delivery = regexp.MustCompile(`\bsession_token=(sfs_[a-f0-9]{64})\b`)

// runID identifies the base32 value supplied by crypto/rand.Text in workflow follow-ups.
var runID = regexp.MustCompile(`\b[A-Z2-7]{26,}\b`)

// FindRunID extracts the delivered run reference independently of the surrounding instructions.
func FindRunID(message string) string { return runID.FindString(message) }

// SplitDelivery separates the session credential from the remaining context and task.
func SplitDelivery(message string) (proof, body string) {
	header, body, ok := strings.Cut(message, " | ")
	if ok {
		if match := delivery.FindStringSubmatch(header); match != nil {
			return match[1], body
		}
	}
	return "", message
}

// Task returns the delivered task only when a session proof accompanied it.
func Task(message string) string {
	proof, task := SplitDelivery(message)
	if proof == "" {
		return "missing or malformed session credential"
	}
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
	proof, body := SplitDelivery(last.Message)
	result := map[string]any{"proof": proof, "task": body}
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
