// Plain HTTP may not expose the Clipboard API. Supply the payload directly:
// a drawer can steal focus from a temporary textarea and leave nothing selected.
function copyViaEvent(text: string) {
  let supplied = false;
  function onCopy(event: ClipboardEvent) {
    if (!event.clipboardData) return;
    event.clipboardData.setData('text/plain', text);
    event.preventDefault();
    supplied = true;
  }

  document.addEventListener('copy', onCopy, { once: true });
  try {
    if (!document.execCommand?.('copy') || !supplied) {
      throw new Error('Clipboard unavailable');
    }
  } finally {
    document.removeEventListener('copy', onCopy);
  }
}

export async function copyText(text: string) {
  if (navigator.clipboard?.writeText) return navigator.clipboard.writeText(text);
  copyViaEvent(text);
}
