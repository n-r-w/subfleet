package web

import (
	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
)

// mapGitCheckoutState projects live Git facts without flattening absent refs to empty strings.
func mapGitCheckoutState(s gitops.CheckoutState) webapi.WebGitCheckoutState {
	return webapi.WebGitCheckoutState{
		HeadOid:         s.HeadOID,
		Branch:          s.Branch.ToPointer(),
		Detached:        s.Detached,
		Unborn:          s.Unborn,
		IndexHash:       s.IndexHash,
		Upstream:        s.Upstream.ToPointer(),
		UpstreamRemote:  s.UpstreamRemote.ToPointer(),
		UpstreamBranch:  s.UpstreamBranch.ToPointer(),
		UpstreamOid:     s.UpstreamOID.ToPointer(),
		UpstreamGone:    s.UpstreamGone,
		UpstreamUnknown: s.UpstreamUnknown,
		Remote:          s.Remote.ToPointer(),
		Remotes:         lo.CoalesceSliceOrEmpty(s.Remotes),
		Ahead:           apiCount(s.Ahead),
		Behind:          apiCount(s.Behind),
		HasConflicts:    s.HasConflicts,
		ConflictFiles:   lo.CoalesceSliceOrEmpty(s.ConflictFiles),
		BaseRef:         s.BaseRef.ToPointer(),
		DefaultBaseRef:  s.DefaultBaseRef.ToPointer(),
		CompareRefs:     lo.CoalesceSliceOrEmpty(s.CompareRefs),
		LocalBranches:   lo.CoalesceSliceOrEmpty(s.LocalBranches),
		HistoryError:    s.HistoryError.ToPointer(),
	}
}

// mapCommittedChanges maps a base comparison including its committed paths.
func mapCommittedChanges(c gitops.CommittedChanges) webapi.WebCommittedChanges {
	return webapi.WebCommittedChanges{
		BaseRef:     c.BaseRef,
		CommitCount: apiCount(c.CommitCount),
		Files:       lo.Map(c.Files, mapCommittedFile),
	}
}

// mapCommittedFile preserves status, optional line counts, and the historical preview classification.
func mapCommittedFile(f gitops.CommittedFile, _ int) webapi.WebCommittedFile {
	return webapi.WebCommittedFile{
		Path:       f.Path,
		OldPath:    f.OldPath.ToPointer(),
		Status:     f.Status,
		Added:      f.Added.ToPointer(),
		Removed:    f.Removed.ToPointer(),
		Preview:    webapi.WebCommittedFilePreview(f.Preview),
		Diagnostic: f.Diagnostic.ToPointer(),
	}
}

// mapGitCommitSummary maps bounded history list metadata.
func mapGitCommitSummary(s gitops.CommitSummary, _ int) webapi.WebGitCommitSummary {
	return webapi.WebGitCommitSummary{
		Oid:           s.OID,
		ShortOid:      s.ShortOID,
		Subject:       s.Subject,
		Author:        s.Author,
		CommittedAtMs: s.CommittedAtMs,
	}
}

// mapGitCommitDetail maps one selected commit and its changed paths.
func mapGitCommitDetail(c gitops.CommitDetail) webapi.WebGitCommitDetail {
	return webapi.WebGitCommitDetail{
		Oid:           c.OID,
		ShortOid:      c.ShortOID,
		Subject:       c.Subject,
		Author:        c.Author,
		CommittedAtMs: c.CommittedAtMs,
		Files:         lo.Map(c.Files, mapCommittedFile),
	}
}
