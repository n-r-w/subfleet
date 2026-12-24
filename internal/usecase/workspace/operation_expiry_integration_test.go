//go:build integration

package workspace

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestOperationOutputTimerEvictsWithoutPolling checks active eviction independent of a later API call.
func TestOperationOutputTimerEvictsWithoutPolling(t *testing.T) {
	t.Parallel()
	// Arrange a real temporary log directory and exercise the operation timer with synthetic time.
	output := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		const ttl = time.Minute
		s := New(Options{
			StorageRoot:          "",
			TempOpsDir:           output,
			AgentScratchPatterns: nil,
			Now:                  time.Now,
			OperationTTL:         ttl,
		},
			nil, nil, nil, nil, nil, nil)
		const id = "terminal"
		logPath := filepath.Join(output, id+operationLogSuffix)
		require.NoError(t, os.WriteFile(logPath, []byte("output"), 0o600))
		op := &provision{
			request: ProvisionRequest{
				OperationID:       id,
				ProjectKey:        "",
				ProjectPath:       "",
				BaseRef:           "",
				BranchName:        "",
				CheckoutDirectly:  false,
				RunSetupScript:    mo.None[bool](),
				FetchBeforeCreate: false,
			},
			value: ProvisionOperation{
				ID:            id,
				Phase:         workspace.ProvisionPhaseSetup,
				Worktree:      mo.None[workspace.Worktree](),
				Err:           nil,
				OutputBytes:   0,
				OutputPreview: "",
			},
			cancel:   nil,
			admitted: nil,
			admitErr: nil,
			ended:    time.Time{},
		}
		s.operations[id] = op

		// Act by completing the operation and advance the synthetic clock past its retention period.
		s.completeOperation(op, workspace.ProvisionPhaseReady, mo.None[workspace.Worktree](),
			SetupScriptResult{
				OutputBytes:   6,
				OutputPreview: "output",
			}, nil)
		time.Sleep(ttl)
		synctest.Wait()

		// Assert the timer removed the file before any lookup can trigger lazy eviction.
		require.NoFileExists(t, logPath)
		_, err := s.GetOperation(t.Context(), id)
		require.ErrorIs(t, err, workspace.ErrOperationNotFound)
	})
}
