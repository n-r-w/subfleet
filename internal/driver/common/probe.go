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

// Route binds a lower semantic version boundary to its handler identifier and operations.
type Route[T any] struct {
	Since      string
	HandlerID  string
	Verified   []string
	Operations T
}

// Compatibility is an immutable semantic-version routing table for one backend CLI.
type Compatibility[T any] struct {
	minimum  string
	prefixes []string
	routes   []Route[T]
}

// NewCompatibility validates and normalizes a version-routing table.
func NewCompatibility[T any](minimum string, prefixes []string, routes []Route[T]) (Compatibility[T], error) {
	if minimum != "" {
		if _, ok := parseStrictSemVer(minimum); !ok {
			return Compatibility[T]{}, fmt.Errorf("invalid minimum CLI version %q", minimum)
		}
	}
	normalized := make([]Route[T], 0, len(routes))
	handlers := make(map[string]struct{}, len(routes))
	for _, route := range routes {
		if _, ok := parseStrictSemVer(route.Since); !ok {
			return Compatibility[T]{}, fmt.Errorf("invalid route boundary version %q", route.Since)
		}
		if strings.TrimSpace(route.HandlerID) == "" {
			return Compatibility[T]{}, errors.New("route handler ID must not be empty")
		}
		if _, exists := handlers[route.HandlerID]; exists {
			return Compatibility[T]{}, fmt.Errorf("duplicate route handler ID %q", route.HandlerID)
		}
		handlers[route.HandlerID] = struct{}{}
		normalized = append(normalized, Route[T]{
			Since:      route.Since,
			HandlerID:  route.HandlerID,
			Verified:   slices.Clone(route.Verified),
			Operations: route.Operations,
		})
	}
	slices.SortFunc(normalized, func(a, b Route[T]) int {
		return semver.Compare("v"+a.Since, "v"+b.Since)
	})
	for i := 1; i < len(normalized); i++ {
		if semver.Compare("v"+normalized[i-1].Since, "v"+normalized[i].Since) == 0 {
			return Compatibility[T]{}, fmt.Errorf("duplicate route boundary version %q", normalized[i].Since)
		}
	}
	return Compatibility[T]{
		minimum:  minimum,
		prefixes: slices.Clone(prefixes),
		routes:   normalized,
	}, nil
}

// MustNewCompatibility constructs a static compatibility table or panics during assembly.
func MustNewCompatibility[T any](minimum string, prefixes []string, routes []Route[T]) Compatibility[T] {
	table, err := NewCompatibility(minimum, prefixes, routes)
	if err != nil {
		panic(err)
	}
	return table
}

// ProbeVersion checks the executable and selects a handler for its installed version.
func ProbeVersion[T any](ctx context.Context, backend config.Backend, rules Compatibility[T]) catalog.Availability {
	if len(rules.routes) == 0 {
		return catalog.Availability{
			Failure:   errors.New("no CLI compatibility routes configured"),
			Version:   "",
			HandlerID: "",
			Warning:   "",
		}
	}
	path, err := LookPath(backend.Bin, backend.Env)
	if err != nil {
		return catalog.Availability{
			Failure:   err,
			Version:   "",
			HandlerID: "",
			Warning:   "",
		}
	}
	availability, _ := ProbeExecutable(ctx, path, "", backend.Env, rules)
	return availability
}

// ProbeExecutable checks the exact resolved executable in its intended working directory.
func ProbeExecutable[T any](
	ctx context.Context,
	path, cwd string,
	env map[string]string,
	rules Compatibility[T],
) (availability catalog.Availability, ops T) {
	var zero T
	if len(rules.routes) == 0 {
		return catalog.Availability{
			Failure:   errors.New("no CLI compatibility routes configured"),
			Version:   "",
			HandlerID: "",
			Warning:   "",
		}, zero
	}
	output, err := runVersion(ctx, path, cwd, env)
	if err != nil {
		return catalog.Availability{
			Failure:   err,
			Version:   "",
			HandlerID: "",
			Warning:   "",
		}, zero
	}
	result, selected := rules.Select(output.versionText)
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
	return result, selected
}

// Select interprets version output and returns availability together with the selected operation set.
func (c Compatibility[T]) Select(output string) (availability catalog.Availability, ops T) {
	var result catalog.Availability
	var zero T
	if len(c.routes) == 0 {
		result.Failure = errors.New("no CLI compatibility routes configured")
		return result, zero
	}
	var line string
	for raw := range strings.SplitSeq(output, "\n") {
		if line = strings.TrimSpace(raw); line != "" {
			break
		}
	}
	for _, prefix := range c.prefixes {
		if len(line) > len(prefix) && strings.EqualFold(line[:len(prefix)], prefix) &&
			(line[len(prefix)] == ' ' || line[len(prefix)] == '\t') {
			line = strings.TrimSpace(line[len(prefix):])
			break
		}
	}
	version := strings.TrimPrefix(line, "v")
	canonical, ok := parseStrictSemVer(version)
	if !ok {
		result.Failure = errors.New("expected a semantic release version")
		return result, zero
	}
	result.Version = version
	if c.minimum != "" && semver.Compare(canonical, "v"+c.minimum) < 0 {
		result.Failure = fmt.Errorf("CLI version %s is below the minimum supported version %s", version, c.minimum)
		return result, zero
	}
	selected := c.routes[0]
	for _, route := range c.routes[1:] {
		if semver.Compare(canonical, "v"+route.Since) < 0 {
			break
		}
		selected = route
	}
	result.HandlerID = selected.HandlerID
	if !slices.Contains(selected.Verified, version) {
		const warning = "Installed CLI version %s is unverified; using handler %s on a best-effort basis."
		result.Warning = fmt.Sprintf(warning, version, selected.HandlerID)
	}
	return result, selected.Operations
}

// ResolveBinding validates persisted version evidence and returns the operations for the saved handler.
func (c Compatibility[T]) ResolveBinding(handler, version string) (T, error) {
	var zero T
	if len(c.routes) == 0 {
		return zero, errors.New("no CLI compatibility routes configured")
	}
	canonical, ok := parseStrictSemVer(version)
	if !ok {
		return zero, fmt.Errorf("invalid saved CLI version %q: expected a semantic release version", version)
	}
	if c.minimum != "" && semver.Compare(canonical, "v"+c.minimum) < 0 {
		return zero, fmt.Errorf(
			"invalid saved CLI version %q: CLI version %s is below the minimum supported version %s",
			version,
			version,
			c.minimum,
		)
	}
	if handler != "" {
		for _, route := range c.routes {
			if route.HandlerID == handler {
				return route.Operations, nil
			}
		}
	}
	return zero, fmt.Errorf("unsupported saved handler %q for CLI version %q", handler, version)
}

// Default returns the operation set for the newest route boundary, if any route is registered.
func (c Compatibility[T]) Default() (T, bool) {
	var zero T
	if len(c.routes) == 0 {
		return zero, false
	}
	return c.routes[len(c.routes)-1].Operations, true
}

// parseStrictSemVer validates a major.minor.patch semantic version without a leading v prefix.
func parseStrictSemVer(version string) (string, bool) {
	if version == "" || strings.HasPrefix(version, "v") {
		return "", false
	}
	canonical := "v" + version
	const releaseSeparators = 2
	core := version
	if i := strings.IndexAny(version, "-+"); i >= 0 {
		core = version[:i]
	}
	if !semver.IsValid(canonical) || strings.Count(core, ".") != releaseSeparators {
		return "", false
	}
	return canonical, true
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
