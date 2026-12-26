import { CloseOutlined, DownOutlined } from '@ant-design/icons';
import { Button, Dropdown } from 'antd';
import { IconButton } from '../ui/ViewHeader';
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
  return (
    <fieldset className="sf-reference-bar" aria-label={referenceLabel}>
      <code className="sf-reference-text" title={defaultRef?.text}>
        {defaultRef?.text}
      </code>
      {props.lineRange && defaultRef && (
        <IconButton label={clearLines} icon={<CloseOutlined />} onClick={clearSelection} />
      )}
      <div className="sf-reference-split">
        <Button
          size="small"
          type={props.onInsertReference ? 'primary' : 'default'}
          disabled={!defaultRef}
          onClick={runPrimary}
        >
          {primaryLabel}
        </Button>
        <Dropdown menu={{ items }} trigger={['click']} placement="topRight" disabled={!defaultRef}>
          <Button
            size="small"
            type={props.onInsertReference ? 'primary' : 'default'}
            icon={<DownOutlined />}
            aria-label={options}
            title={options}
            disabled={!defaultRef}
          />
        </Dropdown>
      </div>
      {manualDialog}
    </fieldset>
  );
}
