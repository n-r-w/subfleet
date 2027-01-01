package web

import (
	"context"
	"errors"
	"strings"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

//go:generate go tool mockgen -source=codenav_types.go -destination=codenav_mock_test.go -package=web -build_constraint=!integration

// FindWebCodeDefinition resolves declarations for the active symbol.
func (s *Service) FindWebCodeDefinition(
	ctx context.Context,
	req webapi.FindWebCodeDefinitionRequestObject,
) (webapi.FindWebCodeDefinitionResponseObject, error) {
	cmd, err := navigationCommand(req.Body, false)
	if err != nil {
		//nolint:nilerr // Binding failures are returned in the generated response.
		return webapi.FindWebCodeDefinition400JSONResponse{Error: err.Error()}, nil
	}
	result, err := s.navigation.NavigateCode(ctx, cmd)
	if err != nil {
		return newSourceErrorResponse(err)
	}
	return webapi.FindWebCodeDefinition200JSONResponse(navigationResponse(result)), nil
}

// FindWebCodeReferences resolves uses of the active symbol.
func (s *Service) FindWebCodeReferences(
	ctx context.Context,
	req webapi.FindWebCodeReferencesRequestObject,
) (webapi.FindWebCodeReferencesResponseObject, error) {
	cmd, err := navigationCommand(req.Body, true)
	if err != nil {
		//nolint:nilerr // Binding failures are returned in the generated response.
		return webapi.FindWebCodeReferences400JSONResponse{Error: err.Error()}, nil
	}
	result, err := s.navigation.NavigateCode(ctx, cmd)
	if err != nil {
		return newSourceErrorResponse(err)
	}
	return webapi.FindWebCodeReferences200JSONResponse(navigationResponse(result)), nil
}

// navigationCommand requires an explicit zero-based position and exactly one revision.
func navigationCommand(body *webapi.WebCodeNavigationRequest, references bool) (CodeNavigationCommand, error) {
	if body == nil || body.Line == nil || body.Character == nil || *body.Line < 0 || *body.Character < 0 {
		return CodeNavigationCommand{}, errors.New("a nonnegative line and character are required")
	}
	if (body.Content == nil) == (body.ExpectedHash == nil) ||
		body.ExpectedHash != nil && strings.TrimSpace(*body.ExpectedHash) == "" {
		return CodeNavigationCommand{}, errors.New("provide either content or a nonblank expected_hash")
	}
	target, err := navigationTarget(body)
	if err != nil {
		return CodeNavigationCommand{}, err
	}
	return CodeNavigationCommand{
		Target:       target,
		Root:         lo.FromPtr(body.Root),
		Path:         lo.FromPtr(body.Path),
		Token:        lo.FromPtr(body.Token),
		Line:         *body.Line,
		Character:    *body.Character,
		ExpectedHash: mo.PointerToOption(body.ExpectedHash),
		Content:      mo.PointerToOption(body.Content),
		References:   references,
	}, nil
}

// hasCheckoutFields detects even empty selectors supplied alongside a token.
func hasCheckoutFields(body *webapi.WebCodeNavigationRequest) bool {
	return body.Root != nil || body.Path != nil || body.TaskId != nil || body.SessionId != nil ||
		body.ProjectKey != nil ||
		body.WorktreeId != nil || body.WorktreePath != nil
}

// navigationTarget keeps opaque grants separate from live checkout assertions.
func navigationTarget(body *webapi.WebCodeNavigationRequest) (ReviewTarget, error) {
	if body.Token != nil {
		if strings.TrimSpace(*body.Token) == "" || hasCheckoutFields(body) {
			return ReviewTarget{}, errors.New("a file token must be nonblank and exclusive of checkout fields")
		}
		return ReviewTarget{}, nil
	}
	if strings.TrimSpace(lo.FromPtr(body.Root)) == "" || lo.FromPtr(body.Path) == "" ||
		strings.ContainsRune(*body.Path, 0) {
		return ReviewTarget{}, errors.New("a checkout root and file path are required")
	}
	switch {
	case body.TaskId != nil && body.ProjectKey == nil && body.WorktreeId == nil:
		return taskReviewTarget(*body.TaskId, body.SessionId, body.WorktreePath)
	case body.ProjectKey != nil && body.TaskId == nil && body.SessionId == nil:
		return projectReviewTarget(*body.ProjectKey, body.WorktreeId, body.WorktreePath)
	default:
		return ReviewTarget{}, errors.New("select one task or project with its matching checkout selector")
	}
}

// navigationResponse preserves empty result arrays and optional preview offsets, including zero.
func navigationResponse(result CodeNavigationResult) webapi.WebCodeNavigationResponse {
	status := webapi.WebCodeNavigationResponseStatusOk
	if result.Unavailable {
		status = webapi.WebCodeNavigationResponseStatusUnavailable
	}
	locations := make([]webapi.WebCodeNavigationLocation, 0, len(result.Locations))
	for i := range result.Locations {
		loc := &result.Locations[i]
		locations = append(
			locations,
			webapi.WebCodeNavigationLocation{
				Token:        loc.Token,
				Path:         loc.Path,
				DisplayPath:  loc.DisplayPath,
				Line:         int64(loc.Line),
				Character:    int64(loc.Character),
				EndLine:      int64(loc.EndLine),
				EndCharacter: int64(loc.EndCharacter),
				SameFile:     loc.SameFile,
				ReadOnly:     loc.ReadOnly,
				Before:       mo.TupleToOption(loc.Before, len(loc.Before) > 0).ToPointer(),
				After:        mo.TupleToOption(loc.After, len(loc.After) > 0).ToPointer(),
				Preview:      loc.Preview.ToPointer(),
				PreviewStart: mo.TupleToOption(int64(loc.PreviewStart), loc.Preview.IsSome()).ToPointer(),
			},
		)
	}
	return webapi.WebCodeNavigationResponse{
		Status:    status,
		Locations: locations,
		Truncated: lo.EmptyableToPtr(result.Truncated),
	}
}
