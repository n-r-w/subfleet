// Package settings orchestrates typed settings reads and updates.
package settings

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/settings"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	chattitleuc "github.com/n-r-w/subfleet/internal/usecase/chattitle"
	gitopsuc "github.com/n-r-w/subfleet/internal/usecase/gitops"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
	"github.com/n-r-w/subfleet/internal/usecase/suggestions"
)

// Service resolves registered namespaces and commits validated preferences.
type Service struct {
	store Store
	live  LiveNotifier
	// namespaces contains the registered schemas for this daemon.
	namespaces map[settings.Namespace]NamespaceRegistration
}

// Verify that registered settings serve the Workbench controller, Git drafting, quota, and chat titles.
var (
	_ web.SettingsUsecase        = (*Service)(nil)
	_ gitopsuc.SettingsReader    = (*Service)(nil)
	_ quotauc.SettingsReader     = (*Service)(nil)
	_ chattitleuc.SettingsReader = (*Service)(nil)
	_ suggestions.SettingsReader = (*Service)(nil)
)

// New builds a settings service with startup-registered namespaces.
func New(store Store, live LiveNotifier, registrations []NamespaceRegistration) *Service {
	namespaces := make(map[settings.Namespace]NamespaceRegistration, len(registrations))
	for _, reg := range registrations {
		namespaces[reg.Spec.Namespace] = reg
	}
	return &Service{
		store:      store,
		live:       live,
		namespaces: namespaces,
	}
}

// Resolve reads effective preferences for a feature, inheriting when there is no project override.
func (s *Service) Resolve(
	ctx context.Context,
	namespace settings.Namespace,
	projectKey mo.Option[string],
) (settings.ResolvedNamespace, error) {
	reg, err := s.lookup(namespace)
	if err != nil {
		return settings.ResolvedNamespace{}, err
	}
	return s.resolve(ctx, reg.Spec, fieldKinds(reg.Spec), scopeFor(projectKey), projectKey)
}

// ListGlobal resolves global settings, optionally limited to one namespace.
func (s *Service) ListGlobal(
	ctx context.Context,
	namespace mo.Option[settings.Namespace],
) ([]settings.ResolvedNamespace, error) {
	return s.list(ctx, namespace, mo.None[string]())
}

// ListProject resolves settings for a registered project.
func (s *Service) ListProject(
	ctx context.Context,
	projectKey string,
	namespace mo.Option[settings.Namespace],
) ([]settings.ResolvedNamespace, error) {
	exists, err := s.store.ProjectExists(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, workspace.ErrProjectNotFound
	}
	return s.list(ctx, namespace, mo.Some(projectKey))
}

// UpdateGlobal patches explicit global values.
func (s *Service) UpdateGlobal(
	ctx context.Context,
	namespace settings.Namespace,
	patch settings.Patch,
) (settings.ResolvedNamespace, error) {
	return s.mutate(ctx, namespace, mo.None[string](), mo.Some(patch))
}

// ResetGlobal removes all known global overrides for the namespace.
func (s *Service) ResetGlobal(ctx context.Context, namespace settings.Namespace) (settings.ResolvedNamespace, error) {
	return s.mutate(ctx, namespace, mo.None[string](), mo.None[settings.Patch]())
}

// UpdateProject patches explicit values for a registered project.
func (s *Service) UpdateProject(
	ctx context.Context,
	projectKey string,
	namespace settings.Namespace,
	patch settings.Patch,
) (settings.ResolvedNamespace, error) {
	return s.mutate(ctx, namespace, mo.Some(projectKey), mo.Some(patch))
}

// ResetProject removes all known overrides in the project's namespace.
func (s *Service) ResetProject(
	ctx context.Context,
	projectKey string,
	namespace settings.Namespace,
) (settings.ResolvedNamespace, error) {
	return s.mutate(ctx, namespace, mo.Some(projectKey), mo.None[settings.Patch]())
}

// lookup returns the active schema or a domain error identifying the missing namespace.
func (s *Service) lookup(namespace settings.Namespace) (NamespaceRegistration, error) {
	reg, ok := s.namespaces[namespace]
	if !ok {
		return NamespaceRegistration{}, fmt.Errorf("%w: %q", settings.ErrUnknownNamespace, namespace)
	}
	return reg, nil
}

// list resolves the requested namespace or all registered namespaces in stable order.
func (s *Service) list(
	ctx context.Context,
	filter mo.Option[settings.Namespace],
	projectKey mo.Option[string],
) ([]settings.ResolvedNamespace, error) {
	if id, ok := filter.Get(); ok {
		resolved, err := s.Resolve(ctx, id, projectKey)
		if err != nil {
			return nil, err
		}
		return []settings.ResolvedNamespace{resolved}, nil
	}
	out := make([]settings.ResolvedNamespace, 0, len(s.namespaces))
	for _, id := range slices.Sorted(maps.Keys(s.namespaces)) {
		resolved, err := s.Resolve(ctx, id, projectKey)
		if err != nil {
			return nil, err
		}
		out = append(out, resolved)
	}
	return out, nil
}

