package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	// reapPollInterval spaces liveness checks while waiting for signaled descendants to exit.
	reapPollInterval = 10 * time.Millisecond
	// defaultReapGrace bounds the SIGTERM grace wait when callers do not specify one.
	defaultReapGrace = 250 * time.Millisecond
	// killFallbackTimeout bounds the SIGKILL sweep when the caller context expires during SIGTERM grace.
	killFallbackTimeout = 2 * time.Second
)

// ReapOptions configures launch-marker process-tree discovery and termination.
type ReapOptions struct {
	// EnvName is the environment variable name carrying the launch marker.
	EnvName string
	// EnvValue is the exact marker value identifying processes from this launch.
	EnvValue string
	// LiveLeader is the optional leader PID whose descendants are included as owned.
	LiveLeader int
	// ExcludedPIDs lists additional PIDs that must not be signaled.
	ExcludedPIDs []int
	// Grace bounds the SIGTERM wait before escalating surviving targets to SIGKILL.
	Grace time.Duration
}

// processInfo holds same-UID process metadata and launch-marker ownership for teardown discovery.
type processInfo struct {
	// pid is the process identifier.
	pid int
	// ppid is the parent process identifier.
	ppid int
	// pgid is the process group identifier.
	pgid int
	// matched reports whether the process environment carried the exact launch marker.
	matched bool
	// zombie reports whether the process is defunct and awaiting reaping.
	zombie bool
}

// ReapLaunchDescendants discovers and terminates owned descendants across detached PTYs and process groups.
func ReapLaunchDescendants(ctx context.Context, opts ReapOptions) error {
	var marker string
	if opts.EnvName != "" && opts.EnvValue != "" {
		marker = opts.EnvName + "=" + opts.EnvValue
	}
	if opts.LiveLeader <= 1 && marker == "" {
		return nil
	}
	grace := opts.Grace
	if grace <= 0 {
		grace = defaultReapGrace
	}
	selfPID := os.Getpid()
	procs, err := scanOwnedProcesses(ctx, marker)
	if err != nil {
		return err
	}
	pgids, pids := selectOwnedTargets(procs, opts.LiveLeader, selfPID, opts.ExcludedPIDs)
	if len(pgids) == 0 && len(pids) == 0 {
		return nil
	}
	// Wake job-control stopped descendants before SIGTERM so they can exit cleanly.
	_ = signalTargets(pgids, pids, syscall.SIGCONT)
	if termErr := signalTargets(pgids, pids, syscall.SIGTERM); termErr != nil {
		return termErr
	}
	if waitErr := awaitTargetsExit(ctx, grace, pgids, pids); waitErr != nil &&
		!errors.Is(waitErr, context.DeadlineExceeded) &&
		!errors.Is(waitErr, context.Canceled) {
		return waitErr
	}

	// Ensure SIGKILL always runs on surviving owned targets even if ctx expired during the SIGTERM grace wait.
	return killSurvivingTargets(ctx, marker, opts, selfPID)
}

// killSurvivingTargets re-scans and SIGKILLs any owned targets that survived SIGTERM.
func killSurvivingTargets(ctx context.Context, marker string, opts ReapOptions, selfPID int) error {
	killCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), killFallbackTimeout)
	defer cancel()

	// Re-scan once to catch surviving or newly forked owned descendants before SIGKILL.
	procs, err := scanOwnedProcesses(killCtx, marker)
	if err != nil {
		return err
	}
	pgids, pids := selectOwnedTargets(procs, opts.LiveLeader, selfPID, opts.ExcludedPIDs)
	if len(pgids) == 0 && len(pids) == 0 {
		return nil
	}
	if killErr := signalTargets(pgids, pids, syscall.SIGKILL); killErr != nil {
		return killErr
	}
	return awaitKilledTargets(killCtx, marker, opts.LiveLeader, selfPID, opts.ExcludedPIDs, pgids, pids)
}

