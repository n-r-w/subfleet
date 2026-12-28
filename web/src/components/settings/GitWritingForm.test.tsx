import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { SettingsSchemas } from '../../api/settings';
import { GitWritingForm } from './GitWritingForm';

afterEach(() => vi.unstubAllGlobals());

// In both scopes, writing an empty string is distinct from resetting to inheritance.
it.each([undefined, 'project/key'])(
  'saves explicit empties and validates reset in scope %s',
  async (project) => {
    // Arrange
    const stringValue = (string_value: string) => ({ kind: 'string' as const, string_value });
    const field: SettingsSchemas['WebResolvedSettingField'] = {
      key: 'instructions',
      kind: 'string',
      value: stringValue(project ? 'Inherited instructions\nSecond line' : 'Old instructions'),
      source: 'global',
      explicit: !project,
      inherited_value: stringValue(project ? 'Inherited instructions\nSecond line' : ''),
      default_value: stringValue(''),
      allow_project_override: true,
      allow_empty: true,
    };
    const namespace: SettingsSchemas['WebResolvedSettingsNamespace'] = {
      namespace: 'git.commit',
      scope: project ? 'project' : 'global',
      project_key: project,
      fields: [field],
    };
    let current = namespace;
    let validate = false;
    const patch = vi.fn();
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input, options) => {
        if (String(input).endsWith('/writing-backends')) return Response.json({ backends: [] });
        if (options?.method === 'PATCH') {
          const body = JSON.parse(options.body);
          patch(String(input), body);
          if (validate)
            return Response.json(
              {
                error: 'Invalid settings',
                code: 'validation_failed',
                field_errors: [{ field: 'instructions', message: 'Rejected instructions' }],
              },
              { status: 400 },
            );
          current = {
            ...namespace,
            fields: [{ ...field, explicit: true, value: body.values.instructions }],
          };
          return Response.json(current);
        }
        return Response.json({ namespaces: [current] });
      }),
    );
    const close = vi.fn();
    render(
      <QueryClientProvider client={new QueryClient()}>
        <GitWritingForm project={project} onClose={project ? close : undefined} />
      </QueryClientProvider>,
    );
    // Act
    const input = await screen.findByRole('textbox', { name: 'Instructions' });
    const save = screen.getByRole('button', { name: 'Save' });
    if (project) {
      expect(input).toHaveValue('Inherited instructions\nSecond line');
      expect(screen.queryByText(/Inherited: Inherited instructions/)).toBeNull();
      fireEvent.click(screen.getByRole('button', { name: 'Close' }));
      expect(close).toHaveBeenCalledOnce();
      fireEvent.click(screen.getByRole('button', { name: 'Set explicitly: Instructions' }));
      expect(save).toBeEnabled();
    }
    fireEvent.change(input, { target: { value: '' } });
    fireEvent.click(save);
    // Assert
    const base = project ? '/api/v1/web/projects/project%2Fkey/settings' : '/api/v1/web/settings';
    await waitFor(() =>
      expect(patch).toHaveBeenCalledWith(`${base}/git.commit`, {
        values: { instructions: stringValue('') },
        reset: [],
      }),
    );
    await waitFor(() => expect(save).toBeDisabled());
    expect(input).toHaveValue('');
    // Act
    validate = true;
    fireEvent.click(
      screen.getByRole('button', {
        name: `${project ? 'Reset to inherited' : 'Reset'}: Instructions`,
      }),
    );
    fireEvent.click(save);
    // Assert
    expect(await screen.findByText('Rejected instructions')).toBeVisible();
    expect(patch).toHaveBeenLastCalledWith(`${base}/git.commit`, {
      values: {},
      reset: ['instructions'],
    });
  },
);
