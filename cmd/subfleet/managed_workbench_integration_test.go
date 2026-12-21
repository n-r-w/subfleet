//go:build integration

package main

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
)

const (
	// managedOperationTimeout bounds each startup, HTTP exchange or stream observation.
	managedOperationTimeout = 10 * time.Second
	// managedScenarioTimeout is the outer watchdog for scenarios with several transitions and restarts.
	managedScenarioTimeout = 45 * time.Second
)

// managedStateSeed migrates once before parallel cases take isolated copies of the closed database.
func managedStateSeed(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), managedOperationTimeout)
	defer cancel()
	db, err := sqlite.New(ctx, dir)
	require.NoError(t, err)
	require.NoError(t, db.Close())
	return dir
}

// managedOperatorClient grants each request a fresh budget within the caller's scenario context.
func managedOperatorClient(endpoint string, opts ...operator.ClientOption) (*operator.ClientWithResponses, error) {
	opts = append(opts, operator.WithHTTPClient(&http.Client{
		Transport:     nil,
		CheckRedirect: nil,
		Jar:           nil,
		Timeout:       managedOperationTimeout,
	}))
	return operator.NewClientWithResponses(endpoint, opts...)
}
