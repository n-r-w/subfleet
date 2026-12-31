//go:build integration

package launch

import (
	"context"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestSavedWorkspaceMode distinguishes managed chat policy from explicit delegated restrictions.
func TestSavedWorkspaceMode(t *testing.T) {
	t.Parallel()
	// Arrange a snapshot valid for either kind of session.
	saved := Snapshot{
		Executable:   "codex",
		ExtraArgs:    nil,
		Env:          nil,
		Mode:         WorkspaceWrite,
		Model:        "",
		Effort:       "",
		Instructions: "",
	}
	open := executionuc.ManagedOpen{
		LaunchOverride: mo.None[chat.Selection](),
		Request:        executionuc.LaunchRequest{},
		DaemonURL:      "http://127.0.0.1:7338",
		Proof:          "proof",
		RetryProof:     nil,
		Guidance:       "guidance",
		ListedTools:    func(context.Context) ([]string, error) { return nil, nil },
	}

	// Act on the same saved mode with and without a managed binding.
	managed, err := NewPlan(saved, mo.Some(open))
	require.NoError(t, err)
	delegated, err := NewPlan(saved, mo.None[executionuc.ManagedOpen]())
	require.NoError(t, err)

	// Assert only the managed session gets unrestricted access.
	require.Equal(t, FullAccess, managed.Mode)
	require.Equal(t, WorkspaceWrite, delegated.Mode)
}
