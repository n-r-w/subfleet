import { ArrowLeftOutlined } from '@ant-design/icons';
import { rootCheckoutLabel } from '../../state/useReview';
import { detachedCheckoutLabel } from '../../utils/format';
import { EntityIcon } from '../ui/EntityIcon';
import { IconButton } from '../ui/ViewHeader';
import {
  CheckoutSwitcher,
  type CheckoutSwitcherProps,
  type ReviewWorkspace,
} from './CheckoutSwitcher';
import { selectedWorkspace } from './useTaskCheckouts';
import './checkout-switcher.css';

/** Return action names the chat's own checkout. */
const backPrefix = 'Back to ';
/** Shared chat checkout identity above all checkout-scoped panels. */
export function InspectorCheckoutBar(
  props: CheckoutSwitcherProps & {
    /** Current Git observation. */ observation?: Pick<ReviewWorkspace, 'branch' | 'root'>;
  },
) {
  const {
    session,
    worktreePath,
    root,
    activeWorkspaces,

    linkedRoot,
    observation,
  } = props;
  const alternate = !!(session || worktreePath);
  if (!alternate && !activeWorkspaces.length) return null;
  const current = selectedWorkspace(props, session, worktreePath);
  const path = observation?.root ?? current?.root ?? current?.physical_cwd ?? worktreePath;
  const main = current?.is_main ?? (!alternate && !linkedRoot);
  const label = observation
    ? (observation.branch ?? detachedCheckoutLabel)
    : (current?.branch ??
      (current?.problem || !current ? rootCheckoutLabel(undefined, path) : detachedCheckoutLabel));
  return (
    <div className="sf-inspector-checkout" data-alternate={alternate}>
      {alternate && (
        <IconButton
          label={backPrefix + rootCheckoutLabel(root?.branch, root?.root ?? root?.physical_cwd)}
          icon={<ArrowLeftOutlined />}
          onClick={() => props.select({ kind: 'root' })}
        />
      )}
      <span title={path}>
        <EntityIcon kind={main ? 'project' : 'worktree'} size={14} />
        <strong className="sf-project-ellipsis">{label}</strong>
      </span>
      <CheckoutSwitcher {...props} />
    </div>
  );
}
