import type { components } from './schema.gen';
import { ApiError, jsonBody, type ParsedError, requestJson, webUrl } from './transport';

/** Generated settings wire models. */
export type SettingsSchemas = components['schemas'];

/** Known settings diagnostics, including atomic field-validation failure. */
type SettingsErrorCode = SettingsSchemas['WebSettingsError']['code'] | 'validation_failed';

/** Coded settings failure with the original API message. */
export class SettingsApiError extends ApiError {
  constructor(
    status: number,
    message: string,
    /** Settings error code when available. */ readonly code?: SettingsErrorCode,
  ) {
    super(status, message);
    this.name = 'SettingsApiError';
  }
}

/** Atomically rejected edit with field-level diagnostics. */
export class SettingsValidationError extends SettingsApiError {
  constructor(
    status: number,
    message: string,
    /** Errors attributable to individual fields. */ readonly field_errors: SettingsSchemas['WebSettingFieldError'][],
  ) {
    super(status, message, 'validation_failed');
    this.name = 'SettingsValidationError';
  }
}

/** Interprets settings failures without replacing the server diagnostic. */
function settingsError(status: number, detail: ParsedError) {
  return detail.code === 'validation_failed' && Array.isArray(detail.field_errors)
    ? new SettingsValidationError(status, detail.error, detail.field_errors)
    : new SettingsApiError(status, detail.error, detail.code as SettingsErrorCode | undefined);
}

/** Settings resource for a global or project scope. */
function settingsUrl(project?: string, namespace?: string) {
  return `${webUrl}${project ? `/projects/${encodeURIComponent(project)}` : ''}/settings${namespace ? `/${encodeURIComponent(namespace)}` : ''}`;
}

/** Reads resolved settings including inheritance and explicitness. */
export function fetchSettings(project?: string, signal?: AbortSignal) {
  return requestJson<SettingsSchemas['WebSettingsListResponse']>(
    settingsUrl(project),
    { signal, cache: 'no-store' },
    settingsError,
  );
}

/** Updates one namespace atomically; empty values remain explicit. */
export function patchSettings(
  namespace: string,
  patch: SettingsSchemas['WebSettingsPatchRequest'],
  project?: string,
) {
  return requestJson<SettingsSchemas['WebResolvedSettingsNamespace']>(
    settingsUrl(project, namespace),
    jsonBody(patch, 'PATCH'),
    settingsError,
  );
}

/** Removes all explicit values in a namespace at the specified scope. */
export function resetSettings(namespace: string, project?: string) {
  return requestJson<SettingsSchemas['WebResolvedSettingsNamespace']>(
    settingsUrl(project, namespace),
    { method: 'DELETE' },
    settingsError,
  );
}
