import { CheckOutlined, CopyOutlined } from '@ant-design/icons';
import { Button } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { useCopyText } from './useCopyText';

export function CopyButton({ text, message }: { text: string; message?: boolean }) {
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

  return (
    <>
      <Button
        size="small"
        type="text"
        className={message ? 'sf-message-copy' : undefined}
        aria-label={message ? (copied ? 'Copied' : 'Copy message') : undefined}
        icon={copied ? <CheckOutlined /> : <CopyOutlined />}
        onMouseDown={(event) => event.preventDefault()}
        onKeyDown={(event) => event.stopPropagation()}
        onClick={(event) => {
          event.stopPropagation();
          void handleCopy();
        }}
      >
        {!message && (copied ? 'Copied' : 'Copy')}
      </Button>
      {manualDialog}
    </>
  );
}
