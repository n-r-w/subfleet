package chat

import (
	"errors"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// Steering mutation kinds identify receipts distinct from the original submission.
const (
	SteerHold     = "steer_hold"
	SteerSave     = "steer_save"
	SteerCancel   = "steer_cancel"
	SteerWithdraw = "steer_withdraw"
	Withdrawn     = "withdrawn"
)

// ErrCorrectionUnavailable reports that a mutation no longer matches an editable correction.
var ErrCorrectionUnavailable = errors.New("correction changed or is no longer available for this action")

// Correction describes a saved input for an original ordinary reply.
type Correction struct {
	// Action contains the saved body and original target passed into driver preflight.
	Action
	// EditOwner identifies the editor holding this correction, if any.
	EditOwner string
	// EditRevision advances when ownership or editable content changes.
	EditRevision int64
	// WriteAuthorized records that a native write can no longer be ruled out.
	WriteAuthorized bool
	// Disposition records admission or the terminal outcome.
	Disposition string
	// Diagnostic explains the terminal outcome, if any.
	Diagnostic string
}

// CanEdit permits an edit or explicit takeover of the saved version before authorization.
func (c Correction) CanEdit(s State) bool {
	return s.correctionTarget() && c.AttemptID == s.Version.AttemptID && c.Disposition == Admitted && !c.WriteAuthorized
}

// CanWithdraw permits withdrawal only when no editor owns the correction.
func (c Correction) CanWithdraw(s State) bool { return c.CanEdit(s) && c.EditOwner == "" }

// CanPreflight reports whether the selected head is ready for validation against live capabilities.
func (c Correction) CanPreflight(s State) bool {
	return c.CanWithdraw(s) && s.Delivery == execution.Acknowledged
}

// Validate checks the entire correction against the confirmed current reply settings.
func (c Correction) Validate(s State) error {
	if err := s.ImageBudget(true).Check(len(c.Images)); err != nil {
		return err
	}
	return s.CheckPrompts([]Message{{Binding: c.Binding, Images: c.Images, ID: 0, Revision: 0, Text: c.Text}})
}

// Mutate applies a revision-fenced edit against the saved correction, never against a provisional copy.
func (c Correction) Mutate(s State, kind string, req Request) (Correction, error) {
	if !c.CanEdit(s) || c.EditRevision != req.Revision || req.CorrectionID != c.ID {
		return c, ErrCorrectionUnavailable
	}
	next := c
	switch kind {
	case SteerHold:
		if strings.TrimSpace(req.EditOwner) == "" {
			return c, ErrCorrectionUnavailable
		}
		next.EditOwner = req.EditOwner
	case SteerSave, SteerCancel:
		if c.EditOwner == "" || c.EditOwner != req.EditOwner {
			return c, ErrCorrectionUnavailable
		}
		if kind == SteerSave {
			var err error
			next, err = c.replacement(s, req)
			if err != nil {
				return c, err
			}
		}
		next.EditOwner = ""
	case SteerWithdraw:
		if !c.CanWithdraw(s) {
			return c, ErrCorrectionUnavailable
		}
		next.Disposition = Withdrawn
		next.Text, next.Images, next.Binding = "", nil, mo.None[PromptBinding]()
	default:
		return c, ErrUnavailable
	}
	next.EditRevision++
	return next, nil
}

// replacement preserves a retained invocation and validates the whole saved body before releasing its hold.
func (c Correction) replacement(s State, req Request) (Correction, error) {
	if req.Binding.IsNone() && c.Binding.IsSome() && c.Binding.OrEmpty().matches(req.Text) {
		req.Binding = c.Binding
	}
	if !s.BindPrompt(Steer, &req) {
		return c, ErrStalePrompt
	}
	images, _, err := resolveImageParts(c.Images, req.Images)
	if err != nil {
		return c, err
	}
	c.Text, c.Images, c.Binding = req.Text, images, req.Binding
	return c, c.Validate(s)
}

// FinalizeDelivery classifies terminal input without undoing proof already received.
func FinalizeDelivery(delivery execution.Attempt, stopped, refused bool) execution.Attempt {
	switch delivery {
	case execution.Acknowledged, execution.Refused, execution.Canceled, execution.Uncertain:
		return delivery
	case execution.Preparing:
		if stopped {
			return execution.Canceled
		}
	case execution.Dispatching, execution.Queued:
		if !refused {
			return execution.Uncertain
		}
	}
	return execution.Refused
}

// OrdinaryException classifies a terminal ordinary attempt, or returns empty if there is no exception.
func OrdinaryException(delivery execution.Attempt) string {
	switch delivery {
	case execution.Refused:
		return NotDelivered
	case execution.Canceled:
		return Canceled
	case execution.Uncertain:
		return Uncertain
	case execution.Preparing, execution.Dispatching, execution.Queued, execution.Acknowledged:
		return ""
	}
	return ""
}

// Delivery exception statuses distinguish refusal and cancellation from an uncertain write.
const (
	NotDelivered = "not_delivered"
	Canceled     = "canceled"
)

// CorrectionException classifies a terminal correction, or returns empty if there is no exception.
func CorrectionException(disposition string) string {
	switch disposition {
	case Failed:
		return NotDelivered
	case Uncertain:
		return Uncertain
	default:
		return ""
	}
}

// CanExpireCorrection allows closure to settle unwritten corrections and drain to settle all remaining ones.
func CanExpireCorrection(drained, closed, authorized bool) bool {
	return drained || closed && !authorized
}

// expiredCorrection diagnoses non-delivery after the original reply's native target ends.
const expiredCorrection = "original reply ended before correction delivery was confirmed"

// CorrectionExpiryDiagnostic preserves a recorded cause or explains why confirmation was lost.
func CorrectionExpiryDiagnostic(cause string) string {
	if cause == "" {
		return expiredCorrection
	}
	return cause
}

// ExpireCorrection maps the write fence to the same terminal input distinctions as ordinary delivery.
func ExpireCorrection(authorized bool) string {
	delivery := execution.Preparing
	if authorized {
		delivery = execution.Dispatching
	}
	if FinalizeDelivery(delivery, false, false) == execution.Uncertain {
		return Uncertain
	}
	return Failed
}
