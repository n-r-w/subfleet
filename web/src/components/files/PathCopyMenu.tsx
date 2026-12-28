import { CopyOutlined, DownOutlined } from '@ant-design/icons';
import { Dropdown, Tooltip } from 'antd';
import { type ReferenceActionsProps, useCopyReferenceItems } from './ReferenceActions';
import './PathCopyMenu.css';

/** Maximum visible characters from the reference preview. */
const previewLimit = 48;

/** Keeps both the reference's opening and its filename or line suffix visible. */
function renderLabel(label: string, text: string) {
  const preview = text.length > previewLimit ? `${text.slice(0, 15)}…${text.slice(-32)}` : text;
  return (
    <span className="sf-path-copy-item">
      <span>{label}</span>
      <Tooltip title={text}>
        <small aria-hidden="true">{preview}</small>
      </Tooltip>
    </span>
  );
}

/** Copies either eligible path spelling or its selected line reference. */
export function PathCopyMenu({
  noticeKey,
  ...reference
}: ReferenceActionsProps & {
  /** Group clipboard feedback with other actions in this viewer. */
  noticeKey?: string;
}) {
  const { items, manualDialog } = useCopyReferenceItems(reference, noticeKey, renderLabel);
  if (!items.length) return null;
  const label = reference.lineRange ? 'Copy line reference' : 'Copy file path';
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
