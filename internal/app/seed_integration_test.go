//go:build integration

package app

import (
	"os"
	"testing"

	"github.com/n-r-w/subfleet/internal/testutil/sqliteseed"
)

// stateSeed supplies each fresh integration daemon with private, migrated state.
var stateSeed sqliteseed.Shared

// TestMain keeps the seed alive until all integration scenarios finish.
func TestMain(m *testing.M) { os.Exit(stateSeed.Run(m)) }