// parseProcStat extracts PPID, PGID, and zombie state from one Linux /proc/<pid>/stat line.
func parseProcStat(raw string) (ppid, pgid int, zombie, ok bool) {
	endComm := strings.LastIndexByte(raw, ')')
	if endComm < 0 || endComm+2 >= len(raw) {
		return 0, 0, false, false
	}
	fields := strings.Fields(raw[endComm+2:])
	const minFields = 3
	if len(fields) < minFields {
		return 0, 0, false, false
	}
	parsedPPID, ppidErr := strconv.Atoi(fields[1])
	parsedPGID, pgidErr := strconv.Atoi(fields[2])
	if ppidErr != nil || pgidErr != nil {
		return 0, 0, false, false
	}
	return parsedPPID, parsedPGID, fields[0] == "Z", true
}

// environHasExactEntry reports whether a NUL-delimited Linux /proc/<pid>/environ block contains target verbatim.
func environHasExactEntry(environ, target []byte) bool {
	if len(target) == 0 {
		return false
	}
	for entry := range bytes.SplitSeq(environ, []byte{0}) {
		if bytes.Equal(entry, target) {
			return true
		}
	}
	return false
}

// selectOwnedTargets computes safe owned process groups and remaining individual PIDs to signal.
func selectOwnedTargets(procs []processInfo, liveLeader, selfPID int, excludedPIDs []int) (pgids, pids []int) {
	byPID := make(map[int]processInfo, len(procs))
	children := make(map[int][]int, len(procs))
	pgidMembers := make(map[int][]processInfo, len(procs))
	for _, p := range procs {
		byPID[p.pid] = p
		children[p.ppid] = append(children[p.ppid], p.pid)
		if p.pgid > 1 {
			pgidMembers[p.pgid] = append(pgidMembers[p.pgid], p)
		}
	}

	excluded := buildExcludedPIDs(byPID, selfPID, excludedPIDs, liveLeader)
	excludedPGIDs := make(map[int]struct{}, len(excluded))
	for pid := range excluded {
		excludedPGIDs[pid] = struct{}{}
		if info, exists := byPID[pid]; exists && info.pgid > 1 {
			excludedPGIDs[info.pgid] = struct{}{}
		}
	}

	owned := collectOwnedPIDs(procs, children, excluded, liveLeader)
	if len(owned) == 0 {
		return nil, nil
	}
	return partitionOwnedTargets(owned, byPID, excluded, excludedPGIDs, pgidMembers)
}

// partitionOwnedTargets splits live owned processes into safe process groups and remaining individual PIDs.
func partitionOwnedTargets(
	owned map[int]struct{},
	byPID map[int]processInfo,
	excluded map[int]struct{},
	excludedPGIDs map[int]struct{},
	pgidMembers map[int][]processInfo,
) (pgids, pids []int) {
	safePGIDSet := make(map[int]struct{})
	for pid := range owned {
		info, exists := byPID[pid]
		if !exists || info.zombie {
			continue
		}
		if isSafeOwnedPGID(info.pgid, owned, excluded, excludedPGIDs, pgidMembers[info.pgid]) {
			safePGIDSet[info.pgid] = struct{}{}
		}
	}
	pgids = make([]int, 0, len(safePGIDSet))
	for g := range safePGIDSet {
		pgids = append(pgids, g)
	}
	slices.Sort(pgids)

	for pid := range owned {
		info, exists := byPID[pid]
		if !exists || info.zombie {
			continue
		}
		if _, covered := safePGIDSet[info.pgid]; !covered {
			pids = append(pids, pid)
		}
	}
	slices.Sort(pids)
	return pgids, pids
}

// buildExcludedPIDs marks Subfleet itself, all of its ancestors, and caller-excluded PIDs as off-limits.
func buildExcludedPIDs(byPID map[int]processInfo, selfPID int, excludedPIDs []int, liveLeader int) map[int]struct{} {
	excluded := make(map[int]struct{})
	for cur := selfPID; cur > 1; {
		if _, seen := excluded[cur]; seen {
			break
		}
		excluded[cur] = struct{}{}
		info, ok := byPID[cur]
		if !ok {
			break
		}
		cur = info.ppid
	}
	for _, pid := range excludedPIDs {
		if pid > 1 && pid != liveLeader {
			excluded[pid] = struct{}{}
		}
	}
	return excluded
}

