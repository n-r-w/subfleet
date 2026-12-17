import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { ProjectSummary } from '../api/types';
import { ProjectsPane } from './ProjectsPane';

const PROJECTS: ProjectSummary[] = [
  {
    key: 'p_1',
    name: 'subfleet-go',
    path: '/home/user/dev/subfleet-go',
    kind: 'git',
    total_count: 163,
    active_count: 1,
    error_count: 0,
    fault_count: 0,
    latest_activity_at: '2026-12-17T13:19:55Z',
  },
  {
    key: 'p_2',
    name: 'repo',
    path: '/tmp/astra-oe-bench/oe01/repo',
    kind: 'git',
    total_count: 1,
    active_count: 0,
    error_count: 0,
    fault_count: 0,
    latest_activity_at: '2026-12-16T22:56:00Z',
  },
  {
    key: 'p_3',
    name: 'repo',
    path: '/tmp/astra-oe-bench/oe03/repo',
    kind: 'git',
    total_count: 1,
    active_count: 0,
    error_count: 0,
    fault_count: 0,
    latest_activity_at: '2026-12-16T22:54:00Z',
  },
];

describe('ProjectsPane quick filter', () => {
  // Verifies instant case-insensitive filtering by project name and path with count update and reset.
  it('filters projects by name or path and lets the user clear an empty filter', () => {
    const onSelectProject = vi.fn();
    render(
      <ProjectsPane
        projects={PROJECTS}
        selectedProjectKey="p_1"
        isLoading={false}
        onSelectProject={onSelectProject}
      />,
    );

    const input = screen.getByLabelText('Filter projects');

    // Act filter by name substring.
    fireEvent.change(input, { target: { value: 'SUBFLEET' } });

    // Assert only matching project remains and count shows filtered / total.
    expect(screen.getByText('subfleet-go')).toBeInTheDocument();
    expect(screen.queryByText('/tmp/astra-oe-bench/oe01/repo')).not.toBeInTheDocument();
    expect(screen.getByText('1 / 3')).toBeInTheDocument();

    // Act filter by path disambiguator for identically named repos.
    fireEvent.change(input, { target: { value: 'oe03' } });
    expect(screen.getByText('/tmp/astra-oe-bench/oe03/repo')).toBeInTheDocument();
    expect(screen.queryByText('/tmp/astra-oe-bench/oe01/repo')).not.toBeInTheDocument();

    // Act enter non-matching filter and click Clear filter.
    fireEvent.change(input, { target: { value: 'does-not-exist' } });
    expect(screen.getByText('No matching projects.')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /clear filter/i }));
    expect(screen.getByText('subfleet-go')).toBeInTheDocument();
    expect(screen.getByText('3')).toBeInTheDocument();
  });
});
