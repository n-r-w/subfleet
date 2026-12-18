import DOMPurify from 'dompurify';
import { Marked, Renderer, type Tokens } from 'marked';
import { buildFileViewerRoute } from '../api/client';
import type { TranscriptFileLink } from '../api/types';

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
let allowAppRoutes = true;
const APP_ROUTE = /^\/(?:files|projects|sessions)\//;

function ensurePurifyHook(): void {
  if (hookInstalled || typeof window === 'undefined') {
    return;
  }
  hookInstalled = true;
  DOMPurify.addHook('afterSanitizeAttributes', (node) => {
    if (node.hasAttribute('href')) {
      const href = (node.getAttribute('href') ?? '').trim();
      if (
        !SAFE_URI_PATTERN.test(href) ||
        (href.startsWith('/') && (!allowAppRoutes || !APP_ROUTE.test(href)))
      ) {
        node.removeAttribute('href');
      } else if (EXTERNAL_HTTP_PATTERN.test(href)) {
        node.setAttribute('target', '_blank');
        node.setAttribute('rel', 'noopener noreferrer');
      }
    }
    if (node.hasAttribute('src')) {
      const src = (node.getAttribute('src') ?? '').trim();
      if (!SAFE_URI_PATTERN.test(src) || (!allowAppRoutes && src.startsWith('/'))) {
        node.removeAttribute('src');
      }
    }
  });
}

function fileRenderer(links: TranscriptFileLink[]): Renderer {
  const targets = new Map(links.map((link) => [link.raw_target, link]));
  for (const link of links) {
    for (const normalize of [decodeURI, decodeURIComponent, encodeURI]) {
      try {
        const key = normalize(link.raw_target);
        if (!targets.has(key)) targets.set(key, link);
      } catch {
        // POSIX filenames may contain literal percent signs.
      }
    }
  }
  // Decode character references once, as the daemon does for Markdown destinations.
  // Escape literal '<' so the detached textarea can only contain text.
  const decoder = document.createElement('textarea');
  const renderer = new Renderer();
  renderer.link = function (token: Tokens.Link) {
    let destination = token.href;
    if (destination.includes('&')) {
      decoder.innerHTML = destination.replaceAll('<', '&lt;');
      destination = decoder.value;
    }
    const link = targets.get(destination);
    if (!link) return Renderer.prototype.link.call(this, token);
    const href = buildFileViewerRoute(link.token, link.line_start, link.line_end);
    return `<a href="${href}" class="sf-file-link">${this.parser.parseInline(token.tokens)}</a>`;
  };
  return renderer;
}

export function renderSafeMarkdown(
  markdown: string,
  options?: { fileLinks?: TranscriptFileLink[]; allowAppRoutes?: boolean },
): string {
  ensurePurifyHook();
  const links = options?.fileLinks;
  const parsed = markdownParser.parse(
    markdown,
    links?.length ? { renderer: fileRenderer(links) } : undefined,
  );
  const previous = allowAppRoutes;
  allowAppRoutes = options?.allowAppRoutes ?? true;
  try {
    return DOMPurify.sanitize(typeof parsed === 'string' ? parsed : '', {
      USE_PROFILES: { html: true },
      ALLOW_UNKNOWN_PROTOCOLS: false,
      ALLOWED_URI_REGEXP: SAFE_URI_PATTERN,
      FORBID_TAGS: FORBIDDEN_TAGS,
      FORBID_ATTR: ['style', 'srcset'],
    });
  } finally {
    allowAppRoutes = previous;
  }
}
