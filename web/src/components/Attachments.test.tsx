import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Attachments } from './Attachments';

describe('Attachments lightbox', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('opens persisted images in an in-page modal with navigation, download, new-tab, and Escape dismiss', async () => {
    // Arrange two persisted image attachments.
    const images = [
      { id: 'img-1', media_type: 'image/png', size: 100, width: 10, height: 10 },
      { id: 'img-2', media_type: 'image/png', size: 200, width: 20, height: 20 },
    ];
    render(<Attachments task="task-1" images={images} />);

    // Assert thumbnails are buttons rather than external _blank links.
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
    const file = new File(['GIF'], 'anim.gif', { type: 'image/gif' });
    const remove = vi.fn();
    render(<Attachments task="task-1" images={[{ id: 'gif', file }]} remove={remove} />);

    // Assert a readable filename and a distinct removal action remain available.
    expect(screen.getByText('anim.gif')).toBeVisible();
    expect(screen.queryByRole('button', { name: /Preview/ })).not.toBeInTheDocument();
    const button = screen.getByRole('button', { name: 'Remove image 1' });
    expect(button).toHaveAttribute('title', 'Remove image 1');

    // Act and assert that removal targets only this attachment.
    fireEvent.click(button);
    expect(remove).toHaveBeenCalledExactlyOnceWith(0);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('previews a draft File attachment in-page with its filename and blob URL', async () => {
    // Arrange a valid PNG draft file with mocked object URL lifecycle.
    const pngBytes = new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 0]);
    const file = new File([pngBytes], 'diagram.png', { type: 'image/png' });
    const createURL = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:mock/diagram');
    const revokeURL = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
    const { unmount } = render(<Attachments task="task-1" images={[{ id: 'draft-1', file }]} />);

    // Act: open the preview trigger for the draft file.
    const trigger = await screen.findByRole('button', { name: 'Preview diagram.png' });
    fireEvent.click(trigger);

    // Assert modal uses the blob URL and filename without navigation or prev/next controls.
    const dialog = await screen.findByRole('dialog');
    expect(createURL).toHaveBeenCalledWith(file);
    expect(within(dialog).getByText('diagram.png')).toBeInTheDocument();
    expect(within(dialog).queryByRole('button', { name: 'Next image' })).toBeNull();
    expect(within(dialog).getByRole('link', { name: 'Download' })).toHaveAttribute(
      'download',
      'diagram.png',
    );
    expect(within(dialog).getByRole('link', { name: 'Open in new tab' })).toHaveAttribute(
      'href',
      'blob:mock/diagram',
    );
    unmount();
    expect(revokeURL).toHaveBeenCalledWith('blob:mock/diagram');
  });
});