// resolve projects stored overrides into effective preferences for one namespace.
func (s *Service) resolve(ctx context.Context, spec settings.NamespaceSpec, kinds map[string]settings.ValueKind,
	scope settings.Scope, projectKey mo.Option[string],
) (settings.ResolvedNamespace, error) {
	global, project, err := s.read(ctx, spec.Namespace, kinds, projectKey)
	if err != nil {
		return settings.ResolvedNamespace{}, err
	}
	return settings.ResolveNamespace(spec, scope, projectKey, global, project), nil
}

// read loads the explicit layers relevant to the requested scope.
func (s *Service) read(ctx context.Context, namespace settings.Namespace, kinds map[string]settings.ValueKind,
	projectKey mo.Option[string],
) (global, project map[string]settings.Value, err error) {
	global, err = s.store.Get(ctx, settings.ScopeGlobal, "", namespace, kinds)
	if err != nil {
		return nil, nil, err
	}
	if key, ok := projectKey.Get(); ok {
		project, err = s.store.Get(ctx, settings.ScopeProject, key, namespace, kinds)
		if err != nil {
			return nil, nil, err
		}
	}
	return global, project, nil
}

// mutate validates a field patch, or clears the known namespace without contextual validation.
func (s *Service) mutate(ctx context.Context, namespace settings.Namespace, projectKey mo.Option[string],
	patch mo.Option[settings.Patch],
) (settings.ResolvedNamespace, error) {
	reg, err := s.lookup(namespace)
	if err != nil {
		return settings.ResolvedNamespace{}, err
	}
	kinds := fieldKinds(reg.Spec)
	scope := scopeFor(projectKey)
	fields, patching := patch.Get()
	mutation := PatchMutation{
		Scope:       scope,
		ProjectKey:  projectKey.OrEmpty(),
		Namespace:   namespace,
		Set:         fields.Values,
		Reset:       fields.Reset,
		UpdatedAtMs: time.Now().UnixMilli(),
	}
	if patching {
		if validationErr := s.validate(ctx, reg, kinds, projectKey, scope, fields); validationErr != nil {
			return settings.ResolvedNamespace{}, validationErr
		}
	} else {
		// Whole-namespace reset lets operators recover from values that no longer pass feature validation.
		mutation.Reset = slices.Collect(maps.Keys(kinds))
	}
	if applyErr := s.store.ApplyPatch(ctx, mutation); applyErr != nil {
		return settings.ResolvedNamespace{}, applyErr
	}
	if reg.OnChanged != nil {
		reg.OnChanged(ctx, projectKey)
	}
	resolved, err := s.resolve(ctx, reg.Spec, kinds, scope, projectKey)
	// The write committed even if the request can no longer read the updated snapshot.
	s.live.NotifyWorkspaceChanged()
	return resolved, err
}

// validate checks schema rules, then validates the candidate effective values when the feature requests it.
func (s *Service) validate(ctx context.Context, reg NamespaceRegistration, kinds map[string]settings.ValueKind,
	projectKey mo.Option[string], scope settings.Scope, patch settings.Patch,
) error {
	if errs := settings.ValidatePatch(reg.Spec, scope, patch); len(errs) != 0 {
		return &settings.ValidationError{Errors: errs}
	}
	if reg.Validate == nil {
		return nil
	}
	global, project, err := s.read(ctx, reg.Spec.Namespace, kinds, projectKey)
	if err != nil {
		return err
	}
	explicit := make(map[string]settings.Value, len(kinds))
	if scope == settings.ScopeProject {
		maps.Copy(explicit, project)
		project = explicit
	} else {
		maps.Copy(explicit, global)
		global = explicit
	}
	maps.Copy(explicit, patch.Values)
	for _, key := range patch.Reset {
		delete(explicit, key)
	}
	resolved := settings.ResolveNamespace(reg.Spec, scope, projectKey, global, project)
	effective := make(map[string]settings.Value, len(resolved.Fields))
	for i := range resolved.Fields {
		field := &resolved.Fields[i]
		effective[field.Key] = field.Value
	}
	if errs := reg.Validate(ctx, scope, effective, explicit); len(errs) != 0 {
		return &settings.ValidationError{Errors: errs}
	}
	return nil
}

// fieldKinds identifies the fields the repository should read from this namespace.
func fieldKinds(spec settings.NamespaceSpec) map[string]settings.ValueKind {
	kinds := make(map[string]settings.ValueKind, len(spec.Fields))
	for _, field := range spec.Fields {
		kinds[field.Key] = field.Kind
	}
	return kinds
}

// scopeFor maps the optional checkout owner to the requested settings scope.
func scopeFor(projectKey mo.Option[string]) settings.Scope {
	if projectKey.IsSome() {
		return settings.ScopeProject
	}
	return settings.ScopeGlobal
}
