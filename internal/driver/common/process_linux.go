//go:build linux

package common

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// scanOwnedProcesses inspects same-UID /proc entries for process ancestry and exact launch-marker matches.
func scanOwnedProcesses(ctx context.Context, marker string) ([]processInfo, error) {
	const procDir = "/proc"
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", procDir, err)
	}
	uid := os.Getuid()
	var markerBytes []byte
	if marker != "" {
		markerBytes = []byte(marker)
	}
	procs := make([]processInfo, 0, len(entries))
	for _, entry := range entries {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if !entry.IsDir() {
			continue
		}
		pid, parseErr := strconv.Atoi(entry.Name())
		if parseErr != nil || pid <= 1 {
			continue
		}
		if info, ok := readProcEntry(filepath.Join(procDir, entry.Name()), pid, uid, markerBytes); ok {
			procs = append(procs, info)
		}
	}
	return procs, nil
}

// readProcEntry reads metadata and optional launch-marker match for one same-UID /proc/<pid> directory.
func readProcEntry(dir string, pid, uid int, markerBytes []byte) (processInfo, bool) {
	info, statErr := os.Stat(dir)
	if statErr != nil {
		return processInfo{}, false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != uid {
		return processInfo{}, false
	}
	//nolint:gosec // dir is constructed from /proc and a validated numeric PID directory entry.
	statBytes, readErr := os.ReadFile(filepath.Join(dir, "stat"))
	if readErr != nil {
		return processInfo{}, false
	}
	ppid, pgid, zombie, parsed := parseProcStat(string(statBytes))
	if !parsed {
		return processInfo{}, false
	}
	var matched bool
	if len(markerBytes) != 0 && !zombie {
		//nolint:gosec // dir is constructed from /proc and a validated numeric PID directory entry.
		envBytes, envErr := os.ReadFile(filepath.Join(dir, "environ"))
		if envErr == nil {
			matched = environHasExactEntry(envBytes, markerBytes)
		} else if !isTransientProcErr(envErr) {
			return processInfo{}, false
		}
	}
	return processInfo{
		pid:     pid,
		ppid:    ppid,
		pgid:    pgid,
		matched: matched,
		zombie:  zombie,
	}, true
}

// isTransientProcErr identifies expected procfs races when a process vanishes or denies environment access.
func isTransientProcErr(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) || errors.Is(err, os.ErrPermission)
}
