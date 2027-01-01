//go:build !integration

package terminal

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestTerminalReplayAndExit covers bounded replay, tail drain, and readable exited tabs.
func TestTerminalReplayAndExit(t *testing.T) {
	t.Parallel()
	// Arrange a verified scope, a running tab, and an attached subscriber.
	svc, dirs, _, runner, ctrl := newTerminalTestService(t)
	target := web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "task",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}
	expectTerminalDirectory(dirs, target.TaskID, "/cwd", 1)
	proc, p := newTerminalPTY(ctrl)
	expectTerminalStart(runner, "/cwd", proc)
	tab, err := svc.CreateTerminal(t.Context(), defaultTerminalRequest(target))
	require.NoError(t, err)
	first, err := svc.AttachTerminal(t.Context(), tab.ID, mo.None[web.TerminalSize]())
	require.NoError(t, err)
	require.Empty(t, first.Replay())

	// Act by writing a prefix and replay-sized payload while draining the live subscriber.
	prefix := []byte("old prefix")
	tail := bytes.Repeat([]byte("x"), replayBytes)
	payload := append(bytes.Clone(prefix), tail...)
	var live []byte
	for pos := 0; pos < len(payload); pos += terminalChunk {
		_, err = p.output.Write(payload[pos:min(pos+terminalChunk, len(payload))])
		require.NoError(t, err)
		live = append(live, terminalReceive(t, first.Events()).Output...)
	}

	// Assert the live stream retained order, and reconnect starts at the bounded replay cutoff.
	require.Equal(t, payload, live)
	second, err := svc.AttachTerminal(t.Context(), tab.ID, mo.None[web.TerminalSize]())
	require.NoError(t, err)
	require.Equal(t, tail, second.Replay())
	terminalReceive(t, first.Done())
	_, open := <-first.Events()
	require.False(t, open)

	// Act by letting the leader exit before emitting its last PTY bytes.
	p.finish(7)
	_, err = p.output.Write([]byte("last output"))
	require.NoError(t, err)
	require.NoError(t, p.output.Close())

	// Assert final live output precedes the exit code and remains in replay after exit.
	event := terminalReceive(t, second.Events())
	require.Equal(t, "last output", string(event.Output))
	require.True(t, event.ExitCode.IsNone())
	require.Equal(t, mo.Some(7), terminalReceive(t, second.Events()).ExitCode)
	third, err := svc.AttachTerminal(t.Context(), tab.ID, mo.Some(web.TerminalSize{
		Cols: 140,
		Rows: 40,
	}))
	require.NoError(t, err)
	require.True(t, bytes.HasSuffix(third.Replay(), []byte("last output")))
	select {
	case event := <-third.Events():
		require.Empty(t, event.Output)
		require.Equal(t, mo.Some(7), event.ExitCode)
	default:
		t.Fatal("reattached terminal did not queue its exit")
	}
	select {
	case event := <-third.Events():
		t.Fatalf("unexpected second event after exit: %+v", event)
	default:
	}
	require.ErrorIs(t, third.Write(t.Context(), []byte("x")), web.ErrTerminalExited)
}

