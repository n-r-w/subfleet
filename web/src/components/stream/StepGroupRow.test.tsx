import { render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { buildEntryPreview } from '../../utils/format';
import { StepGroupRow } from './StepGroupRow';

// A collapsed step group shows the active tool's preview even without inline arguments.
it('shows the authoritative preview of a deferred active step', () => {
  // Arrange a pending session tool with a summary but no local payload.
  const activePreview = buildEntryPreview(
    {
      index: 4,
      kind: 'tool',
      hidden: false,
      turn_number: 1,
      created_at: '2026-01-01T00:00:00Z',
      status: 'success',
      tool_name: 'read',
      tool_payload_deferred: true,
      tool_preview: 'read from project',
    },
    {},
  );

  // Act by rendering the collapsed group.
  render(
    <StepGroupRow
      steps={[{ name: 'read', pending: true, activePreview }]}
      expanded={false}
      onToggle={vi.fn()}
    />,
  );

  // Assert the operator still sees the active tool's context.
  expect(screen.getByRole('button', { name: /read from project/ })).toBeVisible();
});
