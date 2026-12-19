//go:build integration

package antigravity

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Fixture artifact filenames used to observe launch attempts and cleanup isolation.
const (
	agyLaunchAttempts  = "tmux-spawn-attempts"
	agyPasteBuffers    = "tmux-paste-buffers"
	agyUnrelatedBuffer = "fixture-unrelated"
	agyUnrelatedLog    = "fixture-unrelated.log"
)

// LaunchAudit reads what the real client's private forwarding wrapper observed before execution.
func (h *Fixture) LaunchAudit(_ context.Context, in struct {
	CWD           string `json:"cwd"`
	AuditCommands bool   `json:"audit_commands"`
},
) (any, error) {
	data, err := os.ReadFile(filepath.Join(h.dir, agyLaunchAttempts))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	_, err = os.Stat(filepath.Join(in.CWD, "pids"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	facts := map[string]any{"attempts": len(strings.Fields(string(data))), "peer_started": err == nil}
	if in.AuditCommands {
		commands, readErr := os.ReadFile(filepath.Join(h.dir, "tmux-recovery-commands"))
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			return nil, readErr
		}
		facts["commands"] = append([]string{}, strings.Fields(string(commands))...)
	}
	return facts, nil
}

// Artifacts observes owned and unrelated native cleanup effects before teardown.
func (h *Fixture) Artifacts(ctx context.Context, in struct {
	SeedUnrelated bool `json:"seed_unrelated"`
},
) (any, error) {
	socket, err := os.ReadFile(filepath.Join(h.dir, agySocketFile))
	if err != nil {
		return nil, err
	}
	bin, err := exec.LookPath("tmux")
	if err != nil {
		return nil, err
	}
	logDir := filepath.Join(h.dir, "state", "tmux-logs")
	if in.SeedUnrelated {
		if _, seedErr := fixtureTmux(
			ctx,
			bin,
			string(socket),
			"set-buffer",
			"-b",
			agyUnrelatedBuffer,
			"fixture",
		); seedErr != nil {
			return nil, seedErr
		}
		if seedErr := os.WriteFile(filepath.Join(logDir, agyUnrelatedLog), []byte("fixture"), 0o600); seedErr != nil {
			return nil, seedErr
		}
	}
	buffers, err := fixtureTmux(ctx, bin, string(socket), "list-buffers", "-F", "#{buffer_name}")
	if err != nil {
		return nil, err
	}
	logs, err := os.ReadDir(logDir)
	if err != nil {
		return nil, err
	}
	logNames := make([]string, 0, len(logs))
	var target string
	for _, log := range logs {
		if log.Name() != agyUnrelatedLog {
			target = strings.TrimSuffix(log.Name(), ".log")
		}
		logNames = append(logNames, log.Name())
	}
	pasteBuffers, err := os.ReadFile(filepath.Join(h.dir, agyPasteBuffers))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return map[string]any{
		"buffers": sortedAgyNames(buffers), "logs": logNames, "at_paste": sortedAgyNames(string(pasteBuffers)),
		"target": target,
	}, nil
}

// sortedAgyNames returns unordered native names in a stable comparison order.
func sortedAgyNames(raw string) []string {
	names := append([]string{}, strings.Fields(raw)...)
	slices.Sort(names)
	return names
}
