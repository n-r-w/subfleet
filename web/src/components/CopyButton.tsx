import { CheckOutlined, CopyOutlined } from '@ant-design/icons';
import { Button } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { useCopyText } from './useCopyText';

// Copies the original text, with manual copy as a fallback when the clipboard is unavailable.
export function CopyButton({
  text,
  message,
  showLabel,
}: {
  text: string;
  message?: boolean;
  showLabel?: boolean;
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

  const label = copied ? 'Copied' : message ? 'Copy message' : 'Copy';
  return (
    <>
      <Button
        size="small"
        type="text"
        className={showLabel ? 'sf-block-copy' : 'sf-message-copy'}
        aria-label={label}
        icon={showLabel ? undefined : copied ? <CheckOutlined /> : <CopyOutlined />}
        onMouseDown={(event) => event.preventDefault()}
        onKeyDown={(event) => event.stopPropagation()}
        onClick={(event) => {
          event.stopPropagation();
          void handleCopy();
        }}
      >
        {showLabel ? label : null}
      </Button>
      {manualDialog}
    </>
  );
}
