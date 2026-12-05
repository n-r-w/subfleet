package readiness

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// launchDiagnostic recognizes native error or fatal log lines without including the whole pane or log.
var launchDiagnostic = regexp.MustCompile(`^[EF]\d{4}\s`)

// loginEvidence looks for completed initialization and retains the latest native startup diagnostic.
func loginEvidence(logPath string) (_ bool, _ string, err error) {
	//nolint:gosec // This path is the tmux driver's private per-launch log.
	file, err := os.Open(logPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, fmt.Sprintf("waiting for Antigravity startup log %q", logPath), nil
	}
	if err != nil {
		return false, "", fmt.Errorf("open Antigravity startup log: %w", err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	const login = "Experiments refreshed after login"
	scanner := bufio.NewScanner(file)
	var detail string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, login) {
			return true, "", nil
		}
		if launchDiagnostic.MatchString(line) {
			detail = line
		}
	}
	if detail == "" {
		detail = "waiting for Antigravity login refresh"
	}
	return false, detail, scanner.Err()
}
