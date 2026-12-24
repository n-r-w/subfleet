package web

import (
	"context"
	"net/http"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// ListDirectories returns one level of the daemon host's directory tree.
func (s *Service) ListDirectories(
	ctx context.Context,
	req webapi.ListDirectoriesRequestObject,
) (webapi.ListDirectoriesResponseObject, error) {
	listing, err := s.workbench.ListDirectories(
		ctx,
		lo.FromPtr(req.Params.Path),
		lo.FromPtr(req.Params.ShowHidden),
		lo.FromPtr(req.Params.CheckProjects),
	)
	if err != nil {
		detail, status := commandError(err)
		if status == http.StatusBadRequest {
			return webapi.ListDirectories400JSONResponse(detail), nil
		}
		return webapi.ListDirectories500JSONResponse(detail), nil
	}
	return webapi.ListDirectories200JSONResponse{
		Path:       listing.Path,
		HomePath:   listing.HomePath,
		IsRoot:     listing.IsRoot,
		ParentPath: listing.ParentPath.ToPointer(),
		Entries: lo.Map(listing.Entries, func(entry DirectoryEntry, _ int) webapi.WebDirectoryEntry {
			return webapi.WebDirectoryEntry{
				Name:         entry.Name,
				Path:         entry.Path,
				IsGit:        entry.IsGit,
				AlreadyAdded: mo.TupleToOption(entry.AlreadyAdded, lo.FromPtr(req.Params.CheckProjects)).ToPointer(),
			}
		}),
	}, nil
}
