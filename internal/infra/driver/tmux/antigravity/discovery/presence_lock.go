// Package discovery identifies active Antigravity conversations from open presence locks.
package discovery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// Supported operating systems for inspecting open presence lock descriptors.
const (
	linux  = "linux"  // linux selects per-process descriptor inspection through procfs.
	darwin = "darwin" // darwin selects per-process descriptor inspection through lsof.
)

// nativeID limits conversation identities to native filename components.
var nativeID = regexp.MustCompile(`^[0-9a-f-]+$`)

// shellName identifies direct CLI wrappers whose child may hold the presence lock.
var shellName = regexp.MustCompile(`^-?(?:sh|bash|dash|zsh|ksh|fish|csh|tcsh)$`)

// DiscoverIdentity identifies the conversation from an open native presence file on the owned pane process.
func DiscoverIdentity(ctx context.Context, dataDir string, pid int) (string, error) {
	dir, err := filepath.EvalSymlinks(filepath.Join(dataDir, "presence"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("resolve Antigravity presence directory: %w", err)
	}
	paths, err := descriptorPaths(ctx, pid)
	if err != nil {
		return "", err
	}
	id, err := presenceID(dir, paths)
	if id != "" || err != nil {
		return id, err
	}
	children, err := wrapperChildren(ctx, pid)
	if err != nil {
		return "", err
	}
	for _, child := range children {
		more, inspectErr := descriptorPaths(ctx, child)
		if inspectErr != nil {
			return "", inspectErr
		}
		paths = append(paths, more...)
	}
	return presenceID(dir, paths)
}

// presenceID selects exactly one conversation from the held presence paths.
func presenceID(dir string, paths []string) (string, error) {
	const extension = ".lock"
	var found string
	for _, path := range paths {
		if filepath.Dir(path) != dir || filepath.Ext(path) != extension {
			continue
		}
		id := strings.TrimSuffix(filepath.Base(path), extension)
		if !nativeID.MatchString(id) {
			continue
		}
		if found != "" && id != found {
			return "", fmt.Errorf("pane process holds multiple Antigravity presence locks: %q and %q", found, id)
		}
		found = id
	}
	return found, nil
}

// descriptorPaths reads only the identified process's open file descriptors.
func descriptorPaths(ctx context.Context, pid int) ([]string, error) {
	switch runtime.GOOS {
	case linux:
		return procPaths(pid)
	case darwin:
		return lsofPaths(ctx, pid)
	default:
		return nil, fmt.Errorf("cannot discover Antigravity presence on %s", runtime.GOOS)
	}
}

// procPaths reads descriptor links, tolerating the process closing a descriptor during enumeration.
func procPaths(pid int) ([]string, error) {
	dir := procEntry(pid, "fd")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read pane file descriptors: %w", err)
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		path, linkErr := os.Readlink(filepath.Join(dir, entry.Name()))
		if errors.Is(linkErr, os.ErrNotExist) {
			continue
		}
		if linkErr != nil {
			return nil, fmt.Errorf("read pane file descriptor: %w", linkErr)
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// procEntry builds a path under a known process's procfs directory.
func procEntry(pid int, entry string) string {
	const proc = "/proc"
	return filepath.Join(proc, strconv.Itoa(pid), entry)
}

// lsofPaths decodes file names from the Darwin descriptor listing without splitting spaces in paths.
func lsofPaths(ctx context.Context, pid int) ([]string, error) {
	const lsof = "/usr/sbin/lsof"
	//nolint:gosec // The command is fixed and receives only the owned numeric pane or child PID.
	out, err := exec.CommandContext(ctx, lsof, "-p", strconv.Itoa(pid), "-Fn").CombinedOutput()
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 && len(out) == 0 {
			return nil, nil
		}
		return nil, fmt.Errorf("inspect pane file descriptors: %w: %s", err, out)
	}
	var paths []string
	numeric := false
	for line := range strings.SplitSeq(string(out), "\n") {
		const fieldLength = 2
		if len(line) < fieldLength {
			continue
		}
		switch line[0] {
		case 'p':
			numeric = false
		case 'f':
			_, numberErr := strconv.Atoi(line[1:])
			numeric = numberErr == nil
		case 'n':
			if numeric {
				paths = append(paths, line[1:])
			}
		}
	}
	return paths, nil
}

// wrapperChildren identifies direct children only if the owned pane process is a shell.
func wrapperChildren(ctx context.Context, pid int) ([]int, error) {
	name, err := paneExecutable(ctx, pid)
	if err != nil || !shellName.MatchString(filepath.Base(name)) {
		return nil, err
	}
	const pgrep = "/usr/bin/pgrep"
	//nolint:gosec // The executable is fixed and the parent selector is the exact owned PID.
	out, err := exec.CommandContext(ctx, pgrep, "-P", strconv.Itoa(pid)).CombinedOutput()
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 && len(out) == 0 {
			return nil, nil
		}
		return nil, fmt.Errorf("inspect pane wrapper children: %w: %s", err, out)
	}
	var children []int
	for field := range strings.FieldsSeq(string(out)) {
		if child, numberErr := strconv.Atoi(field); numberErr == nil && child > 1 {
			children = append(children, child)
		}
	}
	return children, nil
}

// paneExecutable identifies the owned process without reading a process listing for other users.
func paneExecutable(ctx context.Context, pid int) (string, error) {
	if runtime.GOOS == linux {
		path, err := os.Readlink(procEntry(pid, "exe"))
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return path, err
	}
	const ps = "/bin/ps"
	//nolint:gosec // The executable is fixed and the selector is the exact owned PID.
	out, err := exec.CommandContext(ctx, ps, "-p", strconv.Itoa(pid), "-o", "comm=").CombinedOutput()
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 && len(out) == 0 {
			return "", nil
		}
		return "", fmt.Errorf("identify pane executable: %w: %s", err, out)
	}
	return strings.TrimSpace(string(out)), nil
}
