package workspace

import "github.com/samber/mo"

// Ownership identifies who controls the disk lifecycle.
type Ownership string

// Ownership values distinguish the supported states.
const (
	// OwnershipManaged identifies a Subfleet-provisioned checkout.
	OwnershipManaged Ownership = "managed"
	// OwnershipExternal identifies a checkout maintained outside Subfleet.
	OwnershipExternal Ownership = "external"
)

// WorktreeStatus is the lifecycle state of a registry entry.
type WorktreeStatus string

// WorktreeStatus values distinguish the supported states.
const (
	// WorktreeStatusCreating excludes execution during provisioning.
	WorktreeStatusCreating WorktreeStatus = "creating"
	// WorktreeStatusReady allows the checkout to be selected.
	WorktreeStatusReady WorktreeStatus = "ready"
	// WorktreeStatusRemoved retains the checkout identity for historical chats.
	WorktreeStatusRemoved WorktreeStatus = "removed"
)

// Worktree records the lifecycle of a registered linked checkout.
type Worktree struct {
	// ID is the stable worktree identity.
	ID string
	// ProjectKey identifies the owning project.
	ProjectKey string
	// Path is the canonical checkout path.
	Path string
	// Ownership determines who manages the checkout.
	Ownership Ownership
	// BaseRef is the selected starting ref, when known.
	BaseRef mo.Option[string]
	// LastKnownBranch records the last observed checked-out branch.
	LastKnownBranch mo.Option[string]
	// Status records the registry lifecycle state.
	Status WorktreeStatus
	// CreatedBranch identifies the branch created during provisioning.
	CreatedBranch mo.Option[string]
	// CreatedBranchOID records the initial object ID of the created branch.
	CreatedBranchOID mo.Option[string]
	// CleanupDiagnostic records why provisioning rollback could not finish.
	CleanupDiagnostic mo.Option[string]
	// CreatedAtMs records creation in Unix milliseconds.
	CreatedAtMs int64
	// UpdatedAtMs records the last update in Unix milliseconds.
	UpdatedAtMs int64
	// RemovedAtMs records removal in Unix milliseconds, when removed.
	RemovedAtMs mo.Option[int64]
}

// CheckReadyForProject requires the worktree to belong to the project and be ready for use.
func (w Worktree) CheckReadyForProject(projectKey string) error {
	switch {
	case w.ProjectKey != projectKey:
		return ErrWorktreeNotFound
	case w.Status == WorktreeStatusRemoved:
		return ErrWorktreeRemoved
	case w.Status != WorktreeStatusReady:
		return ErrWorktreeBusy
	default:
		return nil
	}
}

// ProvisionPhase identifies a step or outcome of asynchronous provisioning.
type ProvisionPhase string

// ProvisionPhase values distinguish the supported states.
const (
	// ProvisionPhaseFetching refreshes the selected remote.
	ProvisionPhaseFetching ProvisionPhase = "fetching"
	// ProvisionPhaseCreating adds the linked checkout.
	ProvisionPhaseCreating ProvisionPhase = "creating"
	// ProvisionPhaseSetup runs the project setup script.
	ProvisionPhaseSetup ProvisionPhase = "setup"
	// ProvisionPhaseReady records successful provisioning.
	ProvisionPhaseReady ProvisionPhase = "ready"
	// ProvisionPhaseFailed records a provisioning error.
	ProvisionPhaseFailed ProvisionPhase = "failed"
	// ProvisionPhaseCanceled records a canceled operation.
	ProvisionPhaseCanceled ProvisionPhase = "canceled"
)
