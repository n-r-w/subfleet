import { MenuOutlined } from '@ant-design/icons';
import { Input } from 'antd';
import { useContext, useState } from 'react';
import { useNavigate, useParams, useSearchParams } from 'react-router';
import type { DiffOptions } from '../../api/client';
import type { WorkspaceTarget } from '../../api/types';
import { buildDiffRoute, type DiffSelection, parseDiffSelection } from '../../state/diffRoute';
import { ThemeModeContext } from '../../state/theme';
import { IconButton } from '../ui/ViewHeader';
import { ChangesTree } from './ChangesTree';
import { DiffView } from './DiffView';
import { Problem, useCheckout } from './useCheckout';

/** A direct route has no authority until its checkout can be verified by the daemon. */
export function DiffViewerPage() {
  const { taskId, projectKey } = useParams();
  const [params] = useSearchParams();
  const selection = parseDiffSelection(params);
  const target: WorkspaceTarget | undefined = taskId
    ? { kind: 'task', taskId, sessionId: params.get('worktree') || undefined }
    : projectKey
      ? { kind: 'project', projectKey, worktreeId: params.get('checkout') || undefined }
      : undefined;
  if (!selection || !target)
    return (
      <main className="sf-diff-route-error">
        <Problem error={Error('Invalid diff link. Open the comparison again from Changes.')} />
      </main>
    );
  return <StandaloneDiff selection={selection} target={target} />;
}

/** Hosts the patch alongside a read-only list of changes for the same checkout. */
function StandaloneDiff({
  selection,
  target,
}: {
  /** Comparison from the standalone locator. */ selection: DiffSelection;
  /** Task or project checkout to revalidate. */ target: WorkspaceTarget;
}) {
  const theme = useContext(ThemeModeContext);
  const navigate = useNavigate();
  const { base, commit, root, uncommitted, baseDir } = selection;
  const checkout = useCheckout(target, undefined, true, 0, { base, commit });
  const [search, setSearch] = useState('');
  const [collapsed, setCollapsed] = useState(() => window.innerWidth < 920);
  const changes =
    checkout.isSuccess &&
    !checkout.isPlaceholderData &&
    checkout.data.root === root &&
    !checkout.data.restricted
      ? checkout.data
      : undefined;
  const open = (nextRoot: string, path: string, scope?: DiffOptions) => {
    const layer = scope?.layer ?? 'local';
    const next = {
      root: nextRoot,
      path,
      layer,
      base: layer === 'committed' ? (base ?? scope?.base) : scope?.base,
      commit: scope?.commit,
      uncommitted,
      baseDir,
    };
    if (path === selection.path && layer === selection.layer && nextRoot === root) return;
    void navigate(buildDiffRoute(target, next));
    if (window.innerWidth < 920) setCollapsed(true);
  };
  return (
    <main className="sf-standalone-diff">
      <DiffView
        selection={selection}
        selectDiff={open}
        target={target}
        checkout={checkout}
        theme={theme}
        search={search}
      />
      <div className="sf-standalone-changes-toggle">
        <IconButton
          icon={<MenuOutlined />}
          label={collapsed ? 'Show Changes' : 'Hide Changes'}
          aria-expanded={!collapsed}
          aria-controls="standalone-diff-changes"
          onClick={() => setCollapsed(!collapsed)}
        />
      </div>
      <aside
        className="sf-standalone-changes"
        id="standalone-diff-changes"
        aria-label="Changes"
        hidden={collapsed}
      >
        <div className="sf-standalone-changes-head">
          <strong>Changes</strong>
          <Input
            size="small"
            placeholder="Filter paths"
            aria-label="Filter paths"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            allowClear
          />
        </div>
        <div className="sf-scroll sf-standalone-changes-body">
          {changes && (
            <ChangesTree
              data={changes}
              selected={selection}
              search={search}
              registeredBase={baseDir}
              uncommitted={!!uncommitted}
              commit={commit}
              open={open}
            />
          )}
        </div>
      </aside>
    </main>
  );
}
