//go:build integration

// Package pi provides the controlled Pi RPC peer and its private gates.
package pi

import (
	"bufio"
	"context"
	_ "embed" // Embed the RPC fixture without consulting an installed Pi binary.
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// Fixture owns a case's Pi executable and private working directories.
type Fixture struct {
	// dir is the physical case directory holding the Pi wrapper executable.
	dir string
	// t registers FIFO cleanup and skips when running against a built daemon.
	t *testing.T
	// built reports whether the case runs an external daemon binary without test SQL functions.
	built bool
}

// New prepares Pi fixture state without starting the peer.
func New(t *testing.T, dir string, built bool) *Fixture {
	return &Fixture{
		dir:   dir,
		t:     t,
		built: built,
	}
}

// piGate is the path, relative to a fixture working directory, that controls settlement.
const piGate = "gate"

// Install writes the test-owned RPC executable used by the configured backend.
func (h *Fixture) Install(script []byte) error {
	return testfs.WriteExecutable(filepath.Join(h.dir, "pi-fixture"), script)
}

// Gate creates an independent fixture working directory and keeps its FIFO open.
func (h *Fixture) Gate(_ context.Context, in struct {
	BeforeAck string `json:"before_ack"`
},
) (any, error) {
	cwd := h.t.TempDir()
	if in.BeforeAck != "" {
		if err := os.WriteFile(filepath.Join(cwd, "before-ack"), []byte(in.BeforeAck+"\n"), 0o600); err != nil {
			return nil, err
		}
	}
	if in.BeforeAck == "control-workflow-first" || in.BeforeAck == "control-binding-first" {
		if h.built {
			h.t.Skip("cold workflow interleaving requires the test-only SQLite function")
		}
		for _, name := range []string{workflowReading, workflowResume} {
			if err := syscall.Mkfifo(filepath.Join(cwd, name), 0o600); err != nil {
				return nil, err
			}
		}
	}
	if in.BeforeAck == "control-fork" {
		const source = `{"type":"session","version":3,"id":"fixture-source"}` + "\n" +
			`{"type":"message","message":{"role":"user","content":"test-owned fork context"}}` + "\n"
		if err := os.WriteFile(filepath.Join(cwd, "fork-source.jsonl"), []byte(source), 0o600); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(cwd, piGate)
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		return nil, err
	}
	keep, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	h.t.Cleanup(func() { _ = keep.Close() })
	return map[string]any{"cwd": cwd}, nil
}

// Release sends the requested command to a fixture waiting on its private FIFO.
func (*Fixture) Release(_ context.Context, in struct {
	CWD     string `json:"cwd"`
	Command string `json:"command"`
},
) (any, error) {
	f, err := os.OpenFile(filepath.Join(in.CWD, piGate), os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	_, err = io.WriteString(f, in.Command+"\n")
	return nil, errors.Join(err, f.Close())
}

// Observe reports process release and how many prompts reached the fixture.
func (h *Fixture) Observe(_ context.Context, in struct {
	CWD                   string   `json:"cwd"`
	AwaitRelease          bool     `json:"await_release"`
	ExpectNoLaunch        bool     `json:"expect_no_launch"`
	CheckNoSteering       bool     `json:"check_no_steering"`
	InspectLaunch         bool     `json:"inspect_launch"`
	RequireInputEOF       bool     `json:"require_input_eof"`
	InspectInput          bool     `json:"inspect_input"`
	InspectSession        bool     `json:"inspect_session"`
	InspectCommands       bool     `json:"inspect_commands"`
	InspectLaunchSettings bool     `json:"inspect_launch_settings"`
	InspectArgv           bool     `json:"inspect_argv"`
	ExpectSubmissions     *int     `json:"expect_submissions"`
	Private               []string `json:"private"`
},
) (any, error) {
	data, err := os.ReadFile(filepath.Join(in.CWD, "pid"))
	if in.ExpectNoLaunch {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]any{"spawned": false}, nil
		}
		if err == nil {
			return map[string]any{"spawned": true}, nil
		}
	}
	if err != nil {
		return nil, err
	}
	gone, err := harness.ProcessesGone(string(data))
	if err != nil {
		return nil, err
	}
	if !gone && in.AwaitRelease {
		return nil, errors.New("Pi fixture process is still alive before daemon shutdown")
	}
	if in.RequireInputEOF {
		if _, statErr := os.Stat(filepath.Join(in.CWD, "intent-eof")); statErr != nil {
			return nil, fmt.Errorf("observe Pi fixture stdin EOF: %w", statErr)
		}
	}
	file, err := os.Open(filepath.Join(in.CWD, "submitted"))
	if err != nil {
		return nil, err
	}
	var lastInput string
	count := 0
	hasSteering := false
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		count++
		hasSteering = hasSteering || strings.Contains(lines.Text(), `"streamingBehavior":`)
		if in.InspectInput || len(in.Private) > 0 {
			var request struct {
				Message string `json:"message"`
			}
			if decodeErr := json.Unmarshal(lines.Bytes(), &request); decodeErr != nil {
				return nil, errors.Join(decodeErr, file.Close())
			}
			for _, credential := range in.Private {
				if strings.Contains(request.Message, credential) {
					return nil, errors.Join(errors.New("Pi submission contains a private credential"), file.Close())
				}
			}
			lastInput = request.Message
		}
	}
	result := map[string]any{
		"gone":        gone,
		"submissions": count,
	}
	if in.InspectInput {
		result["input"] = lastInput
		if id := harness.FindRunID(lastInput); id != "" {
			result["run_id"] = id
		}
	}
	if in.InspectSession {
		id, readErr := os.ReadFile(filepath.Join(in.CWD, "session-id"))
		if readErr != nil || len(id) == 0 {
			return nil, errors.Join(readErr, errors.New("missing delegated session ID"), file.Close())
		}
		result["session_id"] = string(id)
	}
	if in.InspectCommands {
		aborts, readErr := os.ReadFile(filepath.Join(in.CWD, "aborted"))
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			return nil, errors.Join(readErr, file.Close())
		}
		result["aborts"] = strings.Count(string(aborts), "\n")
		result["launches"] = len(strings.Fields(string(data)))
	}
	if in.CheckNoSteering {
		result["has_steering"] = hasSteering
	}
	if err := errors.Join(lines.Err(), file.Close()); err != nil {
		return nil, err
	}
	if in.ExpectSubmissions != nil && count != *in.ExpectSubmissions {
		return nil, fmt.Errorf("Pi fixture received %d submissions, want %d", count, *in.ExpectSubmissions)
	}
	if in.InspectLaunchSettings {
		settings, readErr := readPiLaunchSettings(in.CWD)
		if readErr != nil {
			return nil, readErr
		}
		result["launch_settings"] = settings
	}
	if in.InspectArgv {
		argv, readErr := os.ReadFile(filepath.Join(in.CWD, "fork-argv"))
		if readErr != nil {
			return nil, readErr
		}
		result["argv"] = strings.Split(strings.TrimSuffix(string(argv), "\n"), "\n")
	}
	if in.InspectLaunch {
		facts, err := readPiLaunch(in.CWD, filepath.Join(h.dir, "native"))
		if err != nil {
			return nil, err
		}
		result["launch"] = facts
	}
	return result, nil
}