// TestTerminalAttachmentReplacement verifies stale handles cannot detach, resize, or keep a write blocked.
func TestTerminalAttachmentReplacement(t *testing.T) {
	t.Parallel()
	// Arrange a terminal whose input can be blocked while a browser is attached.
	svc, dirs, _, runner, ctrl := newTerminalTestService(t)
	expectTerminalDirectory(dirs, "task", "/cwd", 1)
	inputGate := make(chan struct{})
	proc, _ := newTerminalPTY(ctrl)
	inputStarted := make(chan struct{})
	proc.EXPECT().Write(gomock.Any(), []byte("old input")).DoAndReturn(
		func(ctx context.Context, data []byte) (int, error) {
			close(inputStarted)
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-inputGate:
				return len(data), nil
			}
		},
	)
	proc.EXPECT().Resize(uint16(500), uint16(2)).Return(nil)
	proc.EXPECT().Resize(uint16(101), uint16(30)).Return(nil)
	proc.EXPECT().Write(gomock.Any(), []byte("new input")).Return(len("new input"), nil)
	expectTerminalStart(runner, "/cwd", proc)
	tab, err := svc.CreateTerminal(t.Context(), defaultTerminalRequest(web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "task",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}))
	require.NoError(t, err)
	first, err := svc.AttachTerminal(t.Context(), tab.ID, mo.None[web.TerminalSize]())
	require.NoError(t, err)
	result := make(chan error, 1)
	go func() { result <- first.Write(t.Context(), []byte("old input")) }()
	terminalReceive(t, inputStarted)

	// Act by attaching a replacement with an initial grid and then detaching the stale handle.
	second, err := svc.AttachTerminal(t.Context(), tab.ID, mo.Some(web.TerminalSize{
		Cols: 5000,
		Rows: 1,
	}))
	require.NoError(t, err)
	first.Detach()

	// Assert the old write was canceled, but the new attachment still controls the running PTY.
	require.ErrorIs(t, terminalReceive(t, result), context.Canceled)
	require.ErrorIs(t, first.Resize(t.Context(), web.TerminalSize{}), web.ErrTerminalDetached)
	require.ErrorIs(t, first.Write(t.Context(), []byte("stale")), web.ErrTerminalDetached)
	require.NoError(t, second.Resize(t.Context(), web.TerminalSize{
		Cols: 101,
		Rows: 30,
	}))
	close(inputGate)
	require.NoError(t, second.Write(t.Context(), []byte("new input")))
	second.Detach()
	terminalReceive(t, second.Done())
}

// TestTerminalOverflow verifies an unread output queue never blocks the PTY and is revocable.
func TestTerminalOverflow(t *testing.T) {
	t.Parallel()
	// Arrange a subscriber that never consumes its live output.
	svc, dirs, _, runner, ctrl := newTerminalTestService(t)
	expectTerminalDirectory(dirs, "task", "/cwd", 1)
	proc, p := newTerminalPTY(ctrl)
	expectTerminalStart(runner, "/cwd", proc)
	tab, err := svc.CreateTerminal(t.Context(), defaultTerminalRequest(web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "task",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}))
	require.NoError(t, err)
	a, err := svc.AttachTerminal(t.Context(), tab.ID, mo.None[web.TerminalSize]())
	require.NoError(t, err)

	// Act by writing more than one live queue's worth of data.
	sent := make(chan error, 1)
	go func() {
		_, err := p.output.Write(bytes.Repeat([]byte("x"), terminalChunk*(attachmentQueue+2)))
		sent <- err
	}()
	require.NoError(t, terminalReceive(t, sent))

	// Assert the stalled view was evicted and retained output is still available.
	terminalReceive(t, a.Done())
	require.ErrorIs(t, a.Write(t.Context(), []byte("old")), web.ErrTerminalDetached)
	fresh, err := svc.AttachTerminal(t.Context(), tab.ID, mo.None[web.TerminalSize]())
	require.NoError(t, err)
	require.Len(t, fresh.Replay(), replayBytes)
	require.NoError(t, svc.CloseTerminal(t.Context(), tab.ID))
	terminalReceive(t, fresh.Done())
	require.ErrorIs(t, svc.CloseTerminal(t.Context(), tab.ID), web.ErrUnknownTerminal)
}

