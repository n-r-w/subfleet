import { MoreOutlined } from '@ant-design/icons';
import { Dropdown } from 'antd';
import { IconButton } from '../ui/ViewHeader';
import { type ReferenceActionsProps, useReferenceActions } from './ReferenceActions';

/** Accessible name of the inline row menu. */
const actionsLabel = 'File actions';

/** Offers reference actions without activating the adjacent file or directory. */
export function FileRowMenu(props: ReferenceActionsProps) {
  const { items, manualDialog } = useReferenceActions(props);
  return (
    <>
      <Dropdown menu={{ items }} trigger={['click']} placement="bottomRight">
        <IconButton
          className="sf-file-row-menu"
          label={actionsLabel}
          icon={<MoreOutlined />}
          onClick={(event) => event.stopPropagation()}
        />
      </Dropdown>
      {manualDialog}
    </>
  );
}
