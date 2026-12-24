//go:build !integration

package workspace

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestOperationOutputTimerEvictsWithoutPolling checks active eviction independent of a later API call.
func TestOperationOutputTimerEvictsWithoutPolling(t *testing.T) {
	t.Parallel()
	// Arrange a terminal operation and observe its output eviction with synthetic time.
	synctest.Test(t, func(t *testing.T) {
		const ttl = time.Minute
		output := NewMockOperationOutputs(gomock.NewController(t))
		s := New(Options{
			StorageRoot:          "",
			AgentScratchPatterns: nil,
			Now:                  time.Now,
			OperationTTL:         ttl,
		},
			nil, nil, nil, output, nil, nil, nil)
		const id = "terminal"
		removed := make(chan struct{})
		output.EXPECT().Remove(id).DoAndReturn(func(string) error {
			close(removed)
			return nil
		})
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
			eviction: nil,
		}
		s.operations[id] = op

		// Act by completing the operation and advance the synthetic clock past its retention period.
		s.completeOperation(op, workspace.ProvisionPhaseReady, mo.None[workspace.Worktree](),
			OperationOutput{
				OutputBytes:   6,
				OutputPreview: "output",
			}, nil)
		time.Sleep(ttl)
		synctest.Wait()

		// Assert the timer removed the file before any lookup can trigger lazy eviction.
		select {
		case <-removed:
		default:
			t.Fatal("terminal output was not evicted")
		}
		_, err := s.GetOperation(t.Context(), id)
		require.ErrorIs(t, err, workspace.ErrOperationNotFound)
	})
}