// TestTerminalUnavailableScope verifies lookup and live eligibility are independent.
func TestTerminalUnavailableScope(t *testing.T) {
	t.Parallel()
	// Arrange a selected member sharing a root path while retaining its own recorded Git identity.
	svc, dirs, origins, runner, ctrl := newTerminalTestService(t)
	target := web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "task",
		SessionID:    mo.Some("member"),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}
	git := mo.Some("/repo/.git")
	dirs.EXPECT().TaskTerminalScope(gomock.Any(), target.TaskID).Return("/cwd", nil).Times(3)
	origins.EXPECT().TaskSessionOrigin(gomock.Any(), "task", "member").Return(SessionOrigin{
		PhysicalCWD:  "/cwd",
		GitCommonDir: git,
	}, nil).Times(6)
	dirs.EXPECT().CheckLaunchGuarded(gomock.Any(), "/cwd").Return(false, nil).Times(3)
	gomock.InOrder(
		dirs.EXPECT().VerifyTaskTerminalDirectory(gomock.Any(), target.TaskID, git).Return("/cwd", nil),
		dirs.EXPECT().
			VerifyTaskTerminalDirectory(gomock.Any(), target.TaskID, git).
			Return("", workspace.ErrStaleCheckout).
			Times(2),
	)
	proc, _ := newTerminalPTY(ctrl)
	expectTerminalStart(runner, "/cwd", proc)
	tab, err := svc.CreateTerminal(t.Context(), defaultTerminalRequest(target))
	require.NoError(t, err)

	// Act after the member's recorded repository is no longer live.
	list, err := svc.ListTerminals(t.Context(), target)
	require.NoError(t, err)
	_, createErr := svc.CreateTerminal(t.Context(), defaultTerminalRequest(target))

	// Assert the stale checkout cannot launch, but still lists and closes the old tab.
	require.ErrorIs(t, list.LaunchError, workspace.ErrStaleCheckout)
	require.Equal(t, mo.Some("/cwd"), list.CWD)
	require.Equal(t, []web.TerminalSession{tab}, list.Sessions)
	require.ErrorIs(t, createErr, workspace.ErrStaleCheckout)
	require.NoError(t, svc.CloseTerminal(t.Context(), tab.ID))
}

// TestTerminalAdmissionCaps verifies both caps, scope separation, and slot reuse.
func TestTerminalAdmissionCaps(t *testing.T) {
	t.Parallel()
	// Arrange four independent directories plus a second task in the first pool.
	svc, dirs, _, runner, ctrl := newTerminalTestService(t)
	for i := range maxTerminals / maxScopeTerminals {
		calls := maxScopeTerminals
		if i == 0 {
			calls++
		}
		path := "/cwd/" + strconv.Itoa(i)
		expectTerminalDirectory(dirs, strconv.Itoa(i), path, calls)
		runner.EXPECT().Start(gomock.Any(), PTYSpec{
			Dir:  path,
			Cols: 80,
			Rows: 24,
		}).DoAndReturn(
			func(context.Context, PTYSpec) (PTYProcess, error) {
				proc, _ := newTerminalPTY(ctrl)
				return proc, nil
			},
		).Times(maxScopeTerminals)
	}
	expectTerminalDirectory(dirs, "shared", "/cwd/0", 1)

	// Act by filling each scope, with an extra request before global capacity is reached.
	for i := range maxTerminals / maxScopeTerminals {
		target := web.ReviewTarget{
			WorktreePath: mo.None[string](),
			Kind:         web.TargetKindTask,
			TaskID:       strconv.Itoa(i),
			SessionID:    mo.None[string](),
			ProjectKey:   "",
			WorktreeID:   mo.None[string](),
		}
		for n := range maxScopeTerminals {
			tab, err := svc.CreateTerminal(t.Context(), defaultTerminalRequest(target))
			require.NoError(t, err)
			if n == 1 {
				require.Equal(t, "sh 2", tab.Title)
			}
		}
		if i == 0 {
			target.TaskID = "shared"
			_, err := svc.CreateTerminal(t.Context(), defaultTerminalRequest(target))
			require.ErrorIs(t, err, web.ErrTerminalLimit)
		}
	}

	// Assert the daemon cap rejects even before attempting directory lookup.
	_, err := svc.CreateTerminal(t.Context(), defaultTerminalRequest(web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "another",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}))
	require.ErrorIs(t, err, web.ErrTerminalLimit)
	// Act and assert that deleting one scope makes its former capacity available again.
	svc.CloseDirectories(t.Context(), []string{"/cwd/0"})
	list, err := svc.ListTerminals(t.Context(), web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "0",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	})
	require.NoError(t, err)
	require.Empty(t, list.Sessions)
	expectTerminalDirectory(dirs, "another", "/elsewhere", 1)
	proc, _ := newTerminalPTY(ctrl)
	expectTerminalStart(runner, "/elsewhere", proc)
	_, err = svc.CreateTerminal(t.Context(), defaultTerminalRequest(web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "another",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}))
	require.NoError(t, err)
}

