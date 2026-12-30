package web

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/settings"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// GetWebSettings lists global preferences.
func (s *Service) GetWebSettings(
	ctx context.Context,
	req webapi.GetWebSettingsRequestObject,
) (webapi.GetWebSettingsResponseObject, error) {
	result, err := s.settings.ListGlobal(ctx, settingsFilter(req.Params.Namespace))
	if err == nil {
		return webapi.GetWebSettings200JSONResponse(mapSettingsList(result)), nil
	}
	detail := mapSettingsError(err)
	if detail.Code == webapi.UnknownNamespace || detail.Code == webapi.ProjectNotFound {
		return webapi.GetWebSettings404JSONResponse(detail), nil
	}
	return nil, err
}

// GetWebProjectSettings lists preferences for a registered project.
func (s *Service) GetWebProjectSettings(
	ctx context.Context,
	req webapi.GetWebProjectSettingsRequestObject,
) (webapi.GetWebProjectSettingsResponseObject, error) {
	result, err := s.settings.ListProject(ctx, req.ProjectKey, settingsFilter(req.Params.Namespace))
	if err == nil {
		return webapi.GetWebProjectSettings200JSONResponse(mapSettingsList(result)), nil
	}
	detail := mapSettingsError(err)
	if detail.Code == webapi.UnknownNamespace || detail.Code == webapi.ProjectNotFound {
		return webapi.GetWebProjectSettings404JSONResponse(detail), nil
	}
	return nil, err
}

// PatchWebSettings updates global preferences.
func (s *Service) PatchWebSettings(
	ctx context.Context,
	req webapi.PatchWebSettingsRequestObject,
) (webapi.PatchWebSettingsResponseObject, error) {
	patch, invalid := decodeSettingsPatch(req.Body)
	if invalid != nil {
		return webapi.PatchWebSettings400JSONResponse(mapSettingsValidation(invalid)), nil
	}
	result, err := s.settings.UpdateGlobal(ctx, settings.Namespace(req.Namespace), patch)
	if err == nil {
		return webapi.PatchWebSettings200JSONResponse(mapSettingsNamespace(result)), nil
	}
	if validation, ok := errors.AsType[*settings.ValidationError](err); ok {
		return webapi.PatchWebSettings400JSONResponse(mapSettingsValidation(validation)), nil
	}
	detail := mapSettingsError(err)
	if detail.Code == webapi.UnknownNamespace || detail.Code == webapi.ProjectNotFound {
		return webapi.PatchWebSettings404JSONResponse(detail), nil
	}
	return nil, err
}

// PatchWebProjectSettings updates project preferences.
func (s *Service) PatchWebProjectSettings(
	ctx context.Context,
	req webapi.PatchWebProjectSettingsRequestObject,
) (webapi.PatchWebProjectSettingsResponseObject, error) {
	patch, invalid := decodeSettingsPatch(req.Body)
	if invalid != nil {
		return webapi.PatchWebProjectSettings400JSONResponse(mapSettingsValidation(invalid)), nil
	}
	result, err := s.settings.UpdateProject(ctx, req.ProjectKey, settings.Namespace(req.Namespace), patch)
	if err == nil {
		return webapi.PatchWebProjectSettings200JSONResponse(mapSettingsNamespace(result)), nil
	}
	if validation, ok := errors.AsType[*settings.ValidationError](err); ok {
		return webapi.PatchWebProjectSettings400JSONResponse(mapSettingsValidation(validation)), nil
	}
	detail := mapSettingsError(err)
	switch detail.Code {
	case webapi.UnknownNamespace, webapi.ProjectNotFound:
		return webapi.PatchWebProjectSettings404JSONResponse(detail), nil
	case webapi.ProjectDeleting:
		return webapi.PatchWebProjectSettings409JSONResponse(detail), nil
	default:
		return nil, err
	}
}

// DeleteWebSettings resets a global namespace.
func (s *Service) DeleteWebSettings(
	ctx context.Context,
	req webapi.DeleteWebSettingsRequestObject,
) (webapi.DeleteWebSettingsResponseObject, error) {
	result, err := s.settings.ResetGlobal(ctx, settings.Namespace(req.Namespace))
	if err == nil {
		return webapi.DeleteWebSettings200JSONResponse(mapSettingsNamespace(result)), nil
	}
	detail := mapSettingsError(err)
	if detail.Code == webapi.UnknownNamespace || detail.Code == webapi.ProjectNotFound {
		return webapi.DeleteWebSettings404JSONResponse(detail), nil
	}
	return nil, err
}

// DeleteWebProjectSettings resets a project namespace.
func (s *Service) DeleteWebProjectSettings(
	ctx context.Context,
	req webapi.DeleteWebProjectSettingsRequestObject,
) (webapi.DeleteWebProjectSettingsResponseObject, error) {
	result, err := s.settings.ResetProject(ctx, req.ProjectKey, settings.Namespace(req.Namespace))
	if err == nil {
		return webapi.DeleteWebProjectSettings200JSONResponse(mapSettingsNamespace(result)), nil
	}
	detail := mapSettingsError(err)
	switch detail.Code {
	case webapi.UnknownNamespace, webapi.ProjectNotFound:
		return webapi.DeleteWebProjectSettings404JSONResponse(detail), nil
	case webapi.ProjectDeleting:
		return webapi.DeleteWebProjectSettings409JSONResponse(detail), nil
	default:
		return nil, err
	}
}

// settingsFilter converts an optional namespace query value to the domain identifier.
func settingsFilter(value *string) mo.Option[settings.Namespace] {
	return mo.TupleToOption(settings.Namespace(lo.FromPtr(value)), value != nil)
}