// collectOwnedPIDs combines live leader ancestry and launch-marker matches with transitive PPID descendants.
func collectOwnedPIDs(
	procs []processInfo,
	children map[int][]int,
	excluded map[int]struct{},
	liveLeader int,
) map[int]struct{} {
	owned := make(map[int]struct{})
	var queue []int
	enqueue := func(pid int) {
		if pid <= 1 {
			return
		}
		if _, skip := excluded[pid]; skip {
			return
		}
		if _, seen := owned[pid]; seen {
			return
		}
		owned[pid] = struct{}{}
		queue = append(queue, pid)
	}

	if liveLeader > 1 {
		enqueue(liveLeader)
	}
	for _, p := range procs {
		if p.matched {
			enqueue(p.pid)
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, child := range children[cur] {
			enqueue(child)
		}
	}
	return owned
}

// isSafeOwnedPGID verifies that signaling -pgid cannot reach Subfleet, excluded PIDs, or unrelated processes.
func isSafeOwnedPGID(
	pgid int,
	owned map[int]struct{},
	excluded map[int]struct{},
	excludedPGIDs map[int]struct{},
	members []processInfo,
) bool {
	if pgid <= 1 {
		return false
	}
	if _, skip := excluded[pgid]; skip {
		return false
	}
	if _, skip := excludedPGIDs[pgid]; skip {
		return false
	}
	allLiveOwned := true
	hasLiveOwned := false
	for _, m := range members {
		if _, skip := excluded[m.pid]; skip {
			return false
		}
		if m.zombie {
			continue
		}
		if _, isOwned := owned[m.pid]; isOwned {
			hasLiveOwned = true
		} else {
			allLiveOwned = false
		}
	}
	if !hasLiveOwned {
		return false
	}
	_, leaderOwned := owned[pgid]
	return leaderOwned || allLiveOwned
}

// awaitKilledTargets waits until all SIGKILLed targets report ESRCH or no live owned descendants remain.
func awaitKilledTargets(
	ctx context.Context,
	marker string,
	liveLeader, selfPID int,
	excludedPIDs, pgids, pids []int,
) error {
	for {
		dead, checkErr := allTargetsDead(pgids, pids)
		if checkErr != nil {
			return checkErr
		}
		if dead {
			return nil
		}
		// Zombies report alive to kill(pid, 0) until reaped; re-scan to avoid waiting on defunct entries.
		if rescan, scanErr := scanOwnedProcesses(ctx, marker); scanErr == nil {
			remPGIDs, remPIDs := selectOwnedTargets(rescan, liveLeader, selfPID, excludedPIDs)
			if len(remPGIDs) == 0 && len(remPIDs) == 0 {
				return nil
			}
		}
		if waitErr := pause(ctx, reapPollInterval); waitErr != nil {
			return fmt.Errorf("process descendants (pgids %v, pids %v) did not exit: %w", pgids, pids, waitErr)
		}
	}
}

// signalTargets sends sig to each owned process group and individual PID, ignoring vanished processes.
func signalTargets(pgids, pids []int, sig syscall.Signal) error {
	for _, g := range pgids {
		if err := syscall.Kill(-g, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("signal process group %d with %s: %w", g, sig, err)
		}
	}
	for _, pid := range pids {
		if err := syscall.Kill(pid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("signal process %d with %s: %w", pid, sig, err)
		}
	}
	return nil
}

// awaitTargetsExit waits up to grace for all signaled process groups and PIDs to report ESRCH.
func awaitTargetsExit(ctx context.Context, grace time.Duration, pgids, pids []int) error {
	limit, cancel := context.WithTimeout(ctx, grace)
	defer cancel()
	for {
		dead, err := allTargetsDead(pgids, pids)
		if err != nil || dead {
			return err
		}
		if waitErr := pause(limit, reapPollInterval); waitErr != nil {
			return waitErr
		}
	}
}

// allTargetsDead reports true only when every signaled process group and PID returns ESRCH.
func allTargetsDead(pgids, pids []int) (bool, error) {
	for _, g := range pgids {
		err := syscall.Kill(-g, 0)
		if errors.Is(err, syscall.ESRCH) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("inspect process group %d: %w", g, err)
		}
		return false, nil
	}
	for _, pid := range pids {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("inspect process %d: %w", pid, err)
		}
		return false, nil
	}
	return true, nil
}

// pause waits for the next poll or for context cancellation.
func pause(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
