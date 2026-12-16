//go:build !integration

package bridge

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	ctrlbridge "github.com/n-r-w/subfleet/internal/controller/bridge"
)

func testCallFrame(id ctrlbridge.CallID, method string) ctrlbridge.Frame {
	return ctrlbridge.Frame{
		Kind:   ctrlbridge.FrameCall,
		ID:     id,
		Method: method,
		Params: nil,
		Result: nil,
		RPC:    mo.None[ctrlbridge.RPCError](),
	}
}

func testNotificationFrame(method string) ctrlbridge.Frame {
	return ctrlbridge.Frame{
		Kind:   ctrlbridge.FrameNotification,
		ID:     ctrlbridge.CallID{},
		Method: method,
		Params: nil,
		Result: nil,
		RPC:    mo.None[ctrlbridge.RPCError](),
	}
}

func testSessionPostResult(sessionID string) PostResult {
	return PostResult{
		SessionID:       sessionID,
		ProtocolVersion: "",
		HasResponse:     false,
		ResponseID:      CallID{},
		Result:          nil,
		RPCError:        mo.None[RPCError](),
	}
}

func testInitPostResult(session Session, id ctrlbridge.CallID) PostResult {
	return PostResult{
		SessionID:       session.ID,
		ProtocolVersion: session.Version,
		HasResponse:     true,
		ResponseID:      toUpstreamCallID(id),
		Result:          []byte(`{"protocolVersion":"` + session.Version + `"}`),
		RPCError:        mo.None[RPCError](),
	}
}

// TestDispatchRejectsBeforeInitializeAndRetriesPartialSession verifies pre-init rejection and partial session cleanup.
func TestDispatchRejectsBeforeInitializeAndRetriesPartialSession(t *testing.T) {
	t.Parallel()

	// Arrange a mocked Upstream where the first initialize returns a partial session ID and an error, and retry succeeds.
	ctrl := gomock.NewController(t)
	upstream := NewMockUpstream(ctrl)
	svc := New(upstream, 0)

	initID := ctrlbridge.CallID{
		IsSet:    true,
		IsString: true,
		Str:      "init-1",
		Num:      0,
	}
	initFrame := testCallFrame(initID, initializeMethod)
	s2 := Session{
		ID:      "s2",
		Version: "2025-06-18",
	}

	gomock.InOrder(
		upstream.EXPECT().DeleteSession(gomock.Any(), Session{}).Return(nil),
		upstream.EXPECT().
			Post(gomock.Any(), Session{}, toUpstreamFrame(initFrame), gomock.Any()).
			Return(testSessionPostResult("partial-s1"), errors.New("missing version")),
		upstream.EXPECT().DeleteSession(gomock.Any(), Session{
			ID:      "partial-s1",
			Version: "",
		}).Return(nil),
		upstream.EXPECT().
			Post(gomock.Any(), Session{}, toUpstreamFrame(initFrame), gomock.Any()).
			Return(testInitPostResult(s2, initID), nil),
		upstream.EXPECT().DeleteSession(gomock.Any(), s2).Return(nil),
		upstream.EXPECT().CloseIdleConnections(),
	)

	var replies []ctrlbridge.Reply
	reply := func(_ context.Context, rep ctrlbridge.Reply) error {
		replies = append(replies, rep)
		return nil
	}
	emit := func(_ context.Context, _ ctrlbridge.Frame) error { return nil }

	// Act by sending a premature call, a failing initialize, a retrying initialize, and closing.
	svc.Dispatch(
		t.Context(),
		testCallFrame(ctrlbridge.CallID{
			IsSet:    true,
			IsString: true,
			Str:      "early",
			Num:      0,
		}, "tools/list"),
		emit,
		reply,
	)
	svc.Dispatch(t.Context(), initFrame, emit, reply)
	svc.Dispatch(t.Context(), initFrame, emit, reply)
	require.NoError(t, svc.Close(t.Context()))

	// Assert FailureNotSent, then FailureUnavailable, then successful initialize reply.
	require.Len(t, replies, 3)
	assert.Equal(t, ctrlbridge.FailureNotSent, replies[0].Failure)
	assert.Equal(t, ctrlbridge.FailureUnavailable, replies[1].Failure)
	assert.Equal(t, ctrlbridge.FailureNone, replies[2].Failure)
	assert.Equal(t, initID, replies[2].ID)
}

