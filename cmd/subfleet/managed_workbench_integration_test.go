//go:build integration

package main

import (
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/testutil/sqliteseed"
)

const (
	// managedOperationTimeout bounds each startup, HTTP exchange or stream observation.
	managedOperationTimeout = 10 * time.Second
	// managedScenarioTimeout is the outer watchdog for scenarios with several transitions and restarts.
	managedScenarioTimeout = 45 * time.Second
)

// stateSeed supplies migrated state without being initialized in CLI or peer child processes.
var stateSeed sqliteseed.Shared

// TestMain keeps package state alive through all test and fixture lifetimes.
func TestMain(m *testing.M) { os.Exit(stateSeed.Run(m)) }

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
