//go:build integration

package tests

import (
	"bufio"
	"context"
	_ "embed" // Embed the RPC fixture without consulting an installed Pi binary.
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// piFixture is a test-owned Pi RPC peer, not a native CLI or model.
//
//go:embed fixtures/pi.sh
var piFixture []byte

// piGate is the path, relative to a fixture working directory, that controls settlement.
const piGate = "gate"

// preparePi writes the test-owned RPC executable used by the configured backend.
func preparePi(_ context.Context, h *harness, _ struct{}) (any, error) {
	return nil, os.WriteFile(filepath.Join(h.dir, "pi-fixture"), piFixture, 0o700)
}

// makePiGate creates an independent fixture working directory and keeps its FIFO open.
func makePiGate(_ context.Context, h *harness, in struct {
	BeforeAck string `json:"before_ack"`
},
) (any, error) {
	cwd := h.t.TempDir()
	if in.BeforeAck != "" {
		if err := os.WriteFile(filepath.Join(cwd, "before-ack"), []byte(in.BeforeAck+"\n"), 0o600); err != nil {
			return nil, err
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

// releasePi sends the requested command to a fixture waiting on its private FIFO.
func releasePi(_ context.Context, _ *harness, in struct {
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

// observePi reports process release and how many prompts reached the fixture.
func observePi(_ context.Context, h *harness, in struct {
	CWD                   string `json:"cwd"`
	AwaitRelease          bool   `json:"await_release"`
	ExpectNoLaunch        bool   `json:"expect_no_launch"`
	CheckNoSteering       bool   `json:"check_no_steering"`
	InspectLaunch         bool   `json:"inspect_launch"`
	RequireInputEOF       bool   `json:"require_input_eof"`
	InspectCommands       bool   `json:"inspect_commands"`
	InspectLaunchSettings bool   `json:"inspect_launch_settings"`
	InspectArgv           bool   `json:"inspect_argv"`
	ExpectSubmissions     *int   `json:"expect_submissions"`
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
	gone, err := allFixtureProcessesGone(string(data))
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
	count := 0
	hasSteering := false
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		count++
		hasSteering = hasSteering || strings.Contains(lines.Text(), `"streamingBehavior":`)
	}
	result := map[string]any{
		"gone":        gone,
		"submissions": json.Number(strconv.Itoa(count)),
	}
	if in.InspectCommands {
		aborts, readErr := os.ReadFile(filepath.Join(in.CWD, "aborted"))
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			return nil, errors.Join(readErr, file.Close())
		}
		result["aborts"] = json.Number(strconv.Itoa(strings.Count(string(aborts), "\n")))
		result["launches"] = json.Number(strconv.Itoa(len(strings.Fields(string(data)))))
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
	if len(fields) != 5 {
		return nil, errors.New("malformed Pi fixture launch facts")
	}
	return map[string]any{
		"mode":                fields[0],
		"session_id":          fields[1],
		"private_session_dir": fields[2] == nativeDir,
		"caller":              fields[3],
		"depth":               fields[4],
	}, nil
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
		"native_probes":  json.Number(strconv.Itoa(strings.Count(string(native), "\n"))),
		"version_probes": json.Number(strconv.Itoa(strings.Count(string(probes), "\n"))),
	}, nil
}

// allFixtureProcessesGone checks every launch recorded in the working directory.
func allFixtureProcessesGone(record string) (bool, error) {
	pids := strings.Fields(record)
	if len(pids) == 0 {
		return false, errors.New("no fixture PID recorded")
	}
	gone := true
	for _, value := range pids {
		pid, err := strconv.Atoi(value)
		if err != nil {
			return false, err
		}
		if pid <= 0 {
			return false, errors.New("fixture PID is not positive")
		}
		switch probe := syscall.Kill(pid, 0); {
		case probe == nil:
			gone = false
		case !errors.Is(probe, syscall.ESRCH):
			return false, probe
		}
	}
	return gone, nil
}