// TestTerminalDeleteBeforeLookup checks that completed removal is rejected by live verification.
func TestTerminalDeleteBeforeLookup(t *testing.T) {
	t.Parallel()
	for _, tree := range []bool{false, true} {
		t.Run(strconv.FormatBool(tree), func(t *testing.T) {
			t.Parallel()
			// Arrange a recorded lookup returning the old directory only after teardown finishes.
			svc, dirs, _, _, _ := newTerminalTestService(t)
			const cwd = "/checkout/wt"
			lookup, resume := make(chan struct{}), make(chan struct{})
			gomock.InOrder(
				dirs.EXPECT().
					TaskTerminalScope(gomock.Any(), "task").
					DoAndReturn(func(ctx context.Context, _ string) (string, error) {
						close(lookup)
						select {
						case <-resume:
							return cwd, nil
						case <-ctx.Done():
							return "", ctx.Err()
						}
					}),
				dirs.EXPECT().CheckLaunchGuarded(gomock.Any(), cwd).Return(false, nil),
				dirs.EXPECT().VerifyTaskTerminalDirectory(gomock.Any(), "task", mo.None[string]()).
					Return("", workspace.ErrMissingWorkingDirectory),
			)
			created := make(chan error, 1)
			go func() {
				_, err := svc.CreateTerminal(t.Context(), defaultTerminalRequest(web.ReviewTarget{
					WorktreePath: mo.None[string](),
					Kind:         web.TargetKindTask,
					TaskID:       "task",
					SessionID:    mo.None[string](),
					ProjectKey:   "",
					WorktreeID:   mo.None[string](),
				}))
				created <- err
			}()
			terminalReceive(t, lookup)

			// Act by completing teardown before letting lookup return its recorded snapshot.
			if tree {
				require.NoError(t, svc.CloseDirectoryTree(t.Context(), cwd))
			} else {
				svc.CloseDirectories(t.Context(), []string{cwd})
			}
			close(resume)

			// Assert that verification prevents any PTY spawn even though the guard has cleared.
			require.ErrorIs(t, terminalReceive(t, created), workspace.ErrMissingWorkingDirectory)
		})
	}
}

// TestTerminalDirectoryTeardownReapsRacingStart ensures both drains wait for a canceled spawn to be reaped.
func TestTerminalDirectoryTeardownReapsRacingStart(t *testing.T) {
	t.Parallel()
	for _, tree := range []bool{false, true} {
		t.Run(strconv.FormatBool(tree), func(t *testing.T) {
			t.Parallel()
			// Arrange a launched shell whose runner has not yet returned it to the registry.
			svc, dirs, _, runner, ctrl := newTerminalTestService(t)
			const root, cwd = "/checkout/wt", "/checkout/wt/sub"
			expectTerminalDirectory(dirs, "task", cwd, 2)
			proc, pipe := newTerminalPTY(ctrl)
			entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			runner.EXPECT().Start(gomock.Any(), PTYSpec{
				Dir:  cwd,
				Cols: 80,
				Rows: 24,
			}).DoAndReturn(
				func(ctx context.Context, _ PTYSpec) (PTYProcess, error) {
					close(entered)
					<-ctx.Done()
					close(canceled)
					<-release
					return proc, nil
				},
			)
			target := web.ReviewTarget{
				WorktreePath: mo.None[string](),
				Kind:         web.TargetKindTask,
				TaskID:       "task",
				SessionID:    mo.None[string](),
				ProjectKey:   "",
				WorktreeID:   mo.None[string](),
			}
			created := make(chan error, 1)
			go func() { _, err := svc.CreateTerminal(t.Context(), defaultTerminalRequest(target)); created <- err }()
			terminalReceive(t, entered)

			// Act by draining the bound launch, holding the spawned PTY until cancellation is observable.
			drained := make(chan error, 1)
			go func() {
				if tree {
					drained <- svc.CloseDirectoryTree(t.Context(), root)
				} else {
					svc.CloseDirectories(t.Context(), []string{cwd, cwd, ""})
					drained <- nil
				}
			}()
			func() {
				defer close(release)
				terminalReceive(t, canceled)
				select {
				case <-drained:
					t.Fatal("drain returned before the runner released its process")
				default:
				}
			}()

			// Assert teardown completed only once the spawn reaped without becoming a tab.
			require.NoError(t, terminalReceive(t, drained))
			require.ErrorIs(t, terminalReceive(t, created), context.Canceled)
			terminalReceive(t, pipe.finished)
			list, err := svc.ListTerminals(t.Context(), target)
			require.NoError(t, err)
			require.Empty(t, list.Sessions)
		})
	}
}

