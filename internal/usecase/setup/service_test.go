//go:build !integration

package setup

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	setupctrl "github.com/n-r-w/subfleet/internal/controller/setup"
)

// TestServiceSetup verifies sorted names, case-insensitive dispatch, DTO mapping, and error handling.
func TestServiceSetup(t *testing.T) {
	t.Parallel()

	// Arrange mockgen installers covering success, error, and unknown client paths.
	ctrl := gomock.NewController(t)
	okInst := NewMockInstaller(ctrl)
	okInst.EXPECT().Name().Return("alpha").AnyTimes()
	okInst.EXPECT().Setup(gomock.Any(), Options{
		Daemon:     Daemon{},
		BinaryPath: "/usr/local/bin/subfleet",
		ConfigDir:  "/tmp/alpha",
		DryRun:     true,
		Uninstall:  false,
		OrchestratorAgent: mo.Some(OrchestratorAgent{
			Name:            "orch",
			HasInstructions: true,
			Body:            "Run cleanly.",
			ClientSettings:  mo.Some([]byte(`{"k":"v"}`)),
		}),
	}).Return([]Action{
		{Kind: ActionCreate, Path: "/tmp/alpha/a"},
		{Kind: ActionUnchanged, Path: "/tmp/alpha/b"},
	}, nil)

	errInst := NewMockInstaller(ctrl)
	errInst.EXPECT().Name().Return("beta").AnyTimes()
	errInst.EXPECT().Setup(gomock.Any(), gomock.Any()).Return(nil, errors.New("boom"))

	svc := New(nil, errInst, okInst)

	// Assert sorted registered installer names.
	require.Equal(t, []string{"alpha", "beta"}, svc.Names())

	// Act & Assert case-insensitive dispatch maps Request -> Options and Action -> controller Action.
	got, err := svc.Setup(t.Context(), setupctrl.Request{
		URL:        "",
		StateDir:   "",
		Client:     setupctrl.NewClient("  ALPHA "),
		BinaryPath: "/usr/local/bin/subfleet",
		ConfigDir:  "/tmp/alpha",
		DryRun:     true,
		Uninstall:  false,
		OrchestratorAgent: mo.Some(setupctrl.OrchestratorAgent{
			Name:            "orch",
			HasInstructions: true,
			Body:            "Run cleanly.",
			ClientSettings:  mo.Some([]byte(`{"k":"v"}`)),
		}),
	})
	require.NoError(t, err)
	require.Equal(t, []setupctrl.Action{
		{Kind: setupctrl.ActionCreate, Path: "/tmp/alpha/a"},
		{Kind: setupctrl.ActionUnchanged, Path: "/tmp/alpha/b"},
	}, got)

	// Act & Assert unknown client returns descriptive error listing sorted supported clients.
	_, err = svc.Setup(t.Context(), setupctrl.Request{
		URL:               "",
		StateDir:          "",
		Client:            setupctrl.NewClient(" UnKnown "),
		BinaryPath:        "",
		ConfigDir:         "",
		DryRun:            false,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
	})
	require.ErrorContains(t, err, `unsupported client " UnKnown " (supported: alpha, beta)`)

	// Act & Assert installer errors propagate unchanged.
	_, err = svc.Setup(t.Context(), setupctrl.Request{
		URL:               "",
		StateDir:          "",
		Client:            setupctrl.NewClient("beta"),
		BinaryPath:        "",
		ConfigDir:         "",
		DryRun:            false,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
	})
	require.ErrorContains(t, err, "boom")
}

// TestServiceSetupResolvesBinary verifies default executable resolution on install and skipping on uninstall.
func TestServiceSetupResolvesBinary(t *testing.T) {
	t.Parallel()

	// Arrange an installer expecting the resolved binary on install and empty binary on uninstall.
	ctrl := gomock.NewController(t)
	inst := NewMockInstaller(ctrl)
	inst.EXPECT().Name().Return("alpha").AnyTimes()
	inst.EXPECT().Setup(gomock.Any(), Options{
		Daemon:            Daemon{},
		BinaryPath:        "/resolved/subfleet",
		ConfigDir:         "",
		DryRun:            false,
		Uninstall:         false,
		OrchestratorAgent: mo.None[OrchestratorAgent](),
	}).Return(nil, nil)
	inst.EXPECT().Setup(gomock.Any(), Options{
		Daemon:            Daemon{},
		BinaryPath:        "",
		ConfigDir:         "",
		DryRun:            false,
		Uninstall:         true,
		OrchestratorAgent: mo.None[OrchestratorAgent](),
	}).Return(nil, nil)

	calls := 0
	svc := New(func() (string, error) {
		calls++
		return "/resolved/subfleet", nil
	}, inst)

	// Act install with empty BinaryPath triggers binary resolution.
	_, err := svc.Setup(t.Context(), setupctrl.Request{
		URL:               "",
		StateDir:          "",
		Client:            setupctrl.NewClient("alpha"),
		BinaryPath:        "",
		ConfigDir:         "",
		DryRun:            false,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
	})
	require.NoError(t, err)
	require.Equal(t, 1, calls)

	// Act uninstall skips binary resolution completely.
	_, err = svc.Setup(t.Context(), setupctrl.Request{
		URL:               "",
		StateDir:          "",
		Client:            setupctrl.NewClient("alpha"),
		BinaryPath:        "",
		ConfigDir:         "",
		DryRun:            false,
		Uninstall:         true,
		OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
	})
	require.NoError(t, err)
	require.Equal(t, 1, calls)

	// Arrange a failing resolver and assert install surfaces the wrapped error before invoking installer.
	errSvc := New(func() (string, error) {
		return "", errors.New("no exe")
	}, inst)
	_, err = errSvc.Setup(t.Context(), setupctrl.Request{
		URL:               "",
		StateDir:          "",
		Client:            setupctrl.NewClient("alpha"),
		BinaryPath:        "",
		ConfigDir:         "",
		DryRun:            false,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
	})
	require.ErrorContains(t, err, "resolve subfleet executable path")
	require.ErrorContains(t, err, "no exe")
}
