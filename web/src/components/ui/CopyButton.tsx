import { CheckOutlined, CopyOutlined } from '@ant-design/icons';
import { Button } from 'antd';
import { type ComponentProps, useEffect, useRef, useState } from 'react';
import { formatFullDateTime } from '../../utils/time';
import { useCopyText } from './useCopyText';
import { IconButton } from './ViewHeader';

// Accessible names for the shared clipboard control and its confirmation.
const copyLabel = 'Copy';
const copyMessageLabel = 'Copy message';
const copiedLabel = 'Copied';

// Copies the original text, with manual copy as a fallback when the clipboard is unavailable.
export function CopyButton({
  text,
  actionLabel,
  message,
  payload,
  timestamp,
}: {
  /** Original value written to the clipboard. */
  text: string;
  /** Identifies the target among repeated copy controls. */
  actionLabel?: string;
  /** Uses the transcript-specific copy affordance. */
  message?: boolean;
  /** Uses the persistent ghost control in a payload header. */
  payload?: boolean;
  /** Optional ISO timestamp surfaced in the hover tooltip when the button overlays HH:MM. */
  timestamp?: string;
}) {
  const [copied, setCopied] = useState(false);
  const resetTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    return () => {
      if (resetTimerRef.current !== null) {
        clearTimeout(resetTimerRef.current);
      }
    };
  }, []);

  const { copy, manualDialog } = useCopyText();
  const handleCopy = async () => {
    if (resetTimerRef.current !== null) clearTimeout(resetTimerRef.current);
    setCopied(false);
    if (!(await copy(text))) return;
    setCopied(true);
    resetTimerRef.current = setTimeout(() => {
      resetTimerRef.current = null;
      setCopied(false);
    }, 1500);
  };

  const label = copied ? copiedLabel : message ? copyMessageLabel : (actionLabel ?? copyLabel);
  const fullTime = timestamp ? formatFullDateTime(timestamp) : '';
  const title = fullTime ? `${label} · ${fullTime}` : label;
  const control: Pick<
    ComponentProps<typeof Button>,
    'icon' | 'onMouseDown' | 'onKeyDown' | 'onClick'
  > = {
    icon: copied ? <CheckOutlined /> : <CopyOutlined />,
    onMouseDown: (event) => event.preventDefault(),
    onKeyDown: (event) => event.stopPropagation(),
    onClick: (event) => {
      event.stopPropagation();
      void handleCopy();
    },
  };
  return (
    <>
      {payload ? (
        <IconButton label={label} {...control} />
      ) : (
        <Button
          size="small"
          type="text"
          className="sf-message-copy"
          aria-label={label}
          title={title}
          {...control}
        />
      )}
      {manualDialog}
    </>
  );
}
