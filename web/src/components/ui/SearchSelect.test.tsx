import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { SearchSelect } from './SearchSelect';

const options = [
  { value: 'all', label: 'All' },
  { value: 'active', label: 'Running' },
  { value: 'completed', label: 'Completed' },
];

describe('SearchSelect keyboard selection', () => {
  // Verifies Tab selects the highlighted item in a non-searchable dropdown and restores focus to the trigger.
  it('accepts the highlighted option on Tab and restores trigger focus when searchable is false', async () => {
    // Arrange a status-like non-searchable dropdown.
    const onChange = vi.fn();
    render(
      <SearchSelect
        searchable={false}
        aria-label="Filter by status"
        value="all"
        options={options}
        onChange={onChange}
      />,
    );

    // Act by opening the list, moving down to Running, and pressing Tab.
    const combobox = screen.getByRole('combobox', { name: 'Filter by status' });
    fireEvent.mouseDown(combobox);
    const listbox = await screen.findByRole('listbox');
    fireEvent.keyDown(listbox, { key: 'ArrowDown' });
    const tabEvent = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    fireEvent(listbox, tabEvent);

    // Assert Running is selected, Tab did not jump focus, focus returned to the combobox, and the dropdown closed.
    expect(tabEvent.defaultPrevented).toBe(true);
    expect(onChange).toHaveBeenCalledWith('active', options[1]);
    expect(combobox).toHaveFocus();
    await waitFor(() => expect(combobox).toHaveAttribute('aria-expanded', 'false'));
  });

  // Verifies Tab on the open combobox itself accepts the highlighted option before focus moves into the portal.
  it('accepts the highlighted option on Tab fired on the open combobox', async () => {
    // Arrange an open dropdown whose focus is still on the combobox trigger.
    const onChange = vi.fn();
    render(
      <SearchSelect
        searchable={false}
        aria-label="Filter by status"
        value="all"
        options={options}
        onChange={onChange}
      />,
    );

    // Act by opening the dropdown, stepping down once, and pressing Tab on the combobox.
    const combobox = screen.getByRole('combobox', { name: 'Filter by status' });
    fireEvent.mouseDown(combobox);
    await screen.findByRole('listbox');
    fireEvent.keyDown(combobox, { key: 'ArrowDown' });
    const tabEvent = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    fireEvent(combobox, tabEvent);

    // Assert Running is chosen and focus stays on the combobox.
    expect(tabEvent.defaultPrevented).toBe(true);
    expect(onChange).toHaveBeenCalledWith('active', options[1]);
    expect(combobox).toHaveFocus();
  });

  // Verifies Tab selects the filtered match in a searchable dropdown, restores focus, and ignores Shift+Tab.
  it('accepts the highlighted filtered option on Tab and restores trigger focus when searchable is true', async () => {
    // Arrange a searchable dropdown such as Model or Project.
    const onChange = vi.fn();
    render(
      <SearchSelect
        aria-label="Model"
        searchPlaceholder="Filter models"
        value="all"
        options={options}
        onChange={onChange}
      />,
    );

    // Act by opening the dropdown, filtering to Completed, pressing Shift+Tab first, then Tab.
    const combobox = screen.getByRole('combobox', { name: 'Model' });
    fireEvent.mouseDown(combobox);
    const search = await screen.findByLabelText('Filter models');
    fireEvent.change(search, { target: { value: 'comp' } });
    fireEvent.keyDown(search, { key: 'Tab', shiftKey: true });
    expect(onChange).not.toHaveBeenCalled();

    const tabEvent = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    fireEvent(search, tabEvent);

    // Assert Completed is chosen, default traversal was prevented, and focus returned to the combobox.
    expect(tabEvent.defaultPrevented).toBe(true);
    expect(onChange).toHaveBeenCalledWith('completed', options[2]);
    expect(combobox).toHaveFocus();
  });

  // Verifies Tab on an empty search result closes the dropdown without swallowing focus traversal.
  it('closes without swallowing Tab when filtering leaves no matches', async () => {
    // Arrange an open searchable dropdown filtered to zero matches.
    const onChange = vi.fn();
    render(
      <SearchSelect
        aria-label="Model"
        searchPlaceholder="Filter models"
        value="all"
        options={options}
        onChange={onChange}
      />,
    );
    const combobox = screen.getByRole('combobox', { name: 'Model' });
    fireEvent.mouseDown(combobox);
    const search = await screen.findByLabelText('Filter models');
    fireEvent.change(search, { target: { value: 'zzzz' } });
    expect(screen.getByText('No matches')).toBeInTheDocument();

    // Act by pressing Tab while no option is selectable.
    const tabEvent = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    fireEvent(search, tabEvent);

    // Assert Tab was not swallowed, nothing was selected, and the popup closed.
    expect(tabEvent.defaultPrevented).toBe(false);
    expect(onChange).not.toHaveBeenCalled();
    await waitFor(() => expect(combobox).toHaveAttribute('aria-expanded', 'false'));
  });

  // Verifies Escape closes the dropdown and returns focus to the combobox trigger.
  it('restores trigger focus when dismissed with Escape', async () => {
    // Arrange an open searchable dropdown.
    render(
      <SearchSelect
        aria-label="Model"
        searchPlaceholder="Filter models"
        value="all"
        options={options}
      />,
    );
    const combobox = screen.getByRole('combobox', { name: 'Model' });
    fireEvent.mouseDown(combobox);
    const search = await screen.findByLabelText('Filter models');

    // Act by pressing Escape inside the search field.
    fireEvent.keyDown(search, { key: 'Escape' });

    // Assert the popup closes and focus returns to the combobox.
    expect(combobox).toHaveFocus();
    await waitFor(() => expect(combobox).toHaveAttribute('aria-expanded', 'false'));
  });

  // Pointer selection closes the focused popup before the parent handles a later Escape.
  it('returns focus from the popup search after pointer selection', async () => {
    // Arrange a searchable dropdown with the popup search focused.
    const onChange = vi.fn();
    render(<SearchSelect aria-label="Project" value="all" options={options} onChange={onChange} />);
    const combobox = screen.getByRole('combobox', { name: 'Project' });
    fireEvent.mouseDown(combobox);
    const search = await screen.findByPlaceholderText('Search…');
    await waitFor(() => expect(search).toHaveFocus());

    // Act by selecting an option with the pointer.
    fireEvent.click(screen.getByRole('option', { name: 'Running' }));

    // Assert keyboard navigation resumes from the closed trigger, not a disappearing popup.
    expect(onChange).toHaveBeenCalledWith('active', options[1]);
    expect(combobox).toHaveAttribute('aria-expanded', 'false');
    expect(combobox).toHaveFocus();
  });

  // Verifies Tab keeps normal focus navigation when the dropdown is closed.
  it('does not intercept Tab when closed', () => {
    // Arrange a closed dropdown.
    const onChange = vi.fn();
    render(
      <SearchSelect
        searchable={false}
        aria-label="Filter by status"
        value="all"
        options={options}
        onChange={onChange}
      />,
    );

    // Act by pressing Tab on the closed combobox.
    const combobox = screen.getByRole('combobox', { name: 'Filter by status' });
    const tabEvent = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    fireEvent(combobox, tabEvent);

    // Assert focus traversal is not blocked and no selection occurred.
    expect(tabEvent.defaultPrevented).toBe(false);
    expect(onChange).not.toHaveBeenCalled();
  });
});
