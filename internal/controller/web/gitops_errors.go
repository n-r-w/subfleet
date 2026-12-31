package web

import (
	"encoding/json/v2"
	"errors"
	"net/http"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// gitErrorResponse serves the shared TypeSpec Git error response for every operation.
type gitErrorResponse struct {
	status int                // HTTP status from the declared failure contract.
	body   webapi.WebGitError // Machine-readable classification and original diagnostic.
}

// The shared error response is accepted by every generated Git route.
var (
	_ webapi.GitCheckoutResponseObject               = (*gitErrorResponse)(nil)
	_ webapi.GitCommitResponseObject                 = (*gitErrorResponse)(nil)
	_ webapi.GitCreateReviewResponseObject           = (*gitErrorResponse)(nil)
	_ webapi.GitDeleteUntrackedResponseObject        = (*gitErrorResponse)(nil)
	_ webapi.GitDiscardResponseObject                = (*gitErrorResponse)(nil)
	_ webapi.GitDraftCommitResponseObject            = (*gitErrorResponse)(nil)
	_ webapi.GitDraftReviewResponseObject            = (*gitErrorResponse)(nil)
	_ webapi.GitFetchResponseObject                  = (*gitErrorResponse)(nil)
	_ webapi.GitPullResponseObject                   = (*gitErrorResponse)(nil)
	_ webapi.GitPushResponseObject                   = (*gitErrorResponse)(nil)
	_ webapi.GitReviewStatusResponseObject           = (*gitErrorResponse)(nil)
	_ webapi.GitStageResponseObject                  = (*gitErrorResponse)(nil)
	_ webapi.GitUnstageResponseObject                = (*gitErrorResponse)(nil)
	_ webapi.GitWritingBackendsResponseObject        = (*gitErrorResponse)(nil)
	_ webapi.ProjectGitStageResponseObject           = (*gitErrorResponse)(nil)
	_ webapi.ProjectGitUnstageResponseObject         = (*gitErrorResponse)(nil)
	_ webapi.ProjectGitDiscardResponseObject         = (*gitErrorResponse)(nil)
	_ webapi.ProjectGitDeleteUntrackedResponseObject = (*gitErrorResponse)(nil)
	_ webapi.ProjectGitCommitResponseObject          = (*gitErrorResponse)(nil)
	_ webapi.ProjectGitPushResponseObject            = (*gitErrorResponse)(nil)
	_ webapi.ProjectGitFetchResponseObject           = (*gitErrorResponse)(nil)
	_ webapi.ProjectGitPullResponseObject            = (*gitErrorResponse)(nil)
	_ webapi.ProjectGitCheckoutResponseObject        = (*gitErrorResponse)(nil)
	_ webapi.ProjectGitReviewStatusResponseObject    = (*gitErrorResponse)(nil)
	_ webapi.ProjectGitCreateReviewResponseObject    = (*gitErrorResponse)(nil)
	_ webapi.ProjectGitDraftCommitResponseObject     = (*gitErrorResponse)(nil)
	_ webapi.ProjectGitDraftReviewResponseObject     = (*gitErrorResponse)(nil)
)

// gitFailure preserves captured diagnostics and classifies known failures before command errors.
func gitFailure(err error, upstream bool) gitErrorResponse {
	code, status := gitErrorCode(err, upstream)
	return gitErrorResponse{
		status: status,
		body: webapi.WebGitError{
			Code:  code,
			Error: checkoutDiagnostic(err),
		},
	}
}

// gitErrorCode keeps checkout authorization failures consistent with the read endpoints.
func gitErrorCode(err error, upstream bool) (code webapi.WebGitErrorCode, status int) {
	if reviewKind, reviewStatus := reviewCode(err); reviewKind != webapi.WebReviewErrorCodeReadError {
		return webapi.WebGitErrorCode(reviewKind), reviewStatus
	}
	// Operation failures are distinct from shared checkout authorization failures.
	for _, mapping := range [...]struct {
		target error                  // Error recognized anywhere in the cause chain.
		code   webapi.WebGitErrorCode // Stable Git error code.
		status int                    // HTTP status for this condition.
	}{
		{target: gitops.ErrStaleIndex, code: webapi.WebGitErrorCodeStaleIndex, status: http.StatusConflict},
		{target: gitops.ErrBranchChanged, code: webapi.WebGitErrorCodeBranchChanged, status: http.StatusConflict},
		{target: gitops.ErrNothingStaged, code: webapi.WebGitErrorCodeNothingStaged, status: http.StatusUnprocessableEntity},
		{target: gitops.ErrUnresolvedConflicts, code: webapi.WebGitErrorCodeUnresolvedConflicts, status: http.StatusConflict},
		{target: gitops.ErrLeaseRejected, code: webapi.WebGitErrorCodeLeaseRejected, status: http.StatusConflict},
		{target: gitops.ErrDiverged, code: webapi.WebGitErrorCodeDiverged, status: http.StatusConflict},
		{target: gitops.ErrCheckoutConflict, code: webapi.WebGitErrorCodeCheckoutConflict, status: http.StatusConflict},
		{target: gitops.ErrInvalidPath, code: webapi.WebGitErrorCodeInvalidPath, status: http.StatusBadRequest},
		{target: gitops.ErrInvalidRef, code: webapi.WebGitErrorCodeInvalidRef, status: http.StatusBadRequest},
		{target: gitops.ErrNotUntracked, code: webapi.WebGitErrorCodeNotUntracked, status: http.StatusConflict},
		{
			target: gitops.ErrNothingToDiscard,
			code:   webapi.WebGitErrorCodeNothingToDiscard,
			status: http.StatusUnprocessableEntity,
		},
		{target: gitops.ErrNoRemote, code: webapi.WebGitErrorCodeNoRemote, status: http.StatusUnprocessableEntity},
		{target: gitops.ErrDetachedHead, code: webapi.WebGitErrorCodeDetachedHead, status: http.StatusUnprocessableEntity},
		{target: gitops.ErrUnbornBranch, code: webapi.WebGitErrorCodeUnbornBranch, status: http.StatusUnprocessableEntity},
		{
			target: gitops.ErrNoWritingBackend,
			code:   webapi.WebGitErrorCodeNoWritingBackend,
			status: http.StatusServiceUnavailable,
		},
		{
			target: gitops.ErrReviewNotReady,
			code:   webapi.WebGitErrorCodeReviewNotReady,
			status: http.StatusUnprocessableEntity,
		},
		{target: gitops.ErrDuplicateReview, code: webapi.WebGitErrorCodeDuplicateReview, status: http.StatusConflict},
		{target: gitops.ErrSameBranch, code: webapi.WebGitErrorCodeSameBranch, status: http.StatusUnprocessableEntity},
		{target: workspace.ErrInvalidRequest, code: webapi.WebGitErrorCodeCommandFailed, status: http.StatusBadRequest},
	} {
		if errors.Is(err, mapping.target) {
			return mapping.code, mapping.status
		}
	}
	if upstream {
		if _, command := errors.AsType[*gitops.CommandError](err); command {
			return webapi.WebGitErrorCodeCommandFailed, http.StatusBadGateway
		}
		if _, command := errors.AsType[*domaintextgen.CommandError](err); command {
			return webapi.WebGitErrorCodeCommandFailed, http.StatusBadGateway
		}
	}
	return webapi.WebGitErrorCodeCommandFailed, http.StatusInternalServerError
}

// write sends the same structured error body regardless of which route failed.
func (r gitErrorResponse) write(w http.ResponseWriter) error {
	w.Header().Set(contentTypeHeader, jsonMedia)
	w.WriteHeader(r.status)
	return json.MarshalWrite(w, r.body)
}

// VisitGitStageResponse writes the shared Git failure for this operation.
func (r gitErrorResponse) VisitGitStageResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitGitUnstageResponse writes the shared Git failure for this operation.
func (r gitErrorResponse) VisitGitUnstageResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitGitDiscardResponse writes the shared Git failure for this operation.
func (r gitErrorResponse) VisitGitDiscardResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitGitDeleteUntrackedResponse writes the shared Git failure for this operation.
func (r gitErrorResponse) VisitGitDeleteUntrackedResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitGitCommitResponse writes the shared Git failure for this operation.
func (r gitErrorResponse) VisitGitCommitResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitGitPushResponse writes the shared Git failure for this operation.
func (r gitErrorResponse) VisitGitPushResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitGitFetchResponse writes the shared Git failure for this operation.
func (r gitErrorResponse) VisitGitFetchResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitGitPullResponse writes the shared Git failure for this operation.
func (r gitErrorResponse) VisitGitPullResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitGitCheckoutResponse writes the shared Git failure for this operation.
func (r gitErrorResponse) VisitGitCheckoutResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitGitReviewStatusResponse writes the shared Git failure for this operation.
func (r gitErrorResponse) VisitGitReviewStatusResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitGitCreateReviewResponse writes the shared Git failure for this operation.
func (r gitErrorResponse) VisitGitCreateReviewResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitGitWritingBackendsResponse writes the shared Git failure for this operation.
func (r gitErrorResponse) VisitGitWritingBackendsResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitGitDraftCommitResponse writes the shared Git failure for this operation.
func (r gitErrorResponse) VisitGitDraftCommitResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitGitDraftReviewResponse writes the shared Git failure for this operation.
func (r gitErrorResponse) VisitGitDraftReviewResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitProjectGitStageResponse writes the shared Git failure for this project operation.
func (r gitErrorResponse) VisitProjectGitStageResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitProjectGitUnstageResponse writes the shared Git failure for this project operation.
func (r gitErrorResponse) VisitProjectGitUnstageResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitProjectGitDiscardResponse writes the shared Git failure for this project operation.
func (r gitErrorResponse) VisitProjectGitDiscardResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitProjectGitDeleteUntrackedResponse writes the shared Git failure for this project operation.
func (r gitErrorResponse) VisitProjectGitDeleteUntrackedResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitProjectGitCommitResponse writes the shared Git failure for this project operation.
func (r gitErrorResponse) VisitProjectGitCommitResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitProjectGitPushResponse writes the shared Git failure for this project operation.
func (r gitErrorResponse) VisitProjectGitPushResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitProjectGitFetchResponse writes the shared Git failure for this project operation.
func (r gitErrorResponse) VisitProjectGitFetchResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitProjectGitPullResponse writes the shared Git failure for this project operation.
func (r gitErrorResponse) VisitProjectGitPullResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitProjectGitCheckoutResponse writes the shared Git failure for this project operation.
func (r gitErrorResponse) VisitProjectGitCheckoutResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitProjectGitReviewStatusResponse writes the shared Git failure for this project operation.
func (r gitErrorResponse) VisitProjectGitReviewStatusResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitProjectGitCreateReviewResponse writes the shared Git failure for this project operation.
func (r gitErrorResponse) VisitProjectGitCreateReviewResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitProjectGitDraftCommitResponse writes the shared Git failure for this project operation.
func (r gitErrorResponse) VisitProjectGitDraftCommitResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitProjectGitDraftReviewResponse writes the shared Git failure for this project operation.
func (r gitErrorResponse) VisitProjectGitDraftReviewResponse(w http.ResponseWriter) error {
	return r.write(w)
}
