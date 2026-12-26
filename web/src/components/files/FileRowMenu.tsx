import { MoreOutlined } from '@ant-design/icons';
import { Dropdown } from 'antd';
import { useState } from 'react';
import { IconButton } from '../ui/ViewHeader';
import { type ReferenceActionsProps, useReferenceActions } from './ReferenceActions';

/** Accessible name of the inline row menu. */
const actionsLabel = 'File actions';

/** Offers reference actions without activating the adjacent file or directory. */
export function FileRowMenu(props: ReferenceActionsProps) {
  const { items, manualDialog } = useReferenceActions(props);
  const [open, setOpen] = useState(false);
  return (
    <>
      <Dropdown
        menu={{ items }}
        trigger={['click']}
        placement="bottomRight"
        open={open}
        onOpenChange={setOpen}
      >
        <IconButton
          className="sf-files-row-menu"
          data-open={open}
          label={actionsLabel}
          icon={<MoreOutlined />}
          onClick={(event) => event.stopPropagation()}
        />
      </Dropdown>
      {manualDialog}
    </>
  );
}
