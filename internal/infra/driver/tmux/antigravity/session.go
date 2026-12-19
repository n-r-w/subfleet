package antigravity

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"

	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity/observation"
)

// privateDirectory limits runtime log directories to the daemon user.
const privateDirectory = 0o700

// runtimeState stores Antigravity's private per-launch log path inside tmux's opaque retainedRuntime.ProfileState.
type runtimeState struct {
	LogPath string `json:"log_path"` // LogPath is the absolute per-launch diagnostic log file path.
}

// launchSession owns per-launch Antigravity dataDir, private launch log path, and version-routed operations.
type launchSession struct {
	profile profile            // profile supplies the version-routed Antigravity operation hooks.
	ctx     tmux.LaunchContext // ctx holds immutable launch selections for argv construction.
	dataDir string             // dataDir is the absolute Antigravity data directory.
	logPath string             // logPath is the private per-launch diagnostic log file path.
	mode    string             // mode is the configured interactive Antigravity CLI mode.
	agent   string             // agent is the resolved managed or native agent definition name.
}

// launchSession implements tmux.Session.
var _ tmux.Session = (*launchSession)(nil)

// State encodes the private launch log path for cross-restart recovery and cleanup.
func (s *launchSession) State() ([]byte, error) {
	return json.Marshal(runtimeState{LogPath: s.logPath})
}

// Arguments builds direct argv for the selected interactive Antigravity conversation and role.
func (s *launchSession) Arguments() ([]string, error) {
	return s.profile.arguments(launch.ArgsInput{
		CWD:       s.ctx.CWD,
		LogPath:   s.logPath,
		BackendID: s.ctx.BackendID,
		Model:     s.ctx.Model,
		Effort:    s.ctx.Effort,
		Mode:      s.mode,
		Agent:     s.agent,
		ExtraArgs: s.ctx.ExtraArgs,
	})
}

// Ready checks screen readiness and, during initial startup, the Antigravity readiness log marker.
func (s *launchSession) Ready(screen string, initial bool) (tmux.Readiness, error) {
	logPath := ""
	if initial {
		logPath = s.logPath
	}
	return s.profile.ready(screen, logPath)
}

// Identity discovers the active Antigravity conversation ID for pid in dataDir.
func (s *launchSession) Identity(ctx context.Context, pid int) (string, error) {
	return s.profile.identity(ctx, s.dataDir, pid)
}

// Idle reports whether conversation id is currently idle in dataDir.
func (s *launchSession) Idle(ctx context.Context, id string) (bool, error) {
	return s.profile.idle(ctx, s.dataDir, id)
}

// Begin starts observing a turn using Antigravity's dataDir and private launch log.
func (s *launchSession) Begin(ctx context.Context, conversationID, previous string) (tmux.Observer, error) {
	return s.profile.begin(ctx, observation.Context{
		DataDir:        s.dataDir,
		ConversationID: conversationID,
		LogPath:        s.logPath,
	}, previous)
}

// Restore restores observation for an existing conversation using Antigravity's dataDir and private launch log.
func (s *launchSession) Restore(
	ctx context.Context, conversationID, saved string, active bool,
) (tmux.Observer, error) {
	return s.profile.restore(ctx, observation.Context{
		DataDir:        s.dataDir,
		ConversationID: conversationID,
		LogPath:        s.logPath,
	}, saved, active)
}

// ClassifyPrompt checks for native commands under Antigravity's interactive terminal constraints.
func (s *launchSession) ClassifyPrompt(prompt string) (bool, error) {
	return s.profile.classifyPrompt(prompt)
}

// InterruptKey returns the terminal key Antigravity uses to interrupt an active turn.
func (s *launchSession) InterruptKey() string {
	return s.profile.interruptKey()
}

// Close removes the per-launch Antigravity diagnostic log file.
func (s *launchSession) Close() error {
	return removeLaunchLog(s.logPath)
}

// removeLaunchLog removes one per-launch diagnostic log file safely.
func removeLaunchLog(path string) error {
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove Antigravity terminal launch log: %w", err)
	}
	return nil
}
