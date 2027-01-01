//go:build integration

package execution_test

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/live"
)

// TestStopBufferedCommand checks persisted command and member outcomes when Stop wins the select.
func TestStopBufferedCommand(t *testing.T) {
	t.Parallel()
	const refusal = "extension refused command"
	for _, tc := range []struct {
		name                                   string
		result                                 error
		command, member, diagnostic, stoppedBy string
	}{
		{"handled", nil, chat.Done, branch.Completed, "", ""},
		{"refused", uc.RefusalError{Cause: errors.New(refusal)}, chat.Failed, branch.Failed, refusal, ""},
		{"transport", errors.New("connection lost"), chat.Uncertain, branch.Stopped, "", branch.User},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a managed conversation with real command and Stop storage.
			ctx := t.Context()
			db, err := sqlite.New(ctx, t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			repo, reads, signals := store.New(db, nil), inspection.New(db.Reader), live.New()
			s := uc.New(repo, reads, nil, nil, nil, signals, nil)
			var services uc.ManagedServices
			services.Store, services.Stops, services.Signals = repo, repo, signals
			s.ConfigureManaged(services)
			create := chat.Intent{
				ID:     "open",
				Kind:   chat.Create,
				Target: "",
				Digest: "create",
			}
			cwd := t.TempDir()
			opened, err := repo.ReserveChat(ctx, create, uc.Reservation{
				Configuration: "Review",
				Settings:      uc.ManagedSettings{},
				Run:           mo.None[workflow.Run](),
				Origin: delegation.Origin{
					Initiator:    config.Orchestrator,
					CWD:          cwd,
					PhysicalCWD:  cwd,
					GitCommonDir: mo.None[string](),
				},
				Project: workspace.Project{
					MemoryExcluded: false,
					Key:            projectid.Key("", cwd),
					Name:           "Review",
					RootPath:       cwd,
					GitCommonDir:   mo.None[string](),
					Explicit:       true,
					DisplayName:    mo.None[string](),
					SetupScript:    mo.None[string](),
					CreatedAtMs:    0,
					UpdatedAtMs:    0,
				},
				WorktreeID: mo.None[string](),
			}, "verifier")
			require.NoError(t, err)
			command := chat.Intent{
				ID:     "command",
				Kind:   chat.Native,
				Target: opened.Receipt.TaskID,
				Digest: "command",
			}
			stop := chat.Intent{
				ID:     "stop",
				Kind:   branch.Stop,
				Target: opened.Receipt.TaskID,
				Digest: "stop",
			}

			// Act with a completed worker job that the actor has not picked up yet.
			uc.StopWithBufferedCommand(t, s, opened.Receipt, command, stop, tc.result)

			// Assert the command receipt and the Stop member agree on definitive replies only.
			_, receipt, err := reads.ReadReceipt(ctx, command.ID)
			require.NoError(t, err)
			require.Equal(t, tc.command, receipt.Disposition)
			_, progress, err := reads.ReadReceipt(ctx, stop.ID)
			require.NoError(t, err)
			require.Len(t, progress.Members, 1)
			member := progress.Members[0]
			require.Equal(t, tc.member, member.Disposition)
			require.Equal(t, mo.EmptyableToOption(tc.stoppedBy), member.StoppedBy)
			require.Equal(t, mo.EmptyableToOption(tc.diagnostic), member.Diagnostic)
			if tc.command != chat.Uncertain {
				require.Equal(t, tc.diagnostic, receipt.Diagnostic)
			}
		})
	}
}
