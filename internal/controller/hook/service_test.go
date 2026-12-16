//go:build !integration

package hook

import (
	"bytes"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// TestServiceHookFailOpen verifies adapter lookup, runner propagation, and fail-open hook behavior.
func TestServiceHookFailOpen(t *testing.T) {
	t.Parallel()

	// Arrange mockgen runner and adapters covering success, error, malformed session binding, and unknown client paths.
	ctrl := gomock.NewController(t)
	runner := NewMockRunner(ctrl)

	okAdapter := NewMockAdapter(ctrl)
	okAdapter.EXPECT().Name().Return("alpha").AnyTimes()
	okAdapter.EXPECT().
		Hook(gomock.Any(), "session-start", runner, Env{}).
		Return([]byte(`{"ok":true}`), nil)

	errAdapter := NewMockAdapter(ctrl)
	errAdapter.EXPECT().Name().Return("beta").AnyTimes()
	errAdapter.EXPECT().
		Hook(gomock.Any(), "session-start", runner, Env{}).
		Return(nil, errors.New("daemon down"))

	svc := New(runner, errAdapter, okAdapter)

	// Assert sorted adapter names, case-insensitive lookup, and payload bound constant.
	require.Equal(t, []string{"alpha", "beta"}, svc.Names())
	_, found := svc.Lookup("ALPHA")
	require.True(t, found)
	require.Equal(t, 4<<20, MaxHookPayload)

	// Act & Assert RunHook appends a newline for valid replies and fails open to "{}\n" on errors or bad bindings.
	var hookOut bytes.Buffer
	require.NoError(t, svc.RunHook(t.Context(), "alpha", "session-start", Env{}, &hookOut))
	require.Equal(t, "{\"ok\":true}\n", hookOut.String())

	hookOut.Reset()
	require.NoError(t, svc.RunHook(t.Context(), "beta", "session-start", Env{}, &hookOut))
	require.Equal(t, EmptyHookReply, hookOut.String())

	hookOut.Reset()
	require.NoError(t, svc.RunHook(t.Context(), "unknown", "session-start", Env{}, &hookOut))
	require.Equal(t, EmptyHookReply, hookOut.String())

	hookOut.Reset()
	badEnv := Env{
		Stdin:           nil,
		BoundSession:    mo.None[string](),
		BoundSessionErr: errors.New("invalid SUBFLEET_SESSION_ID"),
		ManagedByHooks:  false,
	}
	require.NoError(t, svc.RunHook(t.Context(), "alpha", "session-start", badEnv, &hookOut))
	require.Equal(t, EmptyHookReply, hookOut.String())
}
