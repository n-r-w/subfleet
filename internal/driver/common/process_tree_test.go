//go:build !integration

package common

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParseProcStat verifies Linux /proc/<pid>/stat parsing with spaces, nested parentheses, and zombie states.
func TestParseProcStat(t *testing.T) {
	t.Parallel()

	// Arrange normal, tricky comm-with-parens, zombie, and malformed stat strings.
	// Act and Assert PPID, PGID, and zombie state extraction.
	ppid, pgid, zombie, ok := parseProcStat("4242 (agy (worker) v1) S 1000 4242 4242 0 -1\n")
	require.True(t, ok)
	require.Equal(t, 1000, ppid)
	require.Equal(t, 4242, pgid)
	require.False(t, zombie)

	ppid, pgid, zombie, ok = parseProcStat("5001 (defunct) Z 1000 5001 5001\n")
	require.True(t, ok)
	require.Equal(t, 1000, ppid)
	require.Equal(t, 5001, pgid)
	require.True(t, zombie)

	_, _, _, ok = parseProcStat("malformed without parens")
	require.False(t, ok)
}

// TestEnvironHasExactEntry verifies exact NUL-delimited environment matching without prefix or substring collisions.
func TestEnvironHasExactEntry(t *testing.T) {
	t.Parallel()

	// Arrange a NUL-delimited environment block with exact and near-miss entries.
	const marker = "SUBFLEET_TMUX_LAUNCH=sf-aaaaaaaaaaaaaaaaaaaaaaaaaa"
	exact := []byte("HOME=/tmp\x00" + marker + "\x00PATH=/bin\x00")
	prefix := []byte("HOME=/tmp\x00" + marker + "extra\x00")
	differentKey := []byte("OTHER_" + marker + "\x00")

	// Act and Assert only exact entry matches return true.
	require.True(t, environHasExactEntry(exact, []byte(marker)))
	require.False(t, environHasExactEntry(prefix, []byte(marker)))
	require.False(t, environHasExactEntry(differentKey, []byte(marker)))
}

// TestParseDarwinPSOutput verifies macOS ps -eww parsing and exact whitespace-delimited launch marker matching.
func TestParseDarwinPSOutput(t *testing.T) {
	t.Parallel()

	// Arrange synthetic Darwin ps -ax -u uid -eww -o pid=,ppid=,pgid=,command= output.
	const marker = "SUBFLEET_TMUX_LAUNCH=sf-bbbbbbbbbbbbbbbbbbbbbbbbbb"
	output := "" +
		"  100     1   100 /usr/bin/tmux -L subfleet\n" +
		"  200   100   200 /bin/sh -c sleep 10 PATH=/bin " + marker + " USER=dev\n" +
		"  201   200   201 /bin/sleep 10 " + marker + "extra\n" +
		"  300     1   300 /bin/sleep 99 OTHER_" + marker + "\n"

	// Act by parsing the Darwin ps output.
	procs := parseDarwinPSOutput(output, marker)

	// Assert exact PID/PPID/PGID extraction and strict token matching.
	require.Equal(t, []processInfo{
		{pid: 100, ppid: 1, pgid: 100, matched: false, zombie: false},
		{pid: 200, ppid: 100, pgid: 200, matched: true, zombie: false},
		{pid: 201, ppid: 200, pgid: 201, matched: false, zombie: false},
		{pid: 300, ppid: 1, pgid: 300, matched: false, zombie: false},
	}, procs)
}

// TestSelectOwnedTargets verifies dual-signal ownership, ancestor/excluded-PID exclusion, and safe PGID selection.
func TestSelectOwnedTargets(t *testing.T) {
	t.Parallel()

	// Arrange a process snapshot containing:
	// - Subfleet daemon (PID 50, parent 10, PGID 50)
	// - Excluded server (PID 100, parent 1, PGID 100)
	// - Live leader (PID 200, parent 100, PGID 200)
	// - Env-scrubbed child of leader (PID 201, parent 200, PGID 201, matched=false)
	// - Detached reparented child carrying launch marker (PID 300, parent 1, PGID 300, matched=true)
	// - Grandchild of detached child without marker (PID 301, parent 300, PGID 300, matched=false)
	// - Owned process sharing PGID 50 with Subfleet (PID 302, parent 300, PGID 50, matched=true)
	// - Zombie owned process (PID 303, parent 300, PGID 303, matched=true, zombie=true)
	// - Unrelated host process (PID 900, parent 1, PGID 900, matched=false)
	procs := []processInfo{
		{pid: 10, ppid: 1, pgid: 10, matched: false, zombie: false},
		{pid: 50, ppid: 10, pgid: 50, matched: false, zombie: false},
		{pid: 100, ppid: 1, pgid: 100, matched: false, zombie: false},
		{pid: 200, ppid: 100, pgid: 200, matched: true, zombie: false},
		{pid: 201, ppid: 200, pgid: 201, matched: false, zombie: false},
		{pid: 300, ppid: 1, pgid: 300, matched: true, zombie: false},
		{pid: 301, ppid: 300, pgid: 300, matched: false, zombie: false},
		{pid: 302, ppid: 300, pgid: 50, matched: true, zombie: false},
		{pid: 303, ppid: 300, pgid: 303, matched: true, zombie: true},
		{pid: 900, ppid: 1, pgid: 900, matched: false, zombie: false},
	}

	// Act with a live leader and an excluded server PID.
	pgids, pids := selectOwnedTargets(procs, 200, 50, []int{100})

	// Assert owned PGIDs signal as groups, shared-PGID 302 signals individually, and excluded/zombies stay untouched.
	require.Equal(t, []int{200, 201, 300}, pgids)
	require.Equal(t, []int{302}, pids)

	// Act with an exited leader (liveLeader == 0) where 200 is gone and 201 was env-scrubbed.
	exitedProcs := []processInfo{
		{pid: 10, ppid: 1, pgid: 10, matched: false, zombie: false},
		{pid: 50, ppid: 10, pgid: 50, matched: false, zombie: false},
		{pid: 100, ppid: 1, pgid: 100, matched: false, zombie: false},
		{pid: 300, ppid: 1, pgid: 300, matched: true, zombie: false},
		{pid: 301, ppid: 300, pgid: 300, matched: false, zombie: false},
		{pid: 900, ppid: 1, pgid: 900, matched: false, zombie: false},
	}
	deadPGIDs, deadPIDs := selectOwnedTargets(exitedProcs, 0, 50, []int{100})

	// Assert detached marker-matched descendant and its child are discovered without touching server or unrelated process.
	require.Equal(t, []int{300}, deadPGIDs)
	require.Empty(t, deadPIDs)

	// Act with no excluded PIDs (stdio process case).
	stdioPGIDs, stdioPIDs := selectOwnedTargets(exitedProcs, 0, 50, nil)

	// Assert detached marker-matched descendant and its child are discovered with no excluded PIDs.
	require.Equal(t, []int{300}, stdioPGIDs)
	require.Empty(t, stdioPIDs)
}
