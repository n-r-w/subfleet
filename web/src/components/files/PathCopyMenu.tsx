import { CopyOutlined, DownOutlined } from '@ant-design/icons';
import { Dropdown, Tooltip } from 'antd';
import { IconButton } from '../ui/ViewHeader';
import { type ReferenceActionsProps, useCopyReferenceItems } from './ReferenceActions';
import './PathCopyMenu.css';

/** Keeps both the reference's opening and its filename or line suffix visible. */
function renderLabel(label: string, text: string) {
  const split = Math.min(12, Math.floor(text.length / 3));
  return (
    <span className="sf-path-copy-item">
      <span>{label}</span>
      <Tooltip title={text}>
        <small aria-hidden="true">
          <bdi dir="ltr">{text.slice(0, split)}</bdi>
          <span>
            <bdi dir="ltr">{text.slice(split)}</bdi>
          </span>
        </small>
      </Tooltip>
    </span>
  );
}

/** Selection-aware copy trigger names. */
const pathLabel = 'Copy file path';
const lineLabel = 'Copy line reference';

/** Copies either eligible path spelling or its selected line reference. */
export function PathCopyMenu({
  noticeKey,
  ...reference
}: ReferenceActionsProps & {
  /** Group clipboard feedback with other actions in this viewer. */
  noticeKey?: string;
}) {
  const { items, singleAction, manualDialog } = useCopyReferenceItems(
    reference,
    noticeKey,
    renderLabel,
    true,
  );
  if (!items.length) return null;
  if (singleAction) {
    return (
      <>
        <IconButton {...singleAction} icon={<CopyOutlined aria-hidden />} />
        {manualDialog}
      </>
    );
  }
  const label = reference.lineRange ? lineLabel : pathLabel;
  return (
    <>
      <Dropdown menu={{ items }} trigger={['click']}>
        <button
          type="button"
          className="sf-path-copy"
          aria-label={label}
          aria-haspopup="menu"
          title={label}
        >
          <CopyOutlined aria-hidden />
          <DownOutlined aria-hidden />
        </button>
      </Dropdown>
      {manualDialog}
    </>
  );
}
