package web

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"net/http"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// stopReview holds the snapshot encoded in a stop scope token.
// The review token is a snapshot, not an authorization credential.
type stopReview struct {
	// Target identifies the task or session scope under review.
	Target branch.Target
	// Generations records the expected member generations observed during preview.
	Generations []branch.Generation
}

// decode decodes a base64url-encoded JSON stop review token into r.
func (r *stopReview) decode(token string) bool {
	data, err := base64.RawURLEncoding.DecodeString(token)
	return err == nil && json.Unmarshal(data, r) == nil
}

// scopeResponse encodes a branch.Scope preview and its opaque snapshot token for the Web API.
func scopeResponse(scope branch.Scope) (webapi.WebStopScope, error) {
	snapshot := stopReview{
		Target:      scope.Target,
		Generations: lo.Map(scope.Members, func(n branch.Node, _ int) branch.Generation { return n.Generation }),
	}
	data, err := json.Marshal(snapshot)
	return webapi.WebStopScope{
		Name:        scope.Name,
		Available:   len(scope.Members) > 0,
		Descendants: scope.Descendants(),
		ScopeToken:  base64.RawURLEncoding.EncodeToString(data),
		Stopping:    scope.Stopping,
		Operations:  append([]string{}, scope.Operations...),
	}, err
}

// GetStopScope returns the review required to interrupt the selected work.
func (s *Service) GetStopScope(
	ctx context.Context,
	req webapi.GetStopScopeRequestObject,
) (webapi.GetStopScopeResponseObject, error) {
	scope, err := s.workbench.Preview(ctx, branch.Target{
		Task:    req.Id,
		Session: lo.FromPtr(req.Params.SessionId),
	})
	if err != nil {
		d, status := commandError(err)
		if status == http.StatusConflict {
			return webapi.GetStopScope409JSONResponse(d), nil
		}
		if errors.Is(err, branch.ErrUnknown) || errors.Is(err, chat.ErrUnknown) {
			return webapi.GetStopScope404JSONResponse(d), nil
		}
		return webapi.GetStopScope500JSONResponse(d), nil
	}
	r, err := scopeResponse(scope)
	return webapi.GetStopScope200JSONResponse(r), err
}

// StopWork admits a reviewed operator intervention.
func (s *Service) StopWork(
	ctx context.Context,
	req webapi.StopWorkRequestObject,
) (webapi.StopWorkResponseObject, error) {
	b := req.Body
	var snapshot stopReview
	if !snapshot.decode(b.ScopeToken) || snapshot.Target.Task != b.TaskId ||
		snapshot.Target.Session != lo.FromPtr(b.SessionId) || b.SessionId != nil && *b.SessionId == "" {
		const message = "Review the selected branch again."
		return webapi.StopWork400JSONResponse{
			Error:    "invalid stop scope",
			Field:    new("scope_token"),
			Recovery: message,
			Current:  nil,
		}, nil
	}
	var scope branch.Scope
	scope.Target = snapshot.Target
	for _, g := range snapshot.Generations {
		var n branch.Node
		n.Generation = g
		scope.Members = append(scope.Members, n)
	}
	receipt, current, err := s.workbench.Stop(ctx, b.OperationId, scope, b.ScopeToken)
	if err == nil {
		return webapi.StopWork202JSONResponse(mapReceipt(receipt)), nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.StopWork400JSONResponse(detail), nil
	case http.StatusConflict:
		conflict := webapi.StopWork409JSONResponse{
			Current:  nil,
			Scope:    nil,
			Error:    detail.Error,
			Field:    detail.Field,
			Recovery: detail.Recovery,
		}
		if current.Target.Task != "" {
			updated, e := scopeResponse(current)
			if e != nil {
				return nil, e
			}
			conflict.Scope = &updated
		}
		return conflict, nil
	default:
		return webapi.StopWork500JSONResponse(detail), nil
	}
}

// mapMembers converts stop execution member results to Web API pointers, returning nil when empty.
func mapMembers(members []branch.Result) *[]webapi.WebStopMember {
	if len(members) == 0 {
		return nil
	}
	result := lo.Map(members, func(r branch.Result, _ int) webapi.WebStopMember {
		return webapi.WebStopMember{
			Id:          r.ID,
			Name:        r.Name,
			AttemptId:   r.Attempt,
			Disposition: r.Disposition,
			Retained:    r.Retained,
			Error:       r.Diagnostic.ToPointer(),
			StoppedBy:   r.StoppedBy.ToPointer(),
		}
	})
	return &result
}
