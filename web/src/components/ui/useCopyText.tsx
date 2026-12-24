import { Modal } from 'antd';
import { useRef, useState } from 'react';
import { copyText } from '../../utils/clipboard';

export function useCopyText() {
  const [manual, setManual] = useState<{ text: string; error: string }>();
  const field = useRef<HTMLTextAreaElement>(null);

  async function copy(text: string) {
    try {
      await copyText(text);
      return true;
    } catch (error) {
      setManual({ text, error: String(error) });
      return false;
    }
  }

  const manualDialog = manual && (
    <Modal
      open
      title="Copy manually"
      footer={null}
      onCancel={() => setManual(undefined)}
      afterOpenChange={(open) => {
        if (open) field.current?.select();
      }}
    >
      <p>{manual.error}</p>
      <p>Press Ctrl+C or ⌘C, or use your device’s Copy action.</p>
      <textarea
        ref={field}
        aria-label="Text to copy"
        readOnly
        value={manual.text}
        rows={6}
        style={{ width: '100%' }}
      />
    </Modal>
  );
  return { copy, manualDialog };
}