// TestDispatchRecoversUnknownSessionSingleFlight verifies single-flight recovery across concurrent callers.
func TestDispatchRecoversUnknownSessionSingleFlight(t *testing.T) {
	t.Parallel()

	// Arrange an initialized and admitted bridge where two concurrent calls receive ErrUnknownSession.
	ctrl := gomock.NewController(t)
	upstream := NewMockUpstream(ctrl)
	stream1 := NewMockStream(ctrl)
	stream2 := NewMockStream(ctrl)
	svc := New(upstream, 0)

	initID := ctrlbridge.CallID{
		IsSet:    true,
		IsString: true,
		Str:      "init",
		Num:      0,
	}
	initFrame := testCallFrame(initID, initializeMethod)
	ackFrame := testNotificationFrame(initializedMethod)
	call1 := testCallFrame(ctrlbridge.CallID{
		IsSet:    true,
		IsString: true,
		Str:      "c1",
		Num:      0,
	}, "tools/call")
	call2 := testCallFrame(ctrlbridge.CallID{
		IsSet:    true,
		IsString: false,
		Str:      "",
		Num:      2,
	}, "tools/call")

	s1 := Session{
		ID:      "s1",
		Version: "2025-06-18",
	}
	s2 := Session{
		ID:      "s2",
		Version: "2025-06-18",
	}

	stream1Done := make(chan struct{})
	stream2Done := make(chan struct{})
	bothFailed := make(chan struct{})
	var failMu sync.Mutex
	failCount := 0

	upstream.EXPECT().DeleteSession(gomock.Any(), Session{}).Return(nil)
	upstream.EXPECT().
		Post(gomock.Any(), Session{}, toUpstreamFrame(initFrame), gomock.Any()).
		Return(testInitPostResult(s1, initID), nil)
	upstream.EXPECT().
		Post(gomock.Any(), s1, toUpstreamFrame(ackFrame), gomock.Any()).
		Return(testSessionPostResult(s1.ID), nil)
	upstream.EXPECT().OpenStream(gomock.Any(), s1).Return(stream1, nil)
	stream1.EXPECT().Next().DoAndReturn(func() (Frame, bool, error) {
		<-stream1Done
		return Frame{}, false, nil
	})
	stream1.EXPECT().Close().Return(nil)

	// Both calls fail on s1 with ErrUnknownSession and synchronize before recovery completes.
	upstream.EXPECT().
		Post(gomock.Any(), s1, gomock.Any(), gomock.Any()).
		Times(2).
		DoAndReturn(func(
			_ context.Context,
			_ Session,
			_ Frame,
			_ func(context.Context, Frame) error,
		) (PostResult, error) {
			failMu.Lock()
			failCount++
			if failCount == 2 {
				close(bothFailed)
			}
			failMu.Unlock()
			<-bothFailed
			return testSessionPostResult(s1.ID), ErrUnknownSession
		})

	// Single-flight recovery runs initialize + initialized + OpenStream exactly ONCE.
	upstream.EXPECT().
		Post(gomock.Any(), Session{}, toUpstreamFrame(initFrame), gomock.Any()).
		Return(testInitPostResult(s2, initID), nil)
	upstream.EXPECT().
		Post(gomock.Any(), s2, toUpstreamFrame(ackFrame), gomock.Any()).
		Return(testSessionPostResult(s2.ID), nil)
	upstream.EXPECT().OpenStream(gomock.Any(), s2).Return(stream2, nil)
	stream2.EXPECT().Next().DoAndReturn(func() (Frame, bool, error) {
		<-stream2Done
		return Frame{}, false, nil
	})
	stream2.EXPECT().Close().Return(nil)

	// Both calls replay once against s2 and succeed.
	upstream.EXPECT().
		Post(gomock.Any(), s2, gomock.Any(), gomock.Any()).
		Times(2).
		DoAndReturn(func(
			_ context.Context,
			_ Session,
			frame Frame,
			_ func(context.Context, Frame) error,
		) (PostResult, error) {
			return PostResult{
				SessionID:       s2.ID,
				ProtocolVersion: "",
				HasResponse:     true,
				ResponseID:      frame.ID,
				Result:          []byte(`{"ok":true}`),
				RPCError:        mo.None[RPCError](),
			}, nil
		})

	upstream.EXPECT().DeleteSession(gomock.Any(), s2).Return(nil)
	upstream.EXPECT().CloseIdleConnections()

	replies := make(chan ctrlbridge.Reply, 4)
	reply := func(_ context.Context, rep ctrlbridge.Reply) error {
		replies <- rep
		return nil
	}
	emit := func(_ context.Context, _ ctrlbridge.Frame) error { return nil }

	// Act by initializing, admitting, dispatching both calls concurrently, and closing.
	svc.Dispatch(t.Context(), initFrame, emit, reply)
	<-replies
	svc.Dispatch(t.Context(), ackFrame, emit, reply)
	svc.Dispatch(t.Context(), call1, emit, reply)
	svc.Dispatch(t.Context(), call2, emit, reply)

	got := make(map[ctrlbridge.CallID]ctrlbridge.Reply, 2)
	for range 2 {
		rep := <-replies
		got[rep.ID] = rep
	}
	close(stream1Done)
	close(stream2Done)
	require.NoError(t, svc.Close(t.Context()))

	// Assert both concurrent calls succeeded after a single recovery.
	assert.Equal(t, ctrlbridge.FailureNone, got[call1.ID].Failure)
	assert.Equal(t, ctrlbridge.FailureNone, got[call2.ID].Failure)
}

