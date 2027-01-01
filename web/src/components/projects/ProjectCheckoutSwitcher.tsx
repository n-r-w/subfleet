import { CheckOutlined, DownOutlined } from '@ant-design/icons';
import { Popover } from 'antd';
import { useId, useRef, useState } from 'react';
import type { Worktree } from '../../api/types';
import type { useProjectWorkspace } from '../../state/useProjectWorkspace';
import type { ProjectSelection } from '../../state/useReview';
import { checkoutPathLabel } from '../ui/checkoutPathLabel';
import { EntityIcon } from '../ui/EntityIcon';
import { pickerAlign, usePopupHeight } from '../ui/popupAlign';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import type { Unregistered } from './worktreeCounts';
import { checkoutBranchLabel } from './worktreeLabels';
import '../changes/checkout-switcher.css';

/** Project navigation and recovery labels. */
const labels = {
  checkout: 'Checkout',
  main: 'Main checkout',
  registered: 'Registered worktrees',
  unregistered: 'Unregistered worktrees',
  external: 'External',
  primary: 'Main',
  missing: 'Missing on disk',
  unavailable: 'Checkout unavailable',
  filter: 'Filter by branch or path…',
  empty: 'No matching checkouts',
  stale: 'Out of date',
  retry: 'Retry',
};
/** Keep short lists immediately scannable. */
const searchThreshold = 5;

/** Group physical and registered destinations without changing their route identity. */
export function ProjectCheckoutSwitcher({
  workspace,
  compact,
  branch,
  alternate,
  select,
}: {
  /** Authoritative membership and current checkout. */ workspace: Pick<
    ReturnType<typeof useProjectWorkspace>,
    'main' | 'worktrees' | 'unregistered' | 'selected' | 'counts' | 'checkoutCount'
  >;
  /** Narrow Priority+ budget. */ compact: boolean;
  /** Current checkout branch, absent on detached HEAD. */ branch?: string;
  /** A linked checkout is selected, possibly unavailable. */ alternate: boolean;
  /** Changes the scope of all Inspector tabs. */ select: (next: ProjectSelection) => void;
}) {
  const { main, worktrees, unregistered, selected, counts } = workspace;
  const [open, setOpen] = useState(false);
  const [filter, setFilter] = useState('');
  const ref = useRef<HTMLButtonElement>(null);
  const id = useId();
  const maxHeight = usePopupHeight(open, ref);
  usePopconfirmEscape(open, () => {
    setOpen(false);
    ref.current?.focus();
  });
  const searchable = workspace.checkoutCount >= searchThreshold;
  const term = searchable ? filter.trim().toLowerCase() : '';
  const groups: [string, (Worktree | Unregistered)[]][] = [
    [labels.main, main ? [main] : []],
    [labels.registered, worktrees],
    [labels.unregistered, unregistered],
  ];
  const issue = counts.data?.unregistered_error || counts.isError;
  const current = selected ? checkoutBranchLabel(branch) : labels.unavailable;
  function name(tree: Worktree | Unregistered) {
    return tree === selected ? current : checkoutBranchLabel(tree.branch);
  }
  const sections = groups.map(([label, trees]) => {
    const matches = trees.filter(
      (tree) =>
        !term || name(tree).toLowerCase().includes(term) || tree.path.toLowerCase().includes(term),
    );
    if (!matches.length) return null;
    return (
      <div key={label} className="sf-project-checkout-group">
        <div className="sf-checkout-switcher-section">{label}</div>
        {matches.map((tree) => {
          const active = selected === tree;
          const role =
            tree === main
              ? labels.primary
              : 'ownership' in tree && tree.ownership === 'external'
                ? labels.external
                : undefined;
          const target =
            'importable' in tree ? { worktreePath: tree.path } : { worktreeId: tree.id };
          const path = checkoutPathLabel(tree.path);
          return (
            <button
              type="button"
              className="sf-checkout-switcher-item"
              key={tree.path}
              aria-current={active}
              onClick={() => {
                setOpen(false);
                ref.current?.focus();
                if (!active) select(target);
              }}
            >
              <span className="sf-checkout-switcher-check">{active && <CheckOutlined />}</span>
              <span className="sf-checkout-switcher-body">
                <span className="sf-checkout-switcher-top">
                  <EntityIcon kind={tree === main ? 'project' : 'worktree'} />
                  <span className="sf-checkout-switcher-name" title={name(tree)}>
                    {name(tree)}
                  </span>
                  {role && <span className="sf-pill">{role}</span>}
                  {'missing_on_disk' in tree && tree.missing_on_disk && (
                    <small>{labels.missing}</small>
                  )}
                </span>
                <span className="sf-checkout-switcher-sub" dir="rtl" title={tree.path}>
                  <bdi dir="ltr">{path}</bdi>
                </span>
              </span>
            </button>
          );
        })}
      </div>
    );
  });
  return (
    <Popover
      trigger="click"
      placement="bottomRight"
      align={pickerAlign}
      arrow={false}
      open={open}
      destroyOnHidden
      classNames={{ container: 'sf-checkout-switcher-popover-container' }}
      onOpenChange={(next) => {
        if (next) {
          setFilter('');
          void counts.refetch();
        }
        setOpen(next);
      }}
      content={
        <div
          className="sf-checkout-switcher-popover"
          role="dialog"
          id={id}
          aria-label={labels.checkout}
          style={{ maxHeight }}
        >
          {searchable && (
            <input
              className="sf-checkout-switcher-search"
              aria-label={labels.filter}
              placeholder={labels.filter}
              value={filter}
              onChange={(event) => setFilter(event.target.value)}
            />
          )}
          <div className="sf-checkout-switcher-scroll">
            {sections.some(Boolean) ? sections : labels.empty}
            {issue && (
              <div>
                {counts.data ? labels.stale : labels.unavailable}{' '}
                <button type="button" onClick={() => void counts.refetch()}>
                  {labels.retry}
                </button>
              </div>
            )}
          </div>
        </div>
      }
    >
      <button
        ref={ref}
        type="button"
        className="sf-project-checkout-switcher sf-checkout-switcher-trigger"
        data-compact={compact}
        data-active-worktree={alternate}
        aria-label={labels.checkout}
        title={current}
        aria-expanded={open}
        aria-haspopup="dialog"
        aria-controls={open ? id : undefined}
      >
        <EntityIcon kind={alternate ? 'worktree' : 'project'} />
        <span className="sf-checkout-switcher-name">{current}</span>
        <DownOutlined className="sf-checkout-switcher-caret" />
      </button>
    </Popover>
  );
}
