import { ArrowLeftOutlined, ArrowRightOutlined, ArrowUpOutlined } from '@ant-design/icons';
import { useMutation } from '@tanstack/react-query';
import { Button } from 'antd';
import { inspectProjectPath } from '../../api/client';
import type { ProjectInspection } from '../../api/types';
import { useDelayedValue } from '../../state/useDelayedValue';
import { abbreviateHomePath } from '../../utils/format';
import {
  DirectoryPathInput,
  EmptyFolders,
  FolderFilter,
  useDirectoryBrowser,
} from '../ui/DirectoryBrowser';
import { EntityIcon } from '../ui/EntityIcon';
import { IconButton } from '../ui/ViewHeader';

// Labels for read-only directory navigation and selection.
const projectBack = 'Back to project';
const browseUp = 'Up one folder';
const browseFolder = (name: string) => `Browse ${name}`;
const hiddenFolders = 'Show hidden';
const hostFolders = 'Host folders';
const selectFolder = 'Select current folder';
const recentFolders = 'Recent folders';
const loadingFolders = 'Loading folders…';

/** A bounded directory browser that inspects the chosen path without registering it. */
export function LaunchBrowser({
  initialPath,
  homePath,
  recent,
  onSelect,
  onBack,
}: {
  /** Directory to browse first. */
  initialPath?: string;
  /** Home directory used to abbreviate paths. */
  homePath?: string;
  /** Existing directories returned in launch options. */
  recent: string[];
  /** Applies a successfully inspected folder to the launcher. */
  onSelect: (project: ProjectInspection) => void;
  /** Returns to the current project without changing it. */
  onBack: () => void;
}) {
  const browser = useDirectoryBrowser(initialPath);
  const { listing, path } = browser;
  const inspected = useMutation({ mutationFn: (path: string) => inspectProjectPath(path) });
  const directory = listing.data;
  const home = directory?.home_path || homePath;
  const busy = useDelayedValue(listing.isPending ? loadingFolders : undefined);
  const error = inspected.error ?? listing.error;

  function select(path: string) {
    // Bind selection to this mounted browser; a late reply cannot reopen a closed view.
    inspected.mutate(path, { onSuccess: onSelect });
  }

  function browse(next?: string) {
    inspected.reset();
    browser.browse(next);
  }

  return (
    <div className="sf-launch-browser">
      <div className="sf-project-toolbar">
        <IconButton label={projectBack} icon={<ArrowLeftOutlined />} onClick={onBack} />
        <IconButton
          label={browseUp}
          icon={<ArrowUpOutlined />}
          disabled={!directory?.parent_path}
          onClick={() => browse(directory?.parent_path)}
        />
        <DirectoryPathInput browser={browser} homePath={homePath} onBrowse={browse} />
        <label>
          <input
            type="checkbox"
            checked={browser.hidden}
            onChange={(event) => browser.setHidden(event.target.checked)}
          />{' '}
          {hiddenFolders}
        </label>
      </div>
      <FolderFilter browser={browser} />
      <section className="sf-project-list" aria-label={hostFolders}>
        {busy && <small role="status">{busy}</small>}
        {!!recent.length && <div className="sf-picker-group">{recentFolders}</div>}
        {recent.map((item) => (
          <div className="sf-project-browser-row" key={item}>
            <button
              type="button"
              className="sf-project-pick"
              title={item}
              disabled={inspected.isPending}
              onClick={() => select(item)}
            >
              <EntityIcon kind="project" />{' '}
              <span className="sf-project-ellipsis">{abbreviateHomePath(item, home)}</span>
            </button>
          </div>
        ))}
        {browser.matches.visible.map((entry) => (
          <div className="sf-project-browser-row" key={entry.path}>
            <button
              type="button"
              className="sf-project-pick"
              disabled={inspected.isPending}
              title={entry.path}
              onClick={() => select(entry.path)}
            >
              <EntityIcon kind="project" />{' '}
              <span className="sf-project-ellipsis">{entry.name}</span>
            </button>
            <IconButton
              label={browseFolder(entry.name)}
              icon={<ArrowRightOutlined />}
              onClick={() => browse(entry.path)}
            />
          </div>
        ))}
        {(!recent.length || browser.filter.trim()) && <EmptyFolders browser={browser} />}
      </section>
      <div className="sf-project-browser-hint">
        {error && (
          <small role="alert" className="sf-launch-diagnostic">
            {error.message}
          </small>
        )}
        <Button
          type="text"
          size="small"
          disabled={!directory || inspected.isPending || browser.typed !== undefined}
          onClick={() => select(path)}
        >
          {selectFolder}
        </Button>
      </div>
    </div>
  );
}
