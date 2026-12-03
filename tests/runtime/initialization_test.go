//go:build integration

package runtime

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/internal/app"
	"github.com/n-r-w/subfleet-go/internal/config"
	domainconfig "github.com/n-r-w/subfleet-go/internal/domain/config"
)

// TestDurableInitialization checks the verifier before shutdown and preserves distinct owners across restart.
func TestDurableInitialization(t *testing.T) {
	t.Parallel()

	// Arrange the isolated daemon, a direct SQLite observer, and two MCP sessions.
	state, cfg := configure(t)
	endpoint, stop := start(t, cfg)
	db := openObserver(t, state)
	first := connect(t, endpoint)
	second := connect(t, endpoint)
	listed, err := first.ListTools(t.Context(), nil)
	require.NoError(t, err)
	const initToolName = "init"
	require.True(t, slices.ContainsFunc(listed.Tools, func(tool *mcp.Tool) bool {
		return tool.Name == initToolName
	}), "init tool was not advertised")

	// Act and assert that each successful reply already has a committed verifier.
	tokenA := initialize(t, first)
	checkOwner(t, db, tokenA, "orch-1")
	tokenB := initialize(t, second)
	checkOwner(t, db, tokenB, "orch-2")
	require.NotEqual(t, tokenA, tokenB)
	require.NoError(t, first.Close())
	require.NoError(t, second.Close())
	stop()

	// Act after restart and assert that both identities and the sequence survived.
	endpoint, _ = start(t, cfg)
	third := connect(t, endpoint)
	checkOwner(t, db, tokenA, "orch-1")
	checkOwner(t, db, tokenB, "orch-2")
	checkOwner(t, db, initialize(t, third), "orch-3")
	require.NoError(t, third.Close())
}