// TestCloseCancelsOutstandingCallsPreservingIDTypes verifies teardown order and lossless numeric vs string CallIDs.
func TestCloseCancelsOutstandingCallsPreservingIDTypes(t *testing.T) {
	t.Parallel()

	// Arrange an admitted session with two in-flight calls whose IDs are numeric 1 and string "1".
	ctrl := gomock.NewController(t)
	upstream := NewMockUpstream(ctrl)
	svc := New(upstream, time.Second)

	initID := ctrlbridge.CallID{
		IsSet:    true,
		IsString: true,
		Str:      "init",
		Num:      0,
	}
	initFrame := testCallFrame(initID, initializeMethod)
	ackFrame := testNotificationFrame(initializedMethod)
	numID := ctrlbridge.CallID{
		IsSet:    true,
		IsString: false,
		Str:      "",
		Num:      1,
	}
	strID := ctrlbridge.CallID{
		IsSet:    true,
		IsString: true,
		Str:      "1",
		Num:      0,
	}
	s1 := Session{
		ID:      "s1",
		Version: "2025-06-18",
	}

	started := make(chan struct{}, 2)
	var cancelMu sync.Mutex
	canceled := make(map[CallID]bool)
	deleteCalled := false

	upstream.EXPECT().DeleteSession(gomock.Any(), Session{}).Return(nil)
	upstream.EXPECT().
		Post(gomock.Any(), Session{}, toUpstreamFrame(initFrame), gomock.Any()).
		Return(testInitPostResult(s1, initID), nil)
	upstream.EXPECT().
		Post(gomock.Any(), s1, toUpstreamFrame(ackFrame), gomock.Any()).
		Return(testSessionPostResult(s1.ID), nil)
	upstream.EXPECT().OpenStream(gomock.Any(), s1).Return(nil, nil)

	upstream.EXPECT().
		Post(gomock.Any(), s1, gomock.Any(), gomock.Any()).
		Times(2).
		DoAndReturn(func(
			ctx context.Context,
			_ Session,
			_ Frame,
			_ func(context.Context, Frame) error,
		) (PostResult, error) {
			started <- struct{}{}
			<-ctx.Done()
			return testSessionPostResult(s1.ID), ctx.Err()
		})

	upstream.EXPECT().
		CancelCall(gomock.Any(), s1, gomock.Any()).
		Times(2).
		DoAndReturn(func(_ context.Context, _ Session, id CallID) error {
			cancelMu.Lock()
			assert.False(t, deleteCalled, "CancelCall must run before DeleteSession")
			canceled[id] = true
			cancelMu.Unlock()
			return nil
		})
	upstream.EXPECT().
		DeleteSession(gomock.Any(), s1).
		DoAndReturn(func(_ context.Context, _ Session) error {
			cancelMu.Lock()
			deleteCalled = true
			cancelMu.Unlock()
			return nil
		})
	upstream.EXPECT().CloseIdleConnections()

	runCtx, cancelRun := context.WithCancel(t.Context())
	reply := func(_ context.Context, _ ctrlbridge.Reply) error { return nil }
	emit := func(_ context.Context, _ ctrlbridge.Frame) error { return nil }

	// Act by initializing, admitting, starting both calls, canceling the session context, and closing.
	svc.Dispatch(runCtx, initFrame, emit, reply)
	svc.Dispatch(runCtx, ackFrame, emit, reply)
	svc.Dispatch(runCtx, testCallFrame(numID, "tools/call"), emit, reply)
	svc.Dispatch(runCtx, testCallFrame(strID, "tools/call"), emit, reply)
	<-started
	<-started
	cancelRun()
	require.NoError(t, svc.Close(context.WithoutCancel(runCtx)))

	// Assert both numeric 1 and string "1" were canceled before DeleteSession.
	assert.True(t, canceled[toUpstreamCallID(numID)])
	assert.True(t, canceled[toUpstreamCallID(strID)])
	assert.True(t, deleteCalled)
}