// TestTerminalDirectorySelection preserves descendants on exact cleanup and siblings on subtree cleanup.
func TestTerminalDirectorySelection(t *testing.T) {
	t.Parallel()
	// Arrange a worktree root, descendant, and sibling whose name shares the root prefix.
	svc, dirs, _, runner, ctrl := newTerminalTestService(t)
	const root, child, sibling = "/checkout/wt", "/checkout/wt/sub", "/checkout/wt-2"
	launch := func(path string) web.TerminalSession {
		expectTerminalDirectory(dirs, path, path, 1)
		proc, _ := newTerminalPTY(ctrl)
		expectTerminalStart(runner, path, proc)
		tab, err := svc.CreateTerminal(t.Context(), defaultTerminalRequest(web.ReviewTarget{
			WorktreePath: mo.None[string](),
			Kind:         web.TargetKindTask,
			TaskID:       path,
			SessionID:    mo.None[string](),
			ProjectKey:   "",
			WorktreeID:   mo.None[string](),
		}))
		require.NoError(t, err)
		return tab
	}
	main, sub, other := launch(root), launch(child), launch(sibling)
	attach := func(tab web.TerminalSession) error {
		_, err := svc.AttachTerminal(t.Context(), tab.ID, mo.None[web.TerminalSize]())
		return err
	}

	// Act and assert exact cleanup closes the root only.
	svc.CloseDirectories(t.Context(), []string{root, root, ""})
	require.ErrorIs(t, attach(main), web.ErrUnknownTerminal)
	require.NoError(t, attach(sub))
	require.NoError(t, attach(other))

	// Act and assert subtree cleanup closes the root and child, but not the sibling.
	main = launch(root)
	require.NoError(t, svc.CloseDirectoryTree(t.Context(), root))
	require.ErrorIs(t, attach(main), web.ErrUnknownTerminal)
	require.ErrorIs(t, attach(sub), web.ErrUnknownTerminal)
	require.NoError(t, attach(other))
}

// TestTerminalLaunchGuard blocks both the live launch probe and the actual PTY spawn.
func TestTerminalLaunchGuard(t *testing.T) {
	t.Parallel()
	// Arrange a registered project checkout with the writer guard held.
	svc, dirs, _, _, _ := newTerminalTestService(t)
	target := web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindProject,
		TaskID:       "",
		SessionID:    mo.None[string](),
		ProjectKey:   "project",
		WorktreeID:   mo.Some("worktree"),
	}
	dirs.EXPECT().ProjectCheckoutScope(gomock.Any(), target.ProjectKey, target.WorktreeID).Return("/cwd", nil).Times(2)
	dirs.EXPECT().CheckLaunchGuarded(gomock.Any(), "/cwd").Return(true, nil).Times(2)

	// Act on both terminal endpoints for the guarded checkout.
	list, listErr := svc.ListTerminals(t.Context(), target)
	_, createErr := svc.CreateTerminal(t.Context(), defaultTerminalRequest(target))

	// Assert the recorded scope remains accessible but no shell can launch.
	require.NoError(t, listErr)
	require.Equal(t, mo.Some("/cwd"), list.CWD)
	require.ErrorIs(t, list.LaunchError, web.ErrTerminalLaunchGuarded)
	require.ErrorIs(t, createErr, web.ErrTerminalLaunchGuarded)
}

