package web

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// Monitor demand limits apply before the generated handler decodes the request.
const (
	monitorDemandPattern = "PUT /api/v1/web/monitor/demand"
	maxMonitorBody       = 256 << 10
	maxMonitorInterests  = 512
	maxMonitorKey        = 256
	maxSafeRevision      = 1<<53 - 1
	invalidMonitorDemand = "invalid monitor demand"
)

// limitMonitorDemand reads at most the allowed body and validates the strict JSON envelope.
func limitMonitorDemand(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Pattern != monitorDemandPattern {
			next.ServeHTTP(w, r)
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMonitorBody))
		var limit *http.MaxBytesError
		switch {
		case errors.As(err, &limit):
			writeMonitorProblem(w, r, http.StatusRequestEntityTooLarge, "monitor demand exceeds body limit")
		case err != nil || !validMonitorBody(data):
			writeMonitorProblem(w, r, http.StatusBadRequest, invalidMonitorDemand)
		default:
			r.Body = io.NopCloser(bytes.NewReader(data))
			next.ServeHTTP(w, r)
		}
	})
}

// validMonitorBody verifies required members, including an explicit false visibility or empty interest set.
func validMonitorBody(data []byte) bool {
	var fields map[string]jsontext.Value
	if json.Unmarshal(data, &fields) != nil {
		return false
	}
	var value webapi.WebMonitorDemand
	return fields["visible"].Kind() != 'n' && len(fields["visible"]) != 0 &&
		fields["interests"].Kind() == '[' && json.Unmarshal(data, &value, json.RejectUnknownMembers(true)) == nil
}

// writeMonitorProblem rejects invalid wire data without echoing its selectors.
func writeMonitorProblem(w http.ResponseWriter, r *http.Request, status int, message string) {
	w.Header().Set(contentTypeHeader, jsonMedia)
	w.WriteHeader(status)
	if err := json.MarshalWrite(w, webapi.ErrorDetail{Error: message}); err != nil {
		slog.ErrorContext(r.Context(), "write monitor demand error", "error", err)
	}
}

// ReplaceMonitorDemand accepts a bounded complete replacement on a live connection.
func (s *Service) ReplaceMonitorDemand(ctx context.Context, req webapi.ReplaceMonitorDemandRequestObject) (
	webapi.ReplaceMonitorDemandResponseObject, error,
) {
	body := req.Body
	if body == nil || body.ConnectionId == "" || body.Revision < 1 || body.Revision > maxSafeRevision {
		return webapi.ReplaceMonitorDemand400JSONResponse{Error: invalidMonitorDemand}, nil
	}
	if len(body.Interests) > maxMonitorInterests {
		return webapi.ReplaceMonitorDemand413JSONResponse{Error: "too many monitor interests"}, nil
	}
	interests := make([]MonitorInterest, 0, len(body.Interests))
	keys := make(map[string]struct{}, len(body.Interests))
	for _, v := range body.Interests {
		if !validMonitorFields(v) {
			return webapi.ReplaceMonitorDemand400JSONResponse{Error: invalidMonitorDemand}, nil
		}
		interest := MonitorInterest{
			WorktreePath: lo.FromPtr(v.WorktreePath),
			Key:          v.Key,
			Kind:         MonitorInterestKind(v.Kind),
			ProjectKey:   lo.FromPtr(v.ProjectKey),
			WorktreeID:   lo.FromPtr(v.WorktreeId),
			TaskID:       lo.FromPtr(v.TaskId),
			SessionID:    lo.FromPtr(v.SessionId),
			Scope:        MonitorScope(lo.FromPtr(v.Scope)),
			Path:         lo.FromPtr(v.Path),
			Token:        lo.FromPtr(v.Token),
		}
		if _, duplicate := keys[interest.Key]; duplicate || !validMonitorInterest(interest) {
			return webapi.ReplaceMonitorDemand400JSONResponse{Error: invalidMonitorDemand}, nil
		}
		keys[interest.Key] = struct{}{}
		interests = append(interests, interest)
	}
	if s.monitorDemand == nil {
		return webapi.ReplaceMonitorDemand404JSONResponse{Error: ErrUnknownMonitorConnection.Error()}, nil
	}
	err := s.monitorDemand.ReplaceMonitorDemand(ctx, MonitorDemand{
		ConnectionID: body.ConnectionId,
		Revision:     body.Revision,
		Visible:      body.Visible,
		Interests:    interests,
	})
	switch {
	case err == nil:
		return webapi.ReplaceMonitorDemand202JSONResponse{Revision: body.Revision}, nil
	case errors.Is(err, ErrMonitorRevisionConflict):
		return webapi.ReplaceMonitorDemand409JSONResponse{Error: err.Error()}, nil
	case errors.Is(err, ErrUnknownMonitorConnection):
		return webapi.ReplaceMonitorDemand404JSONResponse{Error: err.Error()}, nil
	default:
		return nil, err
	}
}

// validMonitorFields checks presence before optional strings are flattened.
func validMonitorFields(v webapi.WebMonitorInterest) bool {
	if validateSelectors(v.SessionId, v.WorktreePath) != nil || validateSelectors(v.WorktreeId, v.WorktreePath) != nil {
		return false
	}
	kind := MonitorInterestKind(v.Kind)
	if kind == MonitorWorktrees || kind == MonitorCheckout || kind == MonitorRow {
		return v.Scope == nil && v.Path == nil && v.Token == nil
	}
	return true
}

// validMonitorInterest validates the selector union without resolving filesystem paths or revealing grants.
func validMonitorInterest(v MonitorInterest) bool {
	if strings.TrimSpace(v.Key) == "" || len(v.Key) > maxMonitorKey {
		return false
	}
	if v.Token != "" {
		return validGrantInterest(v)
	}
	if !validMonitorOwner(v) {
		return false
	}
	return validOwnerProjection(v)
}

// validOwnerProjection limits checkout selection to project-scoped observations.
func validOwnerProjection(v MonitorInterest) bool {
	selected := hasCheckoutSelector(v)
	browserScope := v.Scope == MonitorScopeProject || (v.Scope == MonitorScopeHost && !selected)
	unscoped := v.Scope == "" && v.Path == ""
	switch v.Kind {
	case MonitorListing:
		return browserScope
	case MonitorFile:
		return browserScope && v.Path != ""
	case MonitorSearch:
		return (v.Scope == "" || v.Scope == MonitorScopeProject) && v.Path == ""
	case MonitorWorktrees:
		return !selected && unscoped
	case MonitorCheckout, MonitorGit:
		return unscoped
	case MonitorRow:
		return v.ProjectKey != "" && unscoped
	default:
		return false
	}
}

// hasCheckoutSelector identifies overrides forbidden for host, grant and inventory demand.
func hasCheckoutSelector(v MonitorInterest) bool {
	return v.WorktreePath != "" || v.SessionID != "" || v.WorktreeID != ""
}

// validGrantInterest permits exactly one standalone grant selector.
func validGrantInterest(v MonitorInterest) bool {
	return v.Kind == MonitorFile && v.ProjectKey == "" && v.TaskID == "" && !hasCheckoutSelector(v) && v.Scope == "" &&
		v.Path == ""
}

// validMonitorOwner accepts exactly one owner and its corresponding selector family.
func validMonitorOwner(v MonitorInterest) bool {
	if v.ProjectKey != "" {
		return v.TaskID == "" && v.SessionID == ""
	}
	return v.TaskID != "" && v.WorktreeID == ""
}
