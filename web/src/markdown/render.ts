import DOMPurify from 'dompurify';
import { Marked } from 'marked';

// Allow only http:, https:, mailto:, single-slash relative paths (/foo), and fragment anchors (#foo).
const SAFE_URI_PATTERN = /^(?:(?:https?|mailto):|\/(?!\/)|#)/i;

const EXTERNAL_HTTP_PATTERN = /^https?:/i;

const markdownParser = new Marked({
  gfm: true,
  breaks: false,
});

const FORBIDDEN_TAGS = [
  'script',
  'style',
  'iframe',
  'object',
  'embed',
  'form',
  'input',
  'button',
  'textarea',
  'select',
];

let hookInstalled = false;

function ensurePurifyHook(): void {
  if (hookInstalled || typeof window === 'undefined') {
    return;
  }
  hookInstalled = true;
  DOMPurify.addHook('afterSanitizeAttributes', (node) => {
    if (node.hasAttribute('href')) {
      const href = (node.getAttribute('href') ?? '').trim();
      if (!SAFE_URI_PATTERN.test(href)) {
        node.removeAttribute('href');
      } else if (EXTERNAL_HTTP_PATTERN.test(href)) {
        node.setAttribute('target', '_blank');
        node.setAttribute('rel', 'noopener noreferrer');
      }
    }
    if (node.hasAttribute('src')) {
      const src = (node.getAttribute('src') ?? '').trim();
      if (!SAFE_URI_PATTERN.test(src)) {
        node.removeAttribute('src');
      }
    }
  });
}

export function renderSafeMarkdown(markdown: string): string {
  ensurePurifyHook();
  const parsed = markdownParser.parse(markdown);
  const rawHtml = typeof parsed === 'string' ? parsed : '';
  return DOMPurify.sanitize(rawHtml, {
    USE_PROFILES: { html: true },
    ALLOW_UNKNOWN_PROTOCOLS: false,
    ALLOWED_URI_REGEXP: SAFE_URI_PATTERN,
    FORBID_TAGS: FORBIDDEN_TAGS,
    FORBID_ATTR: ['style'],
  });
}