// TestTerminalMemberDetachedBeforeVerify rejects a member removed after recorded lookup.
func TestTerminalMemberDetachedBeforeVerify(t *testing.T) {
	t.Parallel()
	// Arrange a task member whose directory is distinct from the root and whose membership changes.
	svc, dirs, origins, _, _ := newTerminalTestService(t)
	target := web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "task",
		SessionID:    mo.Some("member"),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}
	gomock.InOrder(
		dirs.EXPECT().TaskTerminalScope(gomock.Any(), "task").Return("/root", nil),
		origins.EXPECT().TaskSessionOrigin(gomock.Any(), "task", "member").
			Return(SessionOrigin{
				PhysicalCWD:  "/member",
				GitCommonDir: mo.None[string](),
			}, nil),
		dirs.EXPECT().CheckLaunchGuarded(gomock.Any(), "/member").Return(false, nil),
		origins.EXPECT().TaskSessionOrigin(gomock.Any(), "task", "member").Return(SessionOrigin{}, ErrUnknownSession),
	)

	// Act and assert the live membership failure prevents launch.
	_, err := svc.CreateTerminal(t.Context(), defaultTerminalRequest(target))
	require.ErrorIs(t, err, web.ErrUnknownSession)
}

// TestTerminalShutdownReapsRacingStart verifies a completed spawn cannot publish after shutdown begins.
func TestTerminalShutdownReapsRacingStart(t *testing.T) {
	t.Parallel()
	// Arrange a PTY runner that has spawned but hasn't returned ownership to the registry.
	svc, dirs, _, runner, ctrl := newTerminalTestService(t)
	expectTerminalDirectory(dirs, "task", "/cwd", 1)
	spawning, finish := make(chan struct{}), make(chan struct{})
	proc, p := newTerminalPTY(ctrl)
	runner.EXPECT().Start(gomock.Any(), PTYSpec{
		Dir:  "/cwd",
		Cols: 80,
		Rows: 24,
	}).DoAndReturn(
		func(context.Context, PTYSpec) (PTYProcess, error) { close(spawning); <-finish; return proc, nil },
	)
	created := make(chan error, 1)
	req := defaultTerminalRequest(web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "task",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	})
	go func() { _, err := svc.CreateTerminal(t.Context(), req); created <- err }()
	terminalReceive(t, spawning)

	// Act by shutting down before the runner returns the launched shell.
	svc.BeginShutdown()
	_, err := svc.CreateTerminal(t.Context(), req)
	require.ErrorIs(t, err, web.ErrTerminalShutdown)
	// Assert a canceled shutdown waiter does not abandon the cleanup already in progress.
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, svc.Close(canceled), context.Canceled)

	close(finish)
	require.NoError(t, svc.Close(t.Context()))

	// Assert the pending create reaped its process and never published a tab.
	require.ErrorIs(t, terminalReceive(t, created), context.Canceled)
	terminalReceive(t, p.finished)
	_, err = svc.AttachTerminal(t.Context(), "not-published", mo.None[web.TerminalSize]())
	require.ErrorIs(t, err, web.ErrTerminalShutdown)
}

