//go:build !integration

package mcp

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestServiceDelegation verifies verification, owner extraction, and progress forwarding for subagent tools.
func TestServiceDelegation(t *testing.T) {
	t.Parallel()

	creds := mcpcontroller.Caller{
		Credentials: delegation.Credentials{
			SessionID: mo.None[string](),
			Token:     "sfo_tok",
		},
		Binding:    mo.None[delegation.ManagedBinding](),
		WaitPolicy: delegation.WaitPolicy{},
	}
	actor := testStandaloneActor()

	t.Run("list subagents", func(t *testing.T) {
		t.Parallel()
		// Arrange verified actor and available subagents.
		m := newTestMocks(t)
		m.orchestrators.EXPECT().VerifyOrchestrator(t.Context(), creds.Credentials).Return(actor, nil)
		m.catalog.EXPECT().ListSubagents(t.Context(), actor).Return([]Subagent{
			{Name: "worker", Description: "Worker role"},
		}, nil)

		// Act by listing subagents.
		got, err := m.service.ListSubagents(t.Context(), creds)

		// Assert mapped subagents.
		require.NoError(t, err)
		assert.Equal(t, []mcpcontroller.Subagent{{Name: "worker", Description: "Worker role"}}, got)
	})

	t.Run("start send stop status", func(t *testing.T) {
		t.Parallel()
		// Arrange verified actor for start, send, stop, and status calls.
		m := newTestMocks(t)
		startReq := mcpcontroller.StartRequest{
			Agent:       "worker",
			CWD:         "/workspace",
			Description: "Task",
			Prompt:      "Do it",
		}
		m.orchestrators.EXPECT().VerifyOrchestrator(t.Context(), creds.Credentials).Return(actor, nil).Times(4)
		m.calls.EXPECT().BeginCall(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Cond(func(call Invocation) bool {
			return call.Tool == delegation.Start || call.Tool == delegation.Send
		})).Times(2)
		m.calls.EXPECT().BeginCall(gomock.Any(), gomock.Any(), gomock.Any(), Invocation{
			Tool:     delegation.Stop,
			LocalIDs: []string{"local-1"},
			Timeout:  0,
		})
		m.calls.EXPECT().FinishCall(gomock.Any(), gomock.Any(), CallCompletion{
			Wait:       mo.None[WaitResult](),
			Canceled:   false,
			Diagnostic: "",
		}).Times(3)
		m.signals.EXPECT().CallCommitted("orch-1").Times(6)
		verified := gomock.Cond(func(c SessionCall) bool { return c.Owner == "orch-1" && c.ID.OrEmpty() != "" })
		m.sessions.EXPECT().Start(gomock.Any(), verified, actor, StartRequest(startReq)).Return("local-1", nil)
		m.sessions.EXPECT().Send(gomock.Any(), verified, "local-1", "follow-up").Return(nil)
		m.sessions.EXPECT().Stop(t.Context(), "orch-1", "local-1").Return(execution.Stopped, nil)
		turnState := execution.State{
			StoppedBy:     mo.None[string](),
			CandidateStop: mo.None[string](),
			ID:            "sf-1",
			Status:        execution.Idle,
			Version: execution.Version{
				Revision:  1,
				AttemptID: 1,
			},
			Attempt:      execution.Acknowledged,
			LastSeq:      1,
			HasRuntime:   false,
			Outcome:      mo.None[execution.Outcome](),
			Response:     mo.None[string](),
			Failure:      mo.None[execution.FailureError](),
			ContextUsage: mo.None[execution.ContextUsage](),
			SessionUsage: mo.None[execution.SessionUsage](),
		}
		views := []delegation.View{{
			Delivered:          false,
			CandidateDelivered: false,
			ResultAttempt:      mo.None[int64](),

			State:       turnState,
			LocalID:     "local-1",
			Agent:       "worker",
			Description: "Task",
		}}
		m.status.EXPECT().Status(t.Context(), "orch-1", "local-1").Return(views, nil)

		// Act across delegation methods.
		id, err := m.service.StartSubagent(t.Context(), creds, startReq)
		require.NoError(t, err)
		assert.Equal(t, "local-1", id)

		require.NoError(t, m.service.SendSubagent(t.Context(), creds, "local-1", "follow-up"))

		outcome, err := m.service.StopSubagent(t.Context(), creds, "local-1")
		require.NoError(t, err)
		assert.Equal(t, execution.Stopped, outcome)

		gotViews, err := m.service.SubagentStatus(t.Context(), creds, "local-1")
		require.NoError(t, err)
		assert.Equal(t, views, gotViews)
	})

	t.Run("over-limit wait does not start a journal entry", func(t *testing.T) {
		t.Parallel()
		// Arrange a verified managed caller with a finite observation window.
		m := newTestMocks(t)
		caller := mcpcontroller.Caller{
			Credentials: delegation.Credentials{
				SessionID: mo.None[string](),
				Token:     managedMarker,
			},
			Binding: mo.Some(delegation.ManagedBinding{
				Owner:             "orch-1",
				Epoch:             1,
				AutomaticDelivery: false,
			}),
			WaitPolicy: delegation.NewWaitPolicy(mo.Some(150 * time.Second)),
		}

		// Act by requesting just over the host ceiling.
		_, err := m.service.WaitSubagents(t.Context(), caller, mcpcontroller.WaitRequest{
			LocalIDs: []string{"local-1"},
			Timeout:  mo.Some(150*time.Second + time.Nanosecond),
		}, nil)

		// Assert the policy rejection without a journal or status call.
		require.ErrorIs(t, err, delegation.WaitTimeoutError{Policy: caller.WaitPolicy})
	})

	t.Run("delegated wait tightens the caller policy before journaling", func(t *testing.T) {
		t.Parallel()
		const roleCeiling = 300 * time.Second
		for _, tc := range []struct {
			name          string
			callerCeiling time.Duration
			requested     mo.Option[time.Duration]
			want          time.Duration
			wantRejection bool
		}{
			{"role ceiling rejects", 600 * time.Second, mo.Some(301 * time.Second), roleCeiling, true},
			{"caller ceiling still applies", 150 * time.Second, mo.Some(151 * time.Second), 150 * time.Second, true},
			{"omission uses tighter ceiling", 600 * time.Second, mo.None[time.Duration](), roleCeiling, false},
			{"accepts explicit ceiling", 600 * time.Second, mo.Some(roleCeiling), roleCeiling, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				// Arrange a verified delegated role with a catalog ceiling and a separate caller policy.
				m := newTestMocks(t)
				delegated := actor
				delegated.Agent = "coder"
				delegated.SessionID = mo.Some("sf-2")
				caller := creds
				caller.Credentials.SessionID = delegated.SessionID
				caller.WaitPolicy = delegation.NewWaitPolicy(mo.Some(tc.callerCeiling))
				req := mcpcontroller.WaitRequest{
					LocalIDs: []string{"local-1"},
					Timeout:  tc.requested,
				}
				m.orchestrators.EXPECT().VerifyOrchestrator(t.Context(), caller.Credentials).Return(delegated, nil)
				m.catalog.EXPECT().WaitPolicy(delegated).Return(delegation.NewWaitPolicy(mo.Some(roleCeiling)))
				owner := delegated.OrchestratorID.OrEmpty()
				waited := WaitResult{
					Results:          nil,
					InactiveLocalIDs: req.LocalIDs,
					TimedOut:         false,
				}
				if !tc.wantRejection {
					m.calls.EXPECT().BeginCall(t.Context(), CallOwner{
						Owner: owner,
						Epoch: mo.None[int64](),
					},
						gomock.Any(), Invocation{
							Tool:     delegation.Wait,
							LocalIDs: req.LocalIDs,
							Timeout:  tc.want,
						})
					m.status.EXPECT().Wait(t.Context(), owner, WaitRequest{
						LocalIDs: req.LocalIDs,
						Timeout:  tc.want,
					}, nil).
						Return(waited, nil)
					m.calls.EXPECT().FinishCall(gomock.Any(), gomock.Any(), CallCompletion{
						Wait:       mo.Some(waited),
						Canceled:   false,
						Diagnostic: "",
					})
					m.signals.EXPECT().CallCommitted(owner).Times(2)
				}

				// Act by waiting on an owned child with the specified timeout or omission.
				got, err := m.service.WaitSubagents(t.Context(), caller, req, nil)

				// Assert rejection without a journal or wait, or delivery with the resolved timeout.
				if tc.wantRejection {
					require.ErrorIs(t, err, delegation.WaitTimeoutError{
						Policy: delegation.NewWaitPolicy(mo.Some(tc.want)),
					})
					return
				}
				require.NoError(t, err)
				require.Equal(t, mcpcontroller.WaitResult(waited), got)
			})
		}
	})

	t.Run("automatic wait journals private observation", func(t *testing.T) {
		t.Parallel()
		// Arrange a verified automatic caller and the normal owned-session wait contract.
		m := newTestMocks(t)
		caller := creds
		caller.Credentials.Token = managedMarker
		binding := delegation.ManagedBinding{
			Owner:             "orch-1",
			Epoch:             1,
			AutomaticDelivery: true,
		}
		caller.Binding = mo.Some(binding)
		want := WaitResult{
			Results:          nil,
			InactiveLocalIDs: []string{"local-1"},
			TimedOut:         false,
		}
		req := mcpcontroller.WaitRequest{
			LocalIDs: want.InactiveLocalIDs,
			Timeout:  mo.Some(time.Second),
		}
		m.sessions.EXPECT().FlushManagedOutput(t.Context(), binding).Return(nil)
		m.calls.EXPECT().BeginCall(t.Context(), CallOwner{
			Owner: binding.Owner,
			Epoch: mo.Some(binding.Epoch),
		},
			gomock.Any(), Invocation{
				Tool:     delegation.AutomaticWait,
				LocalIDs: req.LocalIDs,
				Timeout:  time.Second,
			})
		m.status.EXPECT().Wait(t.Context(), binding.Owner, WaitRequest{
			LocalIDs: req.LocalIDs,
			Timeout:  time.Second,
		}, nil).Return(want, nil)
		m.calls.EXPECT().FinishCall(gomock.Any(), gomock.Any(), CallCompletion{
			Wait:       mo.Some(want),
			Canceled:   false,
			Diagnostic: "",
		})
		m.signals.EXPECT().CallCommitted(binding.Owner).Times(2)
		// Act through the same wait use case as a manual caller.
		got, err := m.service.WaitSubagents(t.Context(), caller, req, nil)
		// Assert normal delivery with private journal attribution.
		require.NoError(t, err)
		require.Equal(t, mcpcontroller.WaitResult(want), got)
	})

	t.Run("wait subagents translates progress callback", func(t *testing.T) {
		t.Parallel()
		// Arrange verified actor and a wait call that emits progress.
		m := newTestMocks(t)
		req := mcpcontroller.WaitRequest{
			LocalIDs: []string{"local-1"},
			Timeout:  mo.None[time.Duration](),
		}
		m.orchestrators.EXPECT().VerifyOrchestrator(t.Context(), creds.Credentials).Return(actor, nil)
		var invocationID string
		m.calls.EXPECT().BeginCall(gomock.Any(), gomock.Any(), gomock.Any(), Invocation{
			Tool:     delegation.Wait,
			LocalIDs: req.LocalIDs,
			Timeout:  30 * time.Minute,
		}).
			Do(func(_ context.Context, _ CallOwner, id string, _ Invocation) { invocationID = id })
		m.calls.EXPECT().FinishCall(gomock.Any(), gomock.Cond(func(id string) bool {
			return id != "" && id == invocationID
		}), gomock.Cond(func(completion CallCompletion) bool {
			return completion.Wait.IsSome() && !completion.Canceled && completion.Diagnostic == ""
		}))
		m.signals.EXPECT().CallCommitted("orch-1").Times(2)
		m.status.EXPECT().Wait(gomock.Any(), "orch-1", WaitRequest{
			LocalIDs: req.LocalIDs,
			Timeout:  30 * time.Minute,
		}, gomock.Not(gomock.Nil())).
			DoAndReturn(func(
				ctx context.Context,
				_ string,
				_ WaitRequest,
				onProgress func(context.Context, WaitProgress),
			) (WaitResult, error) {
				onProgress(ctx, WaitProgress{
					Settled: 1,
					Total:   2,
				})
				turnState := execution.State{
					StoppedBy:     mo.None[string](),
					CandidateStop: mo.None[string](),
					ID:            "sf-1",
					Status:        execution.Idle,
					Version: execution.Version{
						Revision:  1,
						AttemptID: 1,
					},
					Attempt:      execution.Acknowledged,
					LastSeq:      1,
					HasRuntime:   false,
					Outcome:      mo.None[execution.Outcome](),
					Response:     mo.None[string](),
					Failure:      mo.None[execution.FailureError](),
					ContextUsage: mo.None[execution.ContextUsage](),
					SessionUsage: mo.None[execution.SessionUsage](),
				}
				return WaitResult{
					InactiveLocalIDs: nil,
					TimedOut:         false,
					Results: []delegation.View{{
						Delivered:          false,
						CandidateDelivered: false,
						ResultAttempt:      mo.None[int64](),

						State:       turnState,
						LocalID:     "local-1",
						Agent:       "worker",
						Description: "Task",
					}},
				}, nil
			})

		// Act by waiting with a progress callback.
		var updates []mcpcontroller.WaitProgress
		res, err := m.service.WaitSubagents(
			t.Context(),
			creds,
			req,
			func(_ context.Context, p mcpcontroller.WaitProgress) {
				updates = append(updates, p)
			},
		)

		// Assert progress forwarding and result mapping.
		require.NoError(t, err)
		assert.Equal(t, []mcpcontroller.WaitProgress{{Settled: 1, Total: 2}}, updates)
		assert.False(t, res.TimedOut)
		require.Len(t, res.Results, 1)
		assert.Equal(t, "local-1", res.Results[0].LocalID)
	})

	t.Run("wait journals cancellation separately from failure", func(t *testing.T) {
		t.Parallel()
		shutdown := errors.New("shutdown requested")
		peerCanceled := fmt.Errorf("peer canceled request: %w", context.Canceled)
		for _, tc := range []struct {
			name       string
			failure    error
			cancelWith error
			diagnostic error
			canceled   bool
		}{
			{
				name:       "MCP peer cancellation",
				failure:    context.Canceled,
				cancelWith: peerCanceled,
				diagnostic: nil,
				canceled:   true,
			},
			{
				name:       "wrapped start rejection",
				failure:    delegation.StartOutcomeUnknown.WithCause(context.Canceled),
				cancelWith: peerCanceled,
				diagnostic: context.Canceled,
				canceled:   false,
			},
			{
				name: "typed execution failure",
				failure: execution.FailureError{
					Code:           "",
					Cause:          context.Canceled,
					Uncertain:      true,
					MayHaveEffects: true,
				},
				cancelWith: context.Canceled,
				diagnostic: context.Canceled,
				canceled:   false,
			},
			{
				name:       "joined error",
				failure:    errors.Join(errors.New("write failed"), context.Canceled),
				cancelWith: context.Canceled,
				diagnostic: nil,
				canceled:   false,
			},
			{
				name:       "daemon shutdown",
				failure:    context.Canceled,
				cancelWith: shutdown,
				diagnostic: shutdown,
				canceled:   false,
			},
			{
				name:       "cancellation without a canceled request",
				failure:    context.Canceled,
				cancelWith: nil,
				diagnostic: context.Canceled,
				canceled:   false,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				// Arrange a verified wait with separate operation and request causes.
				ctx, cancel := context.WithCancelCause(t.Context())
				defer cancel(nil)
				m := newTestMocks(t)
				req := mcpcontroller.WaitRequest{
					LocalIDs: []string{"local-1"},
					Timeout:  mo.Some(time.Second),
				}
				m.orchestrators.EXPECT().VerifyOrchestrator(ctx, creds.Credentials).Return(actor, nil)
				m.calls.EXPECT().BeginCall(ctx, gomock.Any(), gomock.Any(), gomock.Any())
				m.status.EXPECT().Wait(ctx, "orch-1", WaitRequest{
					LocalIDs: req.LocalIDs,
					Timeout:  time.Second,
				}, gomock.Nil()).DoAndReturn(
					func(_ context.Context, _ string, _ WaitRequest, _ func(context.Context, WaitProgress)) (WaitResult, error) {
						if tc.cancelWith != nil {
							cancel(tc.cancelWith)
						}
						return WaitResult{}, tc.failure
					},
				)
				var diagnostic string
				if !tc.canceled {
					want := tc.diagnostic
					if want == nil {
						want = tc.failure
					}
					diagnostic = want.Error()
				}
				m.calls.EXPECT().FinishCall(gomock.Cond(func(ctx context.Context) bool { return ctx.Err() == nil }),
					gomock.Any(), CallCompletion{
						Wait:       mo.None[WaitResult](),
						Canceled:   tc.canceled,
						Diagnostic: diagnostic,
					})
				m.signals.EXPECT().CallCommitted("orch-1").Times(2)

				// Act by waiting until the injected failure.
				_, err := m.service.WaitSubagents(ctx, creds, req, nil)

				// Assert journaling distinguishes cancellation without changing the tool error.
				require.ErrorIs(t, err, tc.failure)
			})
		}
	})

	t.Run("verification failure stops delegation", func(t *testing.T) {
		t.Parallel()
		// Arrange a credential rejection.
		m := newTestMocks(t)
		rejected := delegation.InvalidOrchestratorToken.WithDiagnostic("bad token")
		m.orchestrators.EXPECT().
			VerifyOrchestrator(t.Context(), creds.Credentials).
			Return(delegation.Identity{}, rejected)

		// Act by attempting to start a subagent.
		_, err := m.service.StartSubagent(t.Context(), creds, mcpcontroller.StartRequest{})

		// Assert that the rejection is returned immediately.
		require.ErrorIs(t, err, rejected)
	})
}
