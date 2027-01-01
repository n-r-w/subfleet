import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { SettingsSchemas } from '../../api/settings';
import { globalPreferences, projectPreferences } from '../../test/projectSettings';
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
        return Response.json({ namespaces: [current, { ...namespace, namespace: 'git.review' }] });
      }),
    );

    render(
      <QueryClientProvider client={new QueryClient()}>
        {project ? projectPreferences(project, 'git') : globalPreferences('git')}
      </QueryClientProvider>,
    );
    // Act
    const input = await screen.findByRole('textbox', { name: 'Instructions' });
    const save = screen.getByRole('button', { name: 'Save' });
    const preview = screen
      .getAllByText('View full prompt')
      .find((node) => !node.closest('[hidden]'))
      ?.closest('details');
    expect(preview?.open).toBe(Boolean(project));
    if (project) {
      expect(input).toHaveValue('Inherited instructions\nSecond line');
      fireEvent.change(input, { target: { value: 'Temporary' } });
      fireEvent.click(screen.getByRole('button', { name: 'Reset to inherited: Instructions' }));
      expect(save).toBeDisabled();
      expect(screen.queryByText(/Inherited: Inherited instructions/)).toBeNull();
    }
    fireEvent.change(input, { target: { value: '' } });
    expect(save).toBeEnabled();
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
    fireEvent.click(screen.getByRole('radio', { name: 'MR / PR' }));
    fireEvent.click(save);
    // Assert
    await waitFor(() => expect(screen.getByText('Rejected instructions')).toBeVisible());
    expect(input).toHaveAttribute('aria-invalid', 'true');
    expect(input).toHaveClass('ant-input-status-error');
    expect(patch).toHaveBeenLastCalledWith(`${base}/git.commit`, {
      values: {},
      reset: ['instructions'],
    });
  },
);