// TestTerminalUnknownAndMissingScope verifies non-launchable lookup results need no runner.
func TestTerminalUnknownAndMissingScope(t *testing.T) {
	t.Parallel()
	// Arrange a missing task and a visible task without a registered working directory.
	svc, dirs, origins, _, _ := newTerminalTestService(t)
	dirs.EXPECT().TaskTerminalScope(gomock.Any(), "missing").Return("", web.ErrUnknownTask)
	dirs.EXPECT().TaskTerminalScope(gomock.Any(), "no-cwd").Return("", workspace.ErrNoWorkingDirectory).Times(5)
	origins.EXPECT().TaskSessionOrigin(gomock.Any(), "no-cwd", "member").Return(SessionOrigin{}, ErrUnknownSession)
	origins.EXPECT().TaskSessionOrigin(gomock.Any(), "no-cwd", "root-removed").Return(SessionOrigin{}, ErrUnknownTask)
	origins.EXPECT().TaskSessionOrigin(gomock.Any(), "no-cwd", "no-recorded-origin").Return(SessionOrigin{}, nil)
	lookupFailure := errors.New("storage unavailable")
	origins.EXPECT().TaskSessionOrigin(gomock.Any(), "no-cwd", "lookup-failed").Return(SessionOrigin{}, lookupFailure)

	// Act and assert the two scopes distinguish unknown targets and missing directories.
	_, err := svc.ListTerminals(t.Context(), web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "missing",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	})
	require.ErrorIs(t, err, web.ErrUnknownTask)
	list, err := svc.ListTerminals(t.Context(), web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "no-cwd",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	})
	require.NoError(t, err)
	require.True(t, list.CWD.IsNone())
	require.ErrorIs(t, list.LaunchError, workspace.ErrNoWorkingDirectory)
	_, err = svc.ListTerminals(t.Context(), web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "no-cwd",
		SessionID:    mo.Some("member"),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	})
	require.ErrorIs(t, err, web.ErrUnknownSession)

	// Act and assert that lookup classifies an absent root and preserves other outcomes.
	_, err = svc.ListTerminals(t.Context(), web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "no-cwd",
		SessionID:    mo.Some("root-removed"),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	})
	require.ErrorIs(t, err, web.ErrUnknownTask)
	list, err = svc.ListTerminals(t.Context(), web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "no-cwd",
		SessionID:    mo.Some("no-recorded-origin"),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	})
	require.NoError(t, err)
	require.ErrorIs(t, list.LaunchError, workspace.ErrNoWorkingDirectory)
	_, err = svc.ListTerminals(t.Context(), web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "no-cwd",
		SessionID:    mo.Some("lookup-failed"),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	})
	require.ErrorIs(t, err, lookupFailure)
}

// newTerminalTestService constructs a registry with generated mocks and bounded cleanup.
func newTerminalTestService(t *testing.T) (
	*Service, *MockDirectoryResolver, *MockSessionOriginReader, *MockPTYRunner, *gomock.Controller,
) {
	t.Helper()
	ctrl := gomock.NewController(t)
	dirs, origins, runner := NewMockDirectoryResolver(ctrl), NewMockSessionOriginReader(ctrl), NewMockPTYRunner(ctrl)
	svc := New(dirs, origins, runner)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), time.Second)
		defer cancel()
		require.NoError(t, svc.Close(ctx))
	})
	return svc, dirs, origins, runner, ctrl
}

// expectTerminalDirectory configures the registered and live directory lookups.
func expectTerminalDirectory(dirs *MockDirectoryResolver, id, path string, calls int) {
	dirs.EXPECT().TaskTerminalScope(gomock.Any(), id).Return(path, nil).Times(calls)
	dirs.EXPECT().CheckLaunchGuarded(gomock.Any(), path).Return(false, nil).Times(calls)
	dirs.EXPECT().VerifyTaskTerminalDirectory(gomock.Any(), id, mo.None[string]()).Return(path, nil).Times(calls)
}

// expectTerminalStart configures a single default-size shell launch.
func expectTerminalStart(runner *MockPTYRunner, path string, proc *MockPTYProcess) {
	runner.EXPECT().Start(gomock.Any(), PTYSpec{
		Dir:  path,
		Cols: 80,
		Rows: 24,
	}).Return(proc, nil)
}

// defaultTerminalRequest selects a scope without overriding the default grid.
func defaultTerminalRequest(target web.ReviewTarget) web.CreateTerminalRequest {
	return web.CreateTerminalRequest{
		Target: target,
		Size:   web.TerminalSize{},
	}
}

// terminalReceive bounds asynchronous assertions without using sleeps.
func terminalReceive[T any](t *testing.T, data <-chan T) T {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case got := <-data:
		return got
	case <-timer.C:
		t.Fatal("terminal event did not arrive")
		return *new(T)
	}
}

// terminalPTYFixture drives output and leader exit independently of the mocked process port.
type terminalPTYFixture struct {
	// output supplies bytes to the mock process reader.
	output *io.PipeWriter
	// finished signals that code is available.
	finished chan struct{}
	// finishOnce prevents shutdown and the test from publishing two statuses.
	finishOnce sync.Once
	// code is the exit status published by closing finished.
	code int
}

// finish publishes the leader exit without closing the PTY stream.
func (p *terminalPTYFixture) finish(code int) {
	p.finishOnce.Do(func() { p.code = code; close(p.finished) })
}

