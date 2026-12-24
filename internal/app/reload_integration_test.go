//go:build integration

package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	executionrepo "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/registration"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	httpcontroller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
)

// TestAdmittedReloadRepliesDuringShutdown exercises the HTTP drain while an admitted candidate is held at its loader.
func TestAdmittedReloadRepliesDuringShutdown(t *testing.T) {
	t.Parallel()

	// Arrange a private daemon, a tailing SSE reader, and a loader that waits on an explicit release signal.
	ctx, deadline := context.WithTimeout(t.Context(), 30*time.Second)
	defer deadline()
	dir := t.TempDir()
	path := filepath.Join(dir, "subfleet.yaml")
	const yaml = "server: {port: 0, state_dir: state, log_level: debug}\n"
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o600))
	initial, err := LoadConfig(path)
	require.NoError(t, err)
	entered, unblock := make(chan struct{}), make(chan struct{})
	unblockReload := sync.OnceFunc(func() { close(unblock) })
	level := new(slog.LevelVar)
	stateSeed.Copy(t, initial.StateDir)
	service, err := New(ctx, initial, func() (config.Config, error) {
		close(entered)
		select {
		case <-unblock:
			return LoadConfig(path)
		case <-ctx.Done():
			return config.Config{}, ctx.Err()
		}
	}, level, "test")
	require.NoError(t, err)
	running, stop := context.WithCancel(ctx)
	drained := make(chan error, 1)
	go func() { drained <- service.Serve(running) }()
	defer func() {
		stop()
		unblockReload()
		if drained != nil {
			select {
			case <-drained:
			case <-ctx.Done():
			}
		}
	}()
	client, err := operator.NewClientWithResponses("http://" + service.Addr())
	require.NoError(t, err)
	id := createReloadHistory(t, ctx, service, dir)
	history, err := client.GetSessionEvents(ctx, id, &operator.GetSessionEventsParams{
		Agent:        nil,
		Project:      nil,
		GitCommonDir: nil,
		AfterSeq:     new(int64(1)),
		LastEventID:  nil,
	}, func(_ context.Context, r *http.Request) error {
		r.Header.Set("Accept", "text/event-stream")
		return nil
	})
	require.NoError(t, err)
	defer func() { require.NoError(t, history.Body.Close()) }()
	require.Equal(t, http.StatusOK, history.StatusCode)
	const changed = "server: {port: 0, state_dir: state, log_level: warn}\n"
	require.NoError(t, os.WriteFile(path, []byte(changed), 0o600))

	// Act by closing admission and waiting for the stream to end before releasing the admitted reload.
	replies := make(chan *operator.PostReloadResponse, 1)
	failures := make(chan error, 1)
	go func() {
		response, err := client.PostReloadWithResponse(ctx)
		replies <- response
		failures <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("reload was not admitted before the deadline")
	}
	stop()
	body, err := io.ReadAll(history.Body)
	if err != nil {
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	}
	require.Empty(t, body)

	// Assert a local POST dispatched after admission closes gets the public error response.
	require.Empty(t, drained)
	late := httptest.NewRequestWithContext(
		ctx,
		http.MethodPost,
		"http://"+service.Addr()+httpcontroller.ReloadPath,
		nil,
	)
	denied := httptest.NewRecorder()
	service.http.ServeHTTP(denied, late)
	require.Equal(t, http.StatusServiceUnavailable, denied.Code)
	require.Equal(t, "application/json", denied.Header().Get("Content-Type"))
	require.JSONEq(t, `{"error":"configuration reload admission is closed"}`, denied.Body.String())

	// Assert the admitted socket still receives its reply and the daemon exits within the deadline.
	require.Equal(t, slog.LevelDebug, level.Level())
	unblockReload()
	select {
	case err := <-failures:
		require.NoError(t, err)
		response := <-replies
		require.Equal(t, http.StatusOK, response.StatusCode())
		require.NotNil(t, response.JSON200)
		require.True(t, bool(response.JSON200.Applied))
		require.Nil(t, response.JSON200.Warning)
	case <-ctx.Done():
		t.Fatal("admitted HTTP reload did not flush its response")
	}
	select {
	case err := <-drained:
		drained = nil
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("daemon did not drain before the deadline")
	}
	require.Equal(t, slog.LevelWarn, level.Level())
}

// createReloadHistory seeds a committed history boundary without running an external tool.
func createReloadHistory(t *testing.T, ctx context.Context, service *Service, dir string) string {
	t.Helper()
	now := time.Now()
	const hash = "reload-fixture"
	repo := executionrepo.New(service.db, nil)
	owners := registration.New(service.db)
	require.NoError(
		t,
		owners.CreateOrchestrator(ctx, orchestrator.NewOrchestrator{
			ParentSessionID: mo.None[string](),
			TokenHash:       hash,
			InitializedAt:   now,
			CWD:             mo.None[string](),
			PhysicalCWD:     mo.None[string](),
			GitCommonDir:    mo.None[string](),
		}),
	)
	registered, err := owners.VerifyRegistration(ctx, hash, mo.None[string]())
	owner := registered.Owner
	require.NoError(t, err)
	launch, err := repo.CreateSession(ctx, executionuc.NewSession{
		CallID:      mo.None[string](),
		Reservation: "",
		Assignment:  mo.None[workflow.Run](),

		Owner:        owner,
		CWD:          dir,
		PhysicalCWD:  dir,
		GitCommonDir: mo.None[string](),
		Description:  "stream at the committed tail",
		CreatedAt:    now,
		Settings: executionuc.LaunchSettings{
			Initiator:      "default",
			Agent:          "worker",
			Depth:          1,
			IdleTTLSeconds: 60,
			Role:           config.Agent{},
			Backend:        config.Backend{},
			ServerSettings: nil,
			ManagedAgent:   "",
		},
		Prepared: executionuc.PreparedLaunch{
			Driver:           driver.PiRPC,
			HandlerID:        "",
			InstalledVersion: "",
			Snapshot:         []byte("{}"),
			ManagedAgent:     "",
		},
	})
	require.NoError(t, err)
	return launch.ID
}
