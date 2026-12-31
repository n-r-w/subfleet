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

	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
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
	call, err := newRPCCall(framing.CommandGetState, "", "", "")
	if err != nil {
		return err
	}
	if requestErr := t.request(ctx, call); requestErr != nil {
		return fmt.Errorf("query reopened Pi conversation: %w", requestErr)
	}
	var reply struct {
		Data nativeState `json:"data"`
	}
	if decodeErr := json.Unmarshal(call.body, &reply); decodeErr != nil {
		return fmt.Errorf("decode reopened Pi conversation: %w", decodeErr)
	}
	if validateErr := reply.Data.validate(req.BackendID, req.PhysicalCWD, t.process.LaunchedAt); validateErr != nil {
		return validateErr
	}
	var window int64
	if json.Unmarshal(reply.Data.Model.Window, &window) == nil && window > 0 {
		t.window.Store(window)
	}
	t.refreshUsage(ctx)
	return nil
}

// validate checks native evidence of loaded, persistent context for this conversation and project.
func (s nativeState) validate(id, physicalCWD string, launchedAt time.Time) error {
	switch {
	case s.ID != id:
		return fmt.Errorf("backend Pi reopened conversation %q instead of saved conversation %q", s.ID, id)
	case s.File == "":
		return errors.New("saved Pi conversation is nonpersistent: get_state reported no sessionFile")
	case s.Messages <= 0:
		return errors.New("saved Pi conversation has no loaded messages")
	case s.Streaming || s.Pending != 0:
		return errors.New("reopened Pi conversation already has active or queued work")
	case !filepath.IsAbs(s.File):
		return fmt.Errorf("backend Pi reported a non-absolute session file %q", s.File)
	}
	return verifyNativeHeader(s.File, id, physicalCWD, launchedAt)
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