// newTerminalPTY supplies controllable I/O and lifetime delegates to the generated mock.
func newTerminalPTY(ctrl *gomock.Controller) (*MockPTYProcess, *terminalPTYFixture) {
	const shell = "/bin/sh"
	reader, writer := io.Pipe()
	fixture := &terminalPTYFixture{
		output:     writer,
		finished:   make(chan struct{}),
		finishOnce: sync.Once{},
		code:       0,
	}
	proc := NewMockPTYProcess(ctrl)
	proc.EXPECT().Shell().Return(shell).AnyTimes()
	proc.EXPECT().Read(gomock.Any()).DoAndReturn(reader.Read).AnyTimes()
	proc.EXPECT().Wait().DoAndReturn(func() (int, error) {
		<-fixture.finished
		return fixture.code, nil
	}).AnyTimes()
	proc.EXPECT().Close().DoAndReturn(func() error {
		fixture.finish(0)
		return errors.Join(reader.Close(), writer.Close())
	}).AnyTimes()
	return proc, fixture
}

// TestLiveProjectTerminalScope requires fresh project admission even when a path exists on disk.
func TestLiveProjectTerminalScope(t *testing.T) {
	t.Parallel()
	// Arrange a project path that loses checkout eligibility.
	svc, dirs, _, _, _ := newTerminalTestService(t)
	target := web.ReviewTarget{
		Kind:         web.TargetKindProject,
		TaskID:       "",
		SessionID:    mo.None[string](),
		ProjectKey:   "p",
		WorktreeID:   mo.None[string](),
		WorktreePath: mo.Some("/linked"),
	}
	dirs.EXPECT().
		ResolveProjectCheckoutDirectory(gomock.Any(), "p", target.WorktreeID, target.WorktreePath).
		Return("", workspace.ErrWorkingDirectoryProtected).
		Times(2)
	// Act on the same path for discovery and launch.
	list, listErr := svc.ListTerminals(t.Context(), target)
	_, createErr := svc.CreateTerminal(t.Context(), defaultTerminalRequest(target))
	// Assert neither operation falls back to main.
	require.ErrorIs(t, listErr, workspace.ErrWorkingDirectoryProtected)
	require.Empty(t, list.Sessions)
	require.ErrorIs(t, createErr, workspace.ErrWorkingDirectoryProtected)
}

// TestLiveTerminalScope refuses stale listings and rechecks the bound directory before launch.
func TestLiveTerminalScope(t *testing.T) {
	t.Parallel()
	// Arrange a live tab and a checkout that disappears during the next launch.
	svc, dirs, _, runner, ctrl := newTerminalTestService(t)
	ctx := t.Context()
	const cwd = "/linked"
	target := web.ReviewTarget{
		Kind:         web.TargetKindTask,
		TaskID:       "task",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
		WorktreePath: mo.Some(cwd),
	}
	dirs.EXPECT().ResolveTaskWorktreePath(gomock.Any(), "task", cwd).Return(cwd, nil).Times(4)
	dirs.EXPECT().ResolveTaskWorktreePath(gomock.Any(), "task", cwd).Return("", workspace.ErrStaleCheckout).Times(2)
	proc, _ := newTerminalPTY(ctrl)
	expectTerminalStart(runner, cwd, proc)
	// Act before and after the checkout becomes stale.
	tab, err := svc.CreateTerminal(ctx, defaultTerminalRequest(target))
	require.NoError(t, err)
	live, err := svc.ListTerminals(ctx, target)
	require.NoError(t, err)
	_, launchErr := svc.CreateTerminal(ctx, defaultTerminalRequest(target))
	lost, listErr := svc.ListTerminals(ctx, target)
	// Assert no stale listing or new process, but the original ID remains closable.
	require.Equal(t, []web.TerminalSession{tab}, live.Sessions)
	require.ErrorIs(t, launchErr, workspace.ErrStaleCheckout)
	require.ErrorIs(t, listErr, workspace.ErrStaleCheckout)
	require.Empty(t, lost.Sessions)
	require.NoError(t, svc.CloseTerminal(ctx, tab.ID))
}
