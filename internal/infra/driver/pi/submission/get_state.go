package submission

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// nativeState identifies the transcript Pi loaded, rather than the ID requested at startup.
type nativeState struct {
	ID         string      `json:"sessionId"`           // Active native conversation ID.
	File       string      `json:"sessionFile"`         // Absolute path to the persisted transcript file.
	Messages   int         `json:"messageCount"`        // Number of messages currently loaded in memory.
	Streaming  bool        `json:"isStreaming"`         // Whether Pi is currently generating a turn.
	Pending    int         `json:"pendingMessageCount"` // Number of queued pending messages.
	Compacting bool        `json:"isCompacting"`        // Whether Pi is compacting conversation history.
	Model      nativeModel `json:"model"`               // Currently selected model metadata.
	Thinking   string      `json:"thinkingLevel"`       // Currently active thinking level.
}

// selection extracts the qualified model and thinking pair from native state.
func (state nativeState) selection() chat.Selection {
	return chat.Selection{
		Model:    state.Model.name(),
		Thinking: state.Thinking,
	}
}

// validateFresh confirms a new managed session has no history and optionally matches configured overrides.
func (state nativeState) validateFresh(snapshot launch.Snapshot, relaxSelector bool) error {
	if state.Messages != 0 {
		return errors.New("new Pi session already has history")
	}
	if relaxSelector {
		return nil
	}
	if snapshot.Model != "" && snapshot.Model != state.Model.ID && snapshot.Model != state.Model.name() ||
		snapshot.Thinking != "" && snapshot.Thinking != state.Thinking {
		return fmt.Errorf("unexpected Pi model or thinking: %s / %s", state.Model.name(), state.Thinking)
	}
	return nil
}

// checkIdle verifies persistence and quiescence without requiring existing history.
func (state nativeState) checkIdle(expectedID string) error {
	switch {
	case state.ID != expectedID:
		return fmt.Errorf("opened Pi session %q instead of %q", state.ID, expectedID)
	case state.File == "":
		return errors.New("saved Pi conversation is nonpersistent: get_state reported no sessionFile")
	case state.Streaming || state.Compacting || state.Pending != 0:
		return errors.New("backend Pi conversation already has active or queued work")
	}
	return nil
}

// validateSaved checks the loaded history and transcript after idle qualification.
func (state nativeState) validateSaved(id, physicalCWD string, launchedAt time.Time) error {
	if state.Messages <= 0 {
		return errors.New("saved Pi conversation has no loaded messages")
	}
	if !filepath.IsAbs(state.File) {
		return fmt.Errorf("backend Pi reported a non-absolute session file %q", state.File)
	}
	return verifyNativeHeader(state.File, id, physicalCWD, launchedAt)
}

// nativeHeader is the first record of a persisted Pi conversation.
type nativeHeader struct {
	Type    string    `json:"type"`      // Record type discriminator ("session").
	ID      string    `json:"id"`        // Persisted conversation UUID.
	CWD     string    `json:"cwd"`       // Project working directory recorded at creation.
	Created time.Time `json:"timestamp"` // Creation timestamp of the session file.
}

// ConfirmResume implements Pi's get_state resume verification.
func ConfirmResume(ctx context.Context, t *Transport, req executionuc.LaunchRequest) error {
	ctx, cancel := context.WithTimeout(ctx, framing.AckTimeout)
	defer cancel()
	state, err := t.getState(ctx)
	if err != nil {
		return fmt.Errorf("query reopened Pi conversation: %w", err)
	}
	if idleErr := state.checkIdle(req.BackendID); idleErr != nil {
		return idleErr
	}
	if validateErr := state.validateSaved(req.BackendID, req.PhysicalCWD, t.process.LaunchedAt); validateErr != nil {
		return validateErr
	}
	var window int64
	if json.Unmarshal(state.Model.Window, &window) == nil && window > 0 {
		t.window.Store(window)
	}
	t.refreshUsage(ctx)
	return nil
}

// getState reads a single correlated snapshot for qualification or steering.
func (t *Transport) getState(ctx context.Context) (nativeState, error) {
	var state nativeState
	err := t.query(ctx, framing.CommandGetState, &state)
	return state, err
}

// verifyNativeHeader reads only the transcript header to confirm project and durable identity.
func verifyNativeHeader(path, id, physicalCWD string, launchedAt time.Time) (err error) {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat saved Pi session file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("saved Pi session file %q is not a regular file", path)
	}
	//nolint:gosec // The operator-selected backend reports its own transcript path for this local conversation.
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open saved Pi session file: %w", err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	scanner := bufio.NewScanner(file)
	if !scanner.Scan() {
		return errors.Join(errors.New("saved Pi session file has no header"), scanner.Err())
	}
	var header nativeHeader
	if decodeErr := json.Unmarshal(scanner.Bytes(), &header); decodeErr != nil {
		return fmt.Errorf("decode saved Pi session header: %w", decodeErr)
	}
	const sessionHeader = "session"
	if header.Type != sessionHeader || header.ID != id || !filepath.IsAbs(header.CWD) {
		return fmt.Errorf("the Pi session file does not identify the saved conversation %q", id)
	}
	if header.CWD != physicalCWD {
		// Native evidence may use an equivalent spelling. Compare it to the bound directory, not the authored alias.
		savedProject, savedErr := os.Stat(physicalCWD)
		nativeProject, nativeErr := os.Stat(header.CWD)
		if pathErr := errors.Join(savedErr, nativeErr); pathErr != nil {
			return fmt.Errorf("inspect Pi session project: %w", pathErr)
		}
		if !os.SameFile(savedProject, nativeProject) {
			return fmt.Errorf("the Pi session project %q does not match the saved project %q", header.CWD, physicalCWD)
		}
	}
	// Pi creates the header using an ISO timestamp with millisecond precision.
	if header.Created.IsZero() || !header.Created.Before(launchedAt.Truncate(time.Millisecond)) {
		return fmt.Errorf("the Pi session file %q does not predate the continuation process", path)
	}
	return nil
}
