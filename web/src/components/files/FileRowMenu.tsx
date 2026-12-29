import { MoreOutlined } from '@ant-design/icons';
import { editorSubmenuTrigger } from '../editor/OpenInEditorMenuItem';
import { RowDropdown, useRowMenu } from '../ui/ActionRow';
import { IconButton } from '../ui/ViewHeader';
import { type ReferenceActionsProps, useReferenceActions } from './ReferenceActions';

/** Accessible name of the inline row menu. */
const actionsLabel = 'File actions';

/** Offers reference actions without activating the adjacent file or directory. */
export function FileRowMenu(props: ReferenceActionsProps) {
  const { open, setOpen } = useRowMenu();
  const { items, manualDialog } = useReferenceActions({ ...props, onAction: () => setOpen(false) });
  return (
    <>
      <RowDropdown
        menu={{ items, triggerSubMenuAction: editorSubmenuTrigger }}
        placement="bottomRight"
        onOpenChange={setOpen}
      >
        <IconButton
          className="sf-files-row-menu"
          data-open={open}
          aria-haspopup="menu"
          aria-expanded={open}
          label={actionsLabel}
          icon={<MoreOutlined />}
          onClick={(event) => event.stopPropagation()}
        />
      </RowDropdown>
      {manualDialog}
    </>
  );
}
