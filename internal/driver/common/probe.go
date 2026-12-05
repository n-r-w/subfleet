// Package common supplies process primitives shared by the backend adapters.
package common

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/mod/semver"

	"github.com/n-r-w/subfleet-go/internal/domain/catalog"
	"github.com/n-r-w/subfleet-go/internal/domain/config"
)

const (
	// versionArg requests only the installed executable version.
	versionArg = "--version"
	// probeTimeout bounds a CLI that does not return a version promptly.
	probeTimeout = 5 * time.Second
	// pipeCloseTimeout bounds waiting on inherited output pipes after exit.
	pipeCloseTimeout = time.Second
)

// Compatibility describes the driver's selected handler and version evidence.
type Compatibility struct {
	HandlerID string
	Minimum   string
	Verified  []string
	Prefixes  []string
}

// ProbeVersion checks the executable and selects a handler for its installed version.
func ProbeVersion(ctx context.Context, backend config.Backend, rules Compatibility) catalog.Availability {
	path, err := LookPath(backend.Bin, backend.Env)
	if err != nil {
		return catalog.Availability{
			Failure:   err,
			Version:   "",
			HandlerID: "",
			Warning:   "",
		}
	}
	return ProbeExecutable(ctx, path, "", backend.Env, rules)
}

// ProbeExecutable checks the exact resolved executable in its intended working directory.
func ProbeExecutable(
	ctx context.Context,
	path, cwd string,
	env map[string]string,
	rules Compatibility,
) catalog.Availability {
	output, err := runVersion(ctx, path, cwd, env)
	if err != nil {
		return catalog.Availability{
			Failure:   err,
			Version:   "",
			HandlerID: "",
			Warning:   "",
		}
	}
	result := rules.Select(output.versionText)
	if result.Failure != nil && result.Version == "" {
		result.Failure = fmt.Errorf(
			"identify CLI version from %q %s: %w\n%s%s",
			path,
			versionArg,
			result.Failure,
			output.stdout,
			output.stderr,
		)
	}
	return result
}

// Select interprets version output and reports whether a compatible handler is available.
func (c Compatibility) Select(output string) catalog.Availability {
	var result catalog.Availability
	var line string
	for raw := range strings.SplitSeq(output, "\n") {
		if line = strings.TrimSpace(raw); line != "" {
			break
		}
	}
	for _, prefix := range c.Prefixes {
		if len(line) > len(prefix) && strings.EqualFold(line[:len(prefix)], prefix) &&
			(line[len(prefix)] == ' ' || line[len(prefix)] == '\t') {
			line = strings.TrimSpace(line[len(prefix):])
			break
		}
	}
	version := strings.TrimPrefix(line, "v")
	canonical := "v" + version
	const releaseSeparators = 2
	core := version
	if i := strings.IndexAny(version, "-+"); i >= 0 {
		core = version[:i]
	}
	if !semver.IsValid(canonical) || strings.Count(core, ".") != releaseSeparators {
		result.Failure = errors.New("expected a semantic release version")
		return result
	}
	result.Version = version
	if c.Minimum != "" && semver.Compare(canonical, "v"+c.Minimum) < 0 {
		result.Failure = fmt.Errorf("CLI version %s is below the minimum supported version %s", version, c.Minimum)
		return result
	}
	result.HandlerID = c.HandlerID
	if !slices.Contains(c.Verified, version) {
		const warning = "Installed CLI version %s is unverified; using handler %s on a best-effort basis."
		result.Warning = fmt.Sprintf(warning, version, c.HandlerID)
	}
	return result
}

// ValidateBinding checks persisted version evidence without invoking the executable.
func (c Compatibility) ValidateBinding(handler, version string) error {
	selected := c.Select(version)
	if selected.Failure != nil {
		return fmt.Errorf("invalid saved CLI version %q: %w", version, selected.Failure)
	}
	if selected.HandlerID != handler {
		return fmt.Errorf("unsupported saved handler %q for CLI version %q", handler, version)
	}
	return nil
}

// LookPath resolves an explicit path or a command using the backend's effective PATH.
func LookPath(bin string, env map[string]string) (string, error) {
	path, overridden := env["PATH"]
	if !overridden || strings.ContainsRune(bin, '/') {
		resolved, err := exec.LookPath(bin)
		if err != nil {
			return "", fmt.Errorf("find executable %q: %w", bin, err)
		}
		return resolved, nil
	}
	var denied error
	for _, dir := range filepath.SplitList(path) {
		candidate, err := filepath.Abs(filepath.Join(dir, bin))
		if err != nil {
			return "", fmt.Errorf("resolve executable %q: %w", bin, err)
		}
		if _, err = exec.LookPath(candidate); err == nil {
			return candidate, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			denied = err
		}
	}
	if denied == nil {
		denied = exec.ErrNotFound
	}
	return "", fmt.Errorf("find executable %q on configured PATH: %w", bin, denied)
}

// commandOutput keeps stderr diagnostics separate from the version string on stdout.
type commandOutput struct {
	stdout      string
	stderr      string
	versionText string
}

// runVersion runs the version command without launch arguments or interactive input.
func runVersion(ctx context.Context, path, cwd string, env map[string]string) (commandOutput, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, versionArg)
	cmd.Dir = cwd
	cmd.Env = cmd.Environ()
	for key, value := range env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	//nolint:exhaustruct_v5 // The process inherits all OS attributes except its process group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = pipeCloseTimeout
	var stdout versionPrefix
	stderr, err := NewDiagnosticTail()
	if err != nil {
		return commandOutput{}, fmt.Errorf("prepare version probe stderr: %w", err)
	}
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	if runErr := cmd.Run(); runErr != nil {
		return commandOutput{}, fmt.Errorf(
			"version probe %q %s: %w\n%s%s",
			path,
			versionArg,
			errors.Join(runErr, ctx.Err()),
			stdout.diagnosticText(),
			StderrText(stderr),
		)
	}
	return commandOutput{
		stdout:      stdout.diagnosticText(),
		stderr:      StderrText(stderr),
		versionText: stdout.versionText(),
	}, nil
}