// readPiLaunch returns only the native invocation facts captured in the test-owned working directory.
func readPiLaunch(cwd, nativeDir string) (map[string]any, error) {
	raw, err := os.ReadFile(filepath.Join(cwd, "launch"))
	if err != nil {
		return nil, err
	}
	fields := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	const launchFieldCount = 6
	if len(fields) != launchFieldCount {
		return nil, errors.New("malformed Pi fixture launch facts")
	}
	facts := map[string]any{
		"mode":                fields[0],
		"session_id":          fields[1],
		"private_session_dir": fields[2] == nativeDir,
		"caller":              fields[3],
		"depth":               fields[4],
	}
	if subagent := fields[5]; subagent != "" {
		facts["subagent"] = subagent
	}
	return facts, nil
}

// readPiLaunchSettings observes saved role settings and cold-start version probing at the fixture boundary.
func readPiLaunchSettings(cwd string) (map[string]any, error) {
	model, modelErr := os.ReadFile(filepath.Join(cwd, "launch-model"))
	probes, probeErr := os.ReadFile(filepath.Join(cwd, "version-probes"))
	native, nativeErr := os.ReadFile(filepath.Join(cwd, "native-probes"))
	if errors.Is(nativeErr, os.ErrNotExist) {
		nativeErr = nil
	}
	if err := errors.Join(modelErr, probeErr, nativeErr); err != nil {
		return nil, err
	}
	return map[string]any{
		"model":          strings.TrimSuffix(string(model), "\n"),
		"native_probes":  strings.Count(string(native), "\n"),
		"version_probes": strings.Count(string(probes), "\n"),
	}, nil
}