// Diagnostics for settings values with missing or mismatched arms.
const (
	invalidStringArm   = "kind string requires only string_value"
	invalidBoolArm     = "kind bool requires only bool_value"
	invalidListArm     = "kind string_list requires only string_list_value"
	invalidSettingKind = "kind must be string, bool, or string_list"
)

// decodeSettingsPatch accepts exactly one matching, non-null value arm per field.
func decodeSettingsPatch(body *webapi.WebSettingsPatchRequest) (settings.Patch, *settings.ValidationError) {
	if body == nil {
		return settings.Patch{}, nil
	}
	patch := settings.Patch{
		Values: nil,
		Reset:  lo.FromPtr(body.Reset),
	}
	if body.Values == nil {
		return patch, nil
	}
	values := *body.Values
	patch.Values = make(map[string]settings.Value, len(values))
	var errs []settings.FieldError
	for _, key := range slices.Sorted(maps.Keys(values)) {
		value, diagnostic := decodeSettingValue(values[key])
		if diagnostic != "" {
			errs = append(errs, settings.FieldError{
				Field:   key,
				Message: diagnostic,
			})
			continue
		}
		patch.Values[key] = value
	}
	if len(errs) != 0 {
		return settings.Patch{}, &settings.ValidationError{Errors: errs}
	}
	return patch, nil
}

// decodeSettingValue converts an envelope only when exactly its declared arm is present.
func decodeSettingValue(value webapi.WebSettingValue) (decoded settings.Value, diagnostic string) {
	switch value.Kind {
	case webapi.String:
		if value.StringValue != nil && value.BoolValue == nil && value.StringListValue == nil {
			return settings.StringValue(*value.StringValue), ""
		}
		return settings.Value{}, invalidStringArm
	case webapi.Bool:
		if value.BoolValue != nil && value.StringValue == nil && value.StringListValue == nil {
			return settings.BoolValue(*value.BoolValue), ""
		}
		return settings.Value{}, invalidBoolArm
	case webapi.StringList:
		if value.StringListValue != nil && value.StringValue == nil && value.BoolValue == nil {
			return settings.StringListValue(*value.StringListValue), ""
		}
		return settings.Value{}, invalidListArm
	default:
		return settings.Value{}, invalidSettingKind
	}
}

// mapSettingsError identifies domain failures covered by the settings HTTP contract.
func mapSettingsError(err error) webapi.WebSettingsError {
	var code webapi.WebSettingsErrorCode
	switch {
	case errors.Is(err, settings.ErrUnknownNamespace):
		code = webapi.UnknownNamespace
	case errors.Is(err, workspace.ErrProjectNotFound):
		code = webapi.ProjectNotFound
	case errors.Is(err, workspace.ErrProjectDeleting):
		code = webapi.ProjectDeleting
	}
	return webapi.WebSettingsError{
		Code:  code,
		Error: err.Error(),
	}
}

// mapSettingsValidation converts a rejected patch to a structured validation response.
func mapSettingsValidation(err *settings.ValidationError) webapi.WebSettingsValidationError {
	fields := make([]webapi.WebSettingFieldError, 0, len(err.Errors))
	for _, field := range err.Errors {
		fields = append(fields, webapi.WebSettingFieldError{
			Field:   field.Field,
			Message: field.Message,
		})
	}
	return webapi.WebSettingsValidationError{
		Code:        webapi.ValidationFailed,
		Error:       err.Error(),
		FieldErrors: fields,
	}
}

// mapSettingsList preserves namespace order and renders an empty list as an array.
func mapSettingsList(namespaces []settings.ResolvedNamespace) webapi.WebSettingsListResponse {
	out := make([]webapi.WebResolvedSettingsNamespace, 0, len(namespaces))
	for _, namespace := range namespaces {
		out = append(out, mapSettingsNamespace(namespace))
	}
	return webapi.WebSettingsListResponse{Namespaces: out}
}

// mapSettingsNamespace projects effective preferences and reset references into the wire model.
func mapSettingsNamespace(namespace settings.ResolvedNamespace) webapi.WebResolvedSettingsNamespace {
	fields := make([]webapi.WebResolvedSettingField, 0, len(namespace.Fields))
	for i := range namespace.Fields {
		field := &namespace.Fields[i]
		fields = append(fields, webapi.WebResolvedSettingField{
			Key:                  field.Key,
			Kind:                 webapi.WebSettingValueKind(field.Kind),
			Value:                mapSettingValue(field.Value),
			Source:               webapi.WebSettingSource(field.Source),
			Explicit:             field.Explicit,
			InheritedValue:       mapSettingValue(field.InheritedValue),
			DefaultValue:         mapSettingValue(field.DefaultValue),
			AllowProjectOverride: field.AllowProjectOverride,
			AllowEmpty:           field.AllowEmpty,
		})
	}
	return webapi.WebResolvedSettingsNamespace{
		Namespace:  string(namespace.Namespace),
		Scope:      webapi.WebResolvedSettingsNamespaceScope(namespace.Scope),
		ProjectKey: namespace.ProjectKey.ToPointer(),
		Fields:     fields,
	}
}

// mapSettingValue preserves the active arm even when it represents a zero or empty value.
func mapSettingValue(value settings.Value) webapi.WebSettingValue {
	kind := webapi.WebSettingValueKind(value.Kind)
	result := webapi.WebSettingValue{
		Kind:            kind,
		StringValue:     nil,
		BoolValue:       nil,
		StringListValue: nil,
	}
	switch value.Kind {
	case settings.KindString:
		result.StringValue = &value.String
	case settings.KindBool:
		result.BoolValue = &value.Bool
	case settings.KindStringList:
		list := value.StringList
		if list == nil {
			list = []string{}
		}
		result.StringListValue = &list
	}
	return result
}
