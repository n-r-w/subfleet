import { CloseOutlined, DownOutlined } from '@ant-design/icons';
import { Button, Dropdown, Popover, Space } from 'antd';
import { IconButton } from '../ui/ViewHeader';
import { PathLabel } from './PathLabel';
import { type ReferenceActionsProps, useReferenceActions } from './ReferenceActions';

/** Reference bar labels, independent from file contents actions. */
const clearLines = 'Clear line selection';
const options = 'Reference options';
const referenceLabel = 'File reference';

/** Shows the exact reference to insert or copy, or an inactive bar during inspection. */
export function ReferenceBar({
  clearSelection,
  ...props
}: ReferenceActionsProps & { clearSelection: () => void }) {
  const { defaultRef, items, manualDialog, primaryLabel, runPrimary } = useReferenceActions(
    props,
    true,
  );
  const path = defaultRef?.rawPath ?? '';
  const pathStart = defaultRef?.text.indexOf(path) ?? 0;
  return (
    <fieldset className="sf-reference-bar" aria-label={referenceLabel}>
      {defaultRef ? (
        <Popover
          key={defaultRef.text}
          trigger="click"
          placement="topLeft"
          destroyOnHidden
          content={<code className="sf-reference-full">{defaultRef.text}</code>}
        >
          <button
            type="button"
            className="sf-reference-text"
            title={defaultRef.text}
            aria-label={defaultRef.text}
          >
            <PathLabel
              path={path}
              before={defaultRef.text.slice(0, pathStart)}
              after={defaultRef.text.slice(pathStart + path.length)}
            />
          </button>
        </Popover>
      ) : (
        <span className="sf-reference-text" />
      )}
      {props.lineRange && defaultRef && (
        <IconButton label={clearLines} icon={<CloseOutlined />} onClick={clearSelection} />
      )}
      <Space.Compact className="sf-reference-split">
        <Button size="small" type="default" disabled={!defaultRef} onClick={runPrimary}>
          {primaryLabel}
        </Button>
        <Dropdown menu={{ items }} trigger={['click']} placement="topRight" disabled={!defaultRef}>
          <Button
            size="small"
            type="default"
            icon={<DownOutlined />}
            aria-label={options}
            title={options}
            disabled={!defaultRef}
          />
        </Dropdown>
      </Space.Compact>
      {manualDialog}
    </fieldset>
  );
}
