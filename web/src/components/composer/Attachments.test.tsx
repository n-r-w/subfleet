import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Attachments } from './Attachments';

describe('Attachments lightbox', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  // Loaded stored images can be opened, navigated, downloaded, or opened separately.
  it('opens persisted images in an in-page modal with navigation, download, new-tab, and Escape dismiss', async () => {
    // Arrange two persisted image attachments.
    const images = [
      { id: 'img-1', media_type: 'image/png', size: 100, width: 10, height: 10 },
      { id: 'img-2', media_type: 'image/png', size: 200, width: 20, height: 20 },
    ];
    render(<Attachments task="task-1" images={images} />);

    // Act: finish loading the thumbnails and open the first image.
    for (const thumbnail of screen.getAllByRole('img')) fireEvent.load(thumbnail);
    expect(screen.queryByRole('link')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Preview Attachment 1' }));

    // Assert modal renders full image, toolbar actions, and group counter.
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText('Attachment 1 (1 / 2)')).toBeInTheDocument();
    const download = within(dialog).getByRole('link', { name: 'Download' });
    expect(download).toHaveAttribute('download', 'attachment-1');
    const newTab = within(dialog).getByRole('link', { name: 'Open in new tab' });
    expect(newTab).toHaveAttribute('target', '_blank');
    expect(within(dialog).getByRole('img', { name: 'Attachment 1' })).toHaveAttribute(
      'src',
      download.getAttribute('href'),
    );

    // Act: navigate next with button and back with ArrowLeft, then right with ArrowRight.
    fireEvent.click(within(dialog).getByRole('button', { name: 'Next image' }));
    expect(await within(dialog).findByText('Attachment 2 (2 / 2)')).toBeInTheDocument();
    fireEvent.keyDown(window, { key: 'ArrowLeft' });
    expect(await within(dialog).findByText('Attachment 1 (1 / 2)')).toBeInTheDocument();
    fireEvent.keyDown(window, { key: 'ArrowRight' });
    expect(await within(dialog).findByText('Attachment 2 (2 / 2)')).toBeInTheDocument();

    // Act: dismiss modal with Escape (jsdom does not fire animationend to unmount rc-dialog).
    fireEvent.keyDown(dialog, { key: 'Escape' });
    await waitFor(() =>
      expect(!screen.queryByRole('dialog') || dialog.classList.contains('ant-zoom-leave')).toBe(
        true,
      ),
    );
  });

  // Unsupported local files can be identified and removed without opening a preview.
  it('offers a named remove control beside an unsupported filename', () => {
    // Arrange an unsupported draft file.
    const file = new File(['text'], 'notes.txt', { type: 'text/plain' });
    const remove = vi.fn();
    render(<Attachments task="task-1" images={[{ id: 'notes', file }]} remove={remove} />);

    // Assert a readable filename, error state class, and a distinct removal action remain available.
    expect(screen.getByText('notes.txt')).toBeVisible();
    expect(screen.getByText('notes.txt').closest('.sf-preview-unavailable')).toHaveClass(
      'sf-preview-invalid',
    );
    expect(screen.queryByRole('button', { name: /Preview/ })).not.toBeInTheDocument();
    const button = screen.getByRole('button', { name: 'Remove image 1' });
    expect(button).toHaveAttribute('title', 'Remove image 1');

    // Act and assert that removal targets only this attachment.
    fireEvent.click(button);
    expect(remove).toHaveBeenCalledExactlyOnceWith(0);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  // Only local blobs with passive raster MIME types can open as top-level documents.
  it.each([
    ['diagram.webp', 'image/webp', true],
    ['diagram.png', 'application/octet-stream', false],
    ['diagram.svg', 'image/svg+xml;charset=utf-8', false],
  ] as const)('previews and downloads %s without unsafe navigation', async (name, type, newTab) => {
    // Arrange a draft attachment with mocked object URL lifecycle.
    const file = new File(['image'], name, { type });
    const createURL = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:mock/diagram');
    const revokeURL = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
    const { unmount } = render(<Attachments task="task-1" images={[{ id: 'draft-1', file }]} />);

    // Act: finish decoding the thumbnail and open it.
    const thumbnail = await screen.findByRole('img', { name: 'Attachment 1' });
    fireEvent.load(thumbnail);
    fireEvent.click(screen.getByRole('button', { name: `Preview ${name}` }));

    // Assert modal uses the blob URL and filename without navigation or prev/next controls.
    const dialog = await screen.findByRole('dialog');
    expect(createURL).toHaveBeenCalledWith(file);
    expect(within(dialog).getByText(name)).toBeInTheDocument();
    expect(within(dialog).queryByRole('button', { name: 'Next image' })).toBeNull();
    expect(within(dialog).getByRole('link', { name: 'Download' })).toHaveAttribute(
      'download',
      name,
    );
    const open = within(dialog).queryByRole('link', { name: 'Open in new tab' });
    if (newTab) expect(open).toHaveAttribute('href', 'blob:mock/diagram');
    else expect(open).toBeNull();
    unmount();
    expect(revokeURL).toHaveBeenCalledWith('blob:mock/diagram');
  });

  // A stored image must decode before it joins the lightbox; failed bytes stay downloadable.
  it('excludes a pending or failed stored HEIC and offers direct download after failure', async () => {
    // Arrange a stored WebP and HEIC pair.
    const webp = { id: 'webp', media_type: 'image/webp', size: 100, width: 10, height: 10 };
    const heic = { ...webp, id: 'heic', media_type: 'image/heic' };
    render(<Attachments task="task-1" images={[webp, heic]} />);
    const pending = screen.getByRole('img', { name: 'Attachment 2' });

    // Act: finish only the WebP and open it while the HEIC is still pending.
    fireEvent.load(screen.getByRole('img', { name: 'Attachment 1' }));
    fireEvent.click(screen.getByRole('button', { name: 'Preview Attachment 1' }));

    // Assert the pending HEIC is not a slide.
    const dialog = within(await screen.findByRole('dialog'));
    expect(dialog.queryByRole('button', { name: 'Next image' })).toBeNull();

    // Act: decoding fails for the HEIC.
    fireEvent.error(pending);

    // Assert it stays out of the viewer, shows format context without error styling, and offers download.
    expect(dialog.queryByRole('button', { name: 'Next image' })).toBeNull();
    fireEvent.click(dialog.getByRole('button', { name: 'Close' }));
    const download = await screen.findByRole('link', { name: 'Download Attachment 2' });
    expect(download).toHaveAttribute('download');
    expect(download).toHaveAttribute('href', '/api/v1/web/tasks/task-1/images/heic');
    const tile = download.closest('.sf-preview-unavailable');
    expect(tile).not.toHaveClass('sf-preview-invalid');
    expect(tile).toHaveTextContent('HEIC');
  });
});
