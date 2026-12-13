package workflow

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
)

// recentLimit bounds the process-local view of workflow failures.
const recentLimit = 20

// Operator diagnostics identify the failed operation without recording request text.
const (
	opVerify          = "verify session"
	opSearchDirectory = "resolve search directory"
	opFind            = "find"
	opRead            = "read run"
	opFollowUp        = "follow-up"
	opStartDirectory  = "resolve start directory"
	opGit             = "resolve Git directory"
	opActivate        = "activate"
	opRetry           = "read start"
	opSave            = "save"
)

// refused adds current state only after the owner has been established.
func refused(reason error, current mo.Option[workflow.Run]) error {
	return mcp.WorkflowError{
		Reason:  reason,
		Cause:   nil,
		Current: current,
	}
}

// deny rejects a request without disclosing any run.
func deny(reason error) error { return refused(reason, mo.None[workflow.Run]()) }

// ReportIdentityFailure records a storage failure before any ownership was established.
func (s *Service) ReportIdentityFailure(ctx context.Context, cause error) error {
	return s.failure(ctx, opVerify, session.Identity{}, "", cause, mcp.ErrWorkflowAccess)
}

// failure reports the original cause once and identifies the failed operation for the caller.
func (s *Service) failure(
	ctx context.Context,
	op string,
	actor session.Identity,
	id string,
	cause, reason error,
) error {
	origin := actor.Origin
	if actor.SessionID.IsNone() {
		origin.Initiator = actor.Agent
	}
	s.ReportWorkflowFailure(ctx, op, origin, actor.SessionID, id, cause)
	return mcp.WorkflowError{
		Cause:   cause,
		Reason:  reason,
		Current: mo.None[workflow.Run](),
	}
}

// ReportWorkflowFailure keeps scoped diagnostics available even if the operation could not commit.
func (s *Service) ReportWorkflowFailure(
	ctx context.Context,
	op string,
	origin session.Origin,
	sessionID mo.Option[string],
	id string,
	cause error,
) {
	s.mu.Lock()
	failure := operator.WorkflowFailure{
		Operation:  op,
		OccurredAt: time.Now().UTC(),
		Origin:     origin,
		SessionID:  sessionID,
		RunID:      mo.EmptyableToOption(id),
		Message:    session.MaskBearers(cause.Error()),
	}
	if len(s.failures) == recentLimit {
		s.failures = slices.Delete(s.failures, 0, 1)
	}
	s.failures = append(s.failures, failure)
	s.mu.Unlock()
	const failed = "workflow operation failed"
	slog.ErrorContext(
		ctx,
		failed,
		"operation",
		op,
		"initiator",
		origin.Initiator,
		"physical_cwd",
		session.MaskBearers(origin.PhysicalCWD),
		"session_id",
		sessionID.OrEmpty(),
		"run_id",
		id,
		"error",
		failure.Message,
	)
}

// RecentFailures returns the newest runtime failures first.
func (s *Service) RecentFailures() []operator.WorkflowFailure {
	s.mu.Lock()
	defer s.mu.Unlock()
	failures := slices.Clone(s.failures)
	slices.Reverse(failures)
	return failures
}
