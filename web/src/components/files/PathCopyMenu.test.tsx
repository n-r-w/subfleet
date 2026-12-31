import { fireEvent, render, screen } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { afterEach, expect, it, vi } from 'vitest';
import { ExternalEditorProvider } from '../../state/useExternalEditor';
import { FeedbackProvider } from '../ui/FeedbackProvider';
import { PathCopyMenu } from './PathCopyMenu';

// A line selection changes both labels and exact reference text, including manual fallback.
it('copies a relative reference and offers manual copy when the clipboard is denied', async () => {
  // Arrange a long path with a selected line range and clipboard denial on the second copy.
  const baseDir = '/repo';
  const relative = `${'directory/'.repeat(8)}file.ts#L18-L26`;
  const writeText = vi.fn().mockResolvedValueOnce(undefined).mockRejectedValueOnce(Error('denied'));
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
  render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <FeedbackProvider>
        <ExternalEditorProvider>
          <PathCopyMenu
            baseDir={baseDir}
            absPath={`${baseDir}/${relative.split('#')[0]}`}
            lineRange={{ start: 18, end: 26 }}
          />
        </ExternalEditorProvider>
      </FeedbackProvider>
    </ConfigProvider>,
  );
  // Act by choosing the relative reference.
  const trigger = screen.getByRole('button', { name: 'Copy line reference' });
  fireEvent.click(trigger);
  const item = await screen.findByRole('menuitem', { name: 'Copy relative line reference' });
  // Assert the preview retains the filename and range while copying the full value.
  expect(screen.queryByRole('menuitem', { name: /^Open in / })).toBeNull();
  expect(item).toHaveTextContent('file.ts#L18-L26');
  expect(screen.getByRole('menuitem', { name: 'Copy relative path' })).not.toHaveTextContent('#L');
  fireEvent.click(item);
  expect(writeText).toHaveBeenLastCalledWith(relative);
  // Act by requesting the absolute reference after clipboard access is lost.
  fireEvent.click(trigger);
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy absolute line reference' }));
  // Assert manual copy still contains the original complete reference.
  expect(await screen.findByRole('textbox', { name: 'Text to copy' })).toHaveValue(
    `${baseDir}/${relative}`,
  );
});

afterEach(() => vi.unstubAllGlobals());