// Thinking quick chips update the field and View full prompt frames live edits between fixed contract parts.
it('applies thinking quick chips and previews the full prompt live', async () => {
  // Arrange global commit and review namespaces with default fields.
  const stringValue = (string_value: string) => ({ kind: 'string' as const, string_value });
  const field = (key: string, val: string): SettingsSchemas['WebResolvedSettingField'] => ({
    key,
    kind: 'string',
    value: stringValue(val),
    source: 'default',
    explicit: false,
    inherited_value: stringValue(val),
    default_value: stringValue(val),
    allow_project_override: true,
    allow_empty: true,
  });
  const makeNamespace = (
    namespace: 'git.commit' | 'git.review',
    instructions: string,
  ): SettingsSchemas['WebResolvedSettingsNamespace'] => ({
    namespace,
    scope: 'global',
    fields: [
      field('backend', ''),
      field('model', ''),
      field('thinking', ''),
      field('instructions', instructions),
    ],
  });
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input) => {
      if (String(input).endsWith('/writing-backends'))
        return Response.json({ backends: [{ name: 'pi', available: true }] });
      return Response.json({
        namespaces: [
          makeNamespace('git.commit', 'Use Conventional Commits.'),
          makeNamespace('git.review', 'Summarize key changes.'),
        ],
      });
    }),
  );

  render(
    <QueryClientProvider client={new QueryClient()}>
      <GitWritingForm />
    </QueryClientProvider>,
  );

  // Act by clicking a thinking chip, expanding View full prompt, and editing instructions.
  const thinking = await screen.findByRole('textbox', { name: 'Thinking' });
  expect(thinking).toHaveAttribute('placeholder', 'CLI default');
  fireEvent.click(screen.getByRole('button', { name: 'low' }));
  expect(thinking).toHaveValue('low');

  const visibleSummary = () =>
    screen
      .getAllByText('View full prompt')
      .find((node) => !node.closest('[hidden]')) as HTMLElement;
  const summary = visibleSummary();
  fireEvent.click(summary);
  const instructions = screen.getByRole('textbox', { name: 'Instructions' });
  fireEvent.change(instructions, { target: { value: '  Custom commit style.\n' } });

  // Assert the full prompt frames trimmed live instructions before the trailing divider and output contract.
  const preview = summary.closest('details') as HTMLElement;
  expect(preview).not.toBeNull();
  const pre = preview.querySelector('pre') as HTMLElement;
  expect(pre).not.toBeNull();
  const [beforeCommit, afterCommit] = (pre.textContent ?? '').split('\n\n---\n');
  expect(afterCommit).toBeTruthy();
  expect(beforeCommit?.endsWith('Custom commit style.')).toBe(true);
  expect(afterCommit).not.toContain('Custom commit style.');
  expect(pre.querySelectorAll('.sf-git-prompt-fixed')).toHaveLength(2);

  // Act by clearing instructions to whitespace only.
  fireEvent.change(instructions, { target: { value: '   \n  ' } });

  // Assert blank instructions omit the divider while retaining the fixed prompt blocks.
  expect(pre.textContent).not.toContain('\n\n---\n');
  expect(pre.textContent).not.toContain('Custom commit style.');
  expect(pre.querySelectorAll('.sf-git-prompt-fixed')).toHaveLength(2);

  // Assert a single shared section switcher remains mounted and announces unsaved sub-sections.
  expect(document.querySelectorAll('[role="radiogroup"]')).toHaveLength(1);
  const switcher = screen.getByRole('radiogroup', { name: 'Writing preferences' });
  expect(switcher).toHaveAttribute('aria-description', 'Unsaved changes in Commit');

  // Act by focusing and clicking the MR / PR radio, then verifying it retains focus and displays its preview.
  const mrRadio = within(switcher).getByRole('radio', { name: 'MR / PR' });
  act(() => {
    mrRadio.focus();
  });
  fireEvent.click(mrRadio);
  expect(mrRadio).toBeChecked();
  expect(mrRadio).toHaveFocus();
  const reviewSummary = visibleSummary();
  fireEvent.click(reviewSummary);
  const reviewPre = (reviewSummary.closest('details') as HTMLElement).querySelector(
    'pre',
  ) as HTMLElement;

  // Assert the MR / PR preview frames its instructions ahead of the divider and trailing output contract.
  const [beforeReview, afterReview] = (reviewPre.textContent ?? '').split('\n\n---\n');
  expect(afterReview).toBeTruthy();
  expect(beforeReview?.endsWith('Summarize key changes.')).toBe(true);
  expect(afterReview).not.toContain('Summarize key changes.');
  expect(reviewPre.querySelectorAll('.sf-git-prompt-fixed')).toHaveLength(2);
});

// Resetting a project override labels the pending state as Inherited rather than Default before saving.
it('labels pending project resets as Inherited when restoring a custom global value', async () => {
  // Arrange a project override sitting on top of a customized global model.
  const stringValue = (string_value: string) => ({ kind: 'string' as const, string_value });
  const field: SettingsSchemas['WebResolvedSettingField'] = {
    key: 'model',
    kind: 'string',
    value: stringValue('project-model'),
    source: 'project',
    explicit: true,
    inherited_value: stringValue('global-model'),
    default_value: stringValue(''),
    allow_project_override: true,
    allow_empty: true,
  };
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input) => {
      if (String(input).endsWith('/writing-backends')) return Response.json({ backends: [] });
      return Response.json({
        namespaces: [
          { namespace: 'git.commit', scope: 'project', project_key: 'p', fields: [field] },
        ],
      });
    }),
  );

  render(
    <QueryClientProvider client={new QueryClient()}>
      <GitWritingForm project="p" />
    </QueryClientProvider>,
  );

  // Act by resetting the project override before saving.
  const input = await screen.findByRole('textbox', { name: 'Model' });
  expect(input).toHaveValue('project-model');
  fireEvent.click(screen.getByRole('button', { name: 'Reset to inherited: Model' }));

  // Assert the restored global value is labeled Inherited rather than Default.
  expect(input).toHaveValue('global-model');
  expect(screen.getByText('Inherited')).toBeVisible();
  expect(screen.queryByText('Default')).toBeNull();
});
