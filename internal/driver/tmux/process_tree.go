package tmux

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
	// launchMarkerEnv tags every spawned terminal process tree with its unique launch target name.
	launchMarkerEnv = "SUBFLEET_TMUX_LAUNCH"
	// reapPollInterval spaces liveness checks while waiting for signaled descendants to exit.
	reapPollInterval = 10 * time.Millisecond
)

// processInfo holds same-UID process metadata and launch-marker ownership for teardown discovery.
type processInfo struct {
	pid     int
	ppid    int
	pgid    int
	matched bool
	zombie  bool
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
func selectOwnedTargets(procs []processInfo, liveLeader, selfPID, serverPID int) (pgids, pids []int) {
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

	excluded := buildExcludedPIDs(byPID, selfPID, serverPID, liveLeader)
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

// buildExcludedPIDs marks Subfleet itself, all of its ancestors, and the tmux server PID as off-limits.
func buildExcludedPIDs(byPID map[int]processInfo, selfPID, serverPID, liveLeader int) map[int]struct{} {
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
	if serverPID > 1 && serverPID != liveLeader {
		excluded[serverPID] = struct{}{}
	}
	return excluded
}

// collectOwnedPIDs combines live pane-leader ancestry and launch-marker matches with transitive PPID descendants.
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

// isSafeOwnedPGID verifies that signaling -pgid cannot reach Subfleet, the tmux server, or unrelated processes.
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

// reapDescendants discovers and terminates all session-owned descendants across detached PTYs and process groups.
func (t *terminal) reapDescendants(ctx context.Context, liveLeader int) error {
	var marker string
	if savedTarget.MatchString(t.name) {
		marker = launchMarkerEnv + "=" + t.name
	}
	if liveLeader <= 1 && marker == "" {
		return nil
	}
	selfPID := os.Getpid()
	procs, err := scanOwnedProcesses(ctx, marker)
	if err != nil {
		return err
	}
	pgids, pids := selectOwnedTargets(procs, liveLeader, selfPID, t.owned.server)
	if len(pgids) == 0 && len(pids) == 0 {
		return nil
	}
	// Wake job-control stopped descendants before SIGTERM so they can exit cleanly.
	_ = signalTargets(pgids, pids, syscall.SIGCONT)
	if termErr := signalTargets(pgids, pids, syscall.SIGTERM); termErr != nil {
		return termErr
	}
	if waitErr := awaitTargetsExit(ctx, groupGrace, pgids, pids); waitErr != nil &&
		!errors.Is(waitErr, context.DeadlineExceeded) {
		return waitErr
	}

	// Re-scan once to catch surviving or newly forked owned descendants before SIGKILL.
	procs, err = scanOwnedProcesses(ctx, marker)
	if err != nil {
		return err
	}
	pgids, pids = selectOwnedTargets(procs, liveLeader, selfPID, t.owned.server)
	if len(pgids) == 0 && len(pids) == 0 {
		return nil
	}
	if killErr := signalTargets(pgids, pids, syscall.SIGKILL); killErr != nil {
		return killErr
	}
	return t.awaitKilledTargets(ctx, marker, liveLeader, selfPID, pgids, pids)
}

// awaitKilledTargets waits until all SIGKILLed targets report ESRCH or no live owned descendants remain.
func (t *terminal) awaitKilledTargets(
	ctx context.Context,
	marker string,
	liveLeader, selfPID int,
	pgids, pids []int,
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
			remPGIDs, remPIDs := selectOwnedTargets(rescan, liveLeader, selfPID, t.owned.server)
			if len(remPGIDs) == 0 && len(remPIDs) == 0 {
				return nil
			}
		}
		if waitErr := pause(ctx, reapPollInterval); waitErr != nil {
			return fmt.Errorf("terminal descendants (pgids %v, pids %v) did not exit: %w", pgids, pids, waitErr)
		}
	}
}

// signalTargets sends sig to each owned process group and individual PID, ignoring vanished processes.
func signalTargets(pgids, pids []int, sig syscall.Signal) error {
	for _, g := range pgids {
		if err := syscall.Kill(-g, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("signal terminal process group %d with %s: %w", g, sig, err)
		}
	}
	for _, pid := range pids {
		if err := syscall.Kill(pid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("signal terminal process %d with %s: %w", pid, sig, err)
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
			return false, fmt.Errorf("inspect terminal process group %d: %w", g, err)
		}
		return false, nil
	}
	for _, pid := range pids {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("inspect terminal process %d: %w", pid, err)
		}
		return false, nil
	}
	return true, nil
}
