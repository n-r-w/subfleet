package workbench

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// ReviewSelection identifies a project checkout or a visible task origin.
type ReviewSelection struct {
	WorktreePath mo.Option[string] // Canonical live checkout selector.
	TaskID       string            // Owning task for a task review.
	SessionID    mo.Option[string] // Exact member, if selected.
	ProjectKey   mo.Option[string] // Registered owner for a project review.
	WorktreeID   mo.Option[string] // Optional linked project checkout.
}

// newReviewSelection preserves the requested kind even when other identifiers are present.
func newReviewSelection(target web.ReviewTarget) ReviewSelection {
	return ReviewSelection{
		TaskID:       target.TaskID,
		SessionID:    target.SessionID,
		ProjectKey:   mo.TupleToOption(target.ProjectKey, target.Kind == web.TargetKindProject),
		WorktreeID:   target.WorktreeID,
		WorktreePath: target.WorktreePath,
	}
}