// TestRejectedInitialization checks that invalid admission cannot create an orchestrator.
func TestRejectedInitialization(t *testing.T) {
	t.Parallel()

	// Arrange a strict caller policy and an isolated daemon.
	state, cfg := configure(t)
	endpoint, _ := start(t, cfg)
	//nolint:exhaustruct_v5 // The rejection probes use direct requests without a shared connection pool.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	cases := []struct {
		name, host, origin, caller, depth string
		status                            int
	}{
		{"nonlocal host", "other.example", "", "", "", http.StatusForbidden},
		{"nonlocal origin", "", "http://other.example", "", "", http.StatusForbidden},
		{"wrong local authority", "127.0.0.1:0", "", "", "", http.StatusForbidden},
		{"wrong local origin", "", "http://127.0.0.1:0", "", "", http.StatusForbidden},
		{"invalid depth", "", "", "", "-1", http.StatusBadRequest},
		{"overflow depth", "", "", "", "999999999999999999999999", http.StatusBadRequest},
		{"unknown strict caller", "", "", "unknown", "0", http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange the handshake with the offending input.
			const handshake = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":` +
				`{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, strings.NewReader(handshake))
			require.NoError(t, err)
			if tc.host != "" {
				req.Host = tc.host
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			req.Header.Set("X-Subfleet-Caller", tc.caller)
			req.Header.Set("X-Subfleet-Depth", tc.depth)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")

			// Act on the public endpoint.
			resp, err := client.Do(req)
			require.NoError(t, err)
			defer func() { require.NoError(t, resp.Body.Close()) }()

			// Assert no MCP session was issued.
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, tc.status, resp.StatusCode, "%s", body)
			require.Empty(t, resp.Header.Get("Mcp-Session-Id"))
		})
	}
	t.Cleanup(func() {
		db, err := sql.Open("sqlite", observerDSN(state))
		require.NoError(t, err)
		defer func() { require.NoError(t, db.Close()) }()
		var count int
		require.NoError(
			t,
			db.QueryRowContext(context.WithoutCancel(t.Context()), `SELECT count(*) FROM orchestrators`).Scan(&count),
		)
		require.Zero(t, count)
	})
}

// TestFailedWriteDoesNotIssueToken checks that a failed SQLite commit cannot issue a token.
func TestFailedWriteDoesNotIssueToken(t *testing.T) {
	t.Parallel()

	// Arrange a deferred constraint that lets the insert succeed but rejects the commit.
	state, cfg := configure(t)
	endpoint, _ := start(t, cfg)
	db := openObserver(t, state)
	_, err := db.ExecContext(t.Context(), `CREATE TABLE test_commit_guard (
		owner_id TEXT REFERENCES orchestrators(id) DEFERRABLE INITIALLY DEFERRED
	)`)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `CREATE TRIGGER reject_init AFTER INSERT ON orchestrators
		BEGIN INSERT INTO test_commit_guard VALUES ('missing-owner'); END`)
	require.NoError(t, err)
	client := connect(t, endpoint)
	defer func() { require.NoError(t, client.Close()) }()

	// Act on the real MCP tool.
	result, err := client.CallTool(t.Context(), initParams())

	// Assert that the public failure retains the original cause and contains no token.
	require.NoError(t, err)
	require.True(t, result.IsError)
	require.Empty(t, result.StructuredContent)
	require.Len(t, result.Content, 1)
	text := result.Content[0].(*mcp.TextContent).Text
	require.Contains(t, text, "commit SQLite write")
	require.Contains(t, text, "FOREIGN KEY constraint failed")
	_, err = db.ExecContext(t.Context(), `DROP TRIGGER reject_init`)
	require.NoError(t, err)
	checkOwner(t, db, initialize(t, client), "orch-1")
}

// configure writes YAML and loads it through the production loader.
func configure(t *testing.T) (string, domainconfig.Config) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "subfleet.yaml")
	const text = "server:\n  port: 0\n  state_dir: state\n  strict_callers: true\n" +
		"callers:\n  default: {}\n  reviewer: {}\n"
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	cfg, err := config.Load(path)
	require.NoError(t, err)
	return filepath.Join(dir, "state"), cfg
}

// start serves on a kernel-assigned loopback port and registers shutdown before returning.
func start(t *testing.T, cfg domainconfig.Config) (string, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	daemon, err := app.New(ctx, cfg)
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- daemon.Serve(ctx) }()
	stop := makeStop(t, cancel, done)
	t.Cleanup(stop)
	return "http://" + daemon.Addr() + "/mcp", stop
}

// makeStop returns a function that stops the daemon and waits for shutdown once.
func makeStop(t *testing.T, cancel context.CancelFunc, done <-chan error) func() {
	t.Helper()
	stopped := false
	return func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(10 * time.Second):
			t.Error("daemon did not stop")
		}
	}
}

// connect performs the MCP handshake with a real SDK client.
func connect(t *testing.T, endpoint string) *mcp.ClientSession {
	t.Helper()
	//nolint:exhaustruct_v5 // The SDK defaults the optional client identity metadata.
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	//nolint:exhaustruct_v5 // Exercise the SDK defaults for the HTTP client, retries and streams.
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: endpoint}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// initParams names the tool, leaving all optional call parameters at their SDK defaults.
func initParams() *mcp.CallToolParams {
	//nolint:exhaustruct_v5 // The init tool has no arguments or optional call settings.
	return &mcp.CallToolParams{Name: "init"}
}

// initialize calls the initialization tool and returns its credential.
func initialize(t *testing.T, session *mcp.ClientSession) string {
	t.Helper()
	result, err := session.CallTool(t.Context(), initParams())
	require.NoError(t, err)
	require.False(t, result.IsError, "%v", result.Content)
	fields, ok := result.StructuredContent.(map[string]any)
	require.True(t, ok)
	token, ok := fields["orchestrator_token"].(string)
	require.True(t, ok)
	require.NotEmpty(t, token)
	return token
}

// openObserver creates a process-independent view of committed SQLite state.
func openObserver(t *testing.T, state string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", observerDSN(state))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db
}

// observerDSN supplies a busy timeout for the independent observer's connection.
func observerDSN(state string) string {
	return "file:" + filepath.Join(state, "subfleet.db") + "?_pragma=busy_timeout(5000)"
}

// checkOwner finds the persisted owner by token verifier and checks the raw token is not stored.
func checkOwner(t *testing.T, db *sql.DB, token, wantID string) {
	t.Helper()
	verifier := fmt.Sprintf("%x", sha256.Sum256([]byte(token)))
	var gotID string
	require.NoError(
		t,
		db.QueryRowContext(t.Context(), `SELECT id FROM orchestrators WHERE token_hash = ?`, verifier).Scan(&gotID),
	)
	require.Equal(t, wantID, gotID)
	var count int
	require.NoError(
		t,
		db.QueryRowContext(t.Context(), `SELECT count(*) FROM orchestrators WHERE token_hash = ?`, token).Scan(&count),
	)
	require.Zero(t, count)
}
