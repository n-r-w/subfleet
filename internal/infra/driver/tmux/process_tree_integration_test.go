//go:build integration

package tmux

import (
	"crypto/rand"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// startHeldProcess starts a pipe-blocked process in its own session/PGID and returns a channel closed on exit.
func startHeldProcess(t *testing.T, extraEnv []string, clearEnv bool) (*exec.Cmd, <-chan struct{}) {
	t.Helper()
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	//nolint:noctx // Test child lifetime must outlive t.Context() so explicit teardown controls termination.
	cmd := exec.Command("/bin/cat")
	cmd.Stdin = reader
	if clearEnv {
		cmd.Env = extraEnv
	} else {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	//nolint:exhaustruct_v5 // Only Setsid is needed to isolate the process into a new session and PGID.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	require.NoError(t, cmd.Start())
	require.NoError(t, reader.Close())

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Wait()
	}()
	t.Cleanup(func() {
		_ = writer.Close()
		_ = cmd.Process.Kill()
		<-done
	})
	return cmd, done
}

// TestReapDescendantsLiveAndStoppedDetachedProcesses verifies SCN.09 across detached PGIDs and stopped T processes.
func TestReapDescendantsLiveAndStoppedDetachedProcesses(t *testing.T) {
	t.Parallel()

	// Arrange a unique launch target, a live leader, a detached job-control stopped child carrying the launch marker,
	// and an unrelated host process without the marker.
	target := "sf-" + strings.ToLower(rand.Text())
	marker := launchMarkerEnv + "=" + target

	leader, leaderDone := startHeldProcess(t, []string{marker}, false)
	detachedStopped, detachedDone := startHeldProcess(t, []string{marker}, false)
	unrelated, unrelatedDone := startHeldProcess(t, nil, false)

	// Put the detached child into job-control stopped (T) state to verify SIGCONT + SIGTERM wakes and terminates it.
	require.NoError(t, syscall.Kill(detachedStopped.Process.Pid, syscall.SIGSTOP))

	term := &terminal{
		bin:             "",
		socket:          "",
		name:            target,
		path:            "",
		label:           "test",
		endpoint:        "",
		reservationOnly: false,
		owned: paneIdentity{
			match:  "",
			id:     "%1",
			pid:    leader.Process.Pid,
			server: 0,
		},
	}

	// Act by reaping descendants with a live pane leader.
	require.NoError(t, term.reapDescendants(t.Context(), leader.Process.Pid))

	// Assert both the live leader and the detached stopped descendant exited while the unrelated process stays alive.
	select {
	case <-leaderDone:
	case <-time.After(10 * time.Second):
		t.Fatal("live leader did not exit")
	}
	select {
	case <-detachedDone:
	case <-time.After(10 * time.Second):
		t.Fatal("detached stopped child did not exit")
	}
	require.NoError(t, syscall.Kill(unrelated.Process.Pid, 0))
	select {
	case <-unrelatedDone:
		t.Fatal("unrelated process unexpectedly exited")
	default:
	}
}

// TestReapDescendantsAfterLeaderExit verifies SCN.10 terminates detached marker-owned descendants when leader is gone.
func TestReapDescendantsAfterLeaderExit(t *testing.T) {
	t.Parallel()

	// Arrange a detached child carrying the launch marker with no live pane leader, plus an unrelated host process.
	target := "sf-" + strings.ToLower(rand.Text())
	marker := launchMarkerEnv + "=" + target

	detached, detachedDone := startHeldProcess(t, []string{marker}, false)
	unrelated, unrelatedDone := startHeldProcess(t, nil, false)

	term := &terminal{
		bin:             "",
		socket:          "",
		name:            target,
		path:            "",
		label:           "test",
		endpoint:        "",
		reservationOnly: false,
		owned: paneIdentity{
			match:  "",
			id:     "%1",
			pid:    999999,
			server: 0,
		},
	}

	// Act by reaping descendants with liveLeader == 0 (exited or missing pane leader).
	require.NoError(t, term.reapDescendants(t.Context(), 0))

	// Assert the surviving detached descendant exited (ESRCH) while the unrelated process stays alive.
	select {
	case <-detachedDone:
	case <-time.After(10 * time.Second):
		t.Fatal("detached child did not exit after leader exit")
	}
	require.ErrorIs(t, syscall.Kill(detached.Process.Pid, 0), syscall.ESRCH)
	require.NoError(t, syscall.Kill(unrelated.Process.Pid, 0))
	select {
	case <-unrelatedDone:
		t.Fatal("unrelated process unexpectedly exited")
	default:
	}
}
