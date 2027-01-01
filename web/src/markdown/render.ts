import DOMPurify from 'dompurify';
import { Renderer, type Tokens } from 'marked';
import { buildFileContentUrl, buildFileViewerRoute } from '../api/client';
import type { TranscriptFileLink } from '../api/types';
import { fileTokens } from '../utils/fileTokens';
import { embedAttribute, markdownEmbeds } from './embeds';

// Allow only http:, https:, mailto:, single-slash relative paths (/foo), and fragment anchors (#foo).
const SAFE_URI_PATTERN = /^(?:(?:https?|mailto):|\/(?!\/)|#)/i;

const EXTERNAL_HTTP_PATTERN = /^https?:/i;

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

const APP_ROUTE = /^\/(?:tasks|sessions)\//;
const FILE_ROUTE = /^\/files\/[^/#?]+(?:$|[#?])/;

// Restrict untrusted HTML and authenticate generated slots before exposing their numeric indexes.
function sanitize(
  html: string,
  allowAppRoutes: boolean,
  files: ReturnType<typeof fileRenderer> | undefined,
  markers: ReadonlyMap<string, number>,
) {
  const purifier = DOMPurify(window);
  const headings = new Map<string, number>();
  // DOMPurify drops relative and file: sources before afterSanitizeAttributes runs.
  const images = new WeakMap<Element, string>();
  if (!allowAppRoutes && files) {
    purifier.addHook('beforeSanitizeAttributes', (node) => {
      if (node.nodeName !== 'IMG') return;
      const link = files.destinations.get(node.getAttribute('src')?.trim() ?? '');
      if (link) images.set(node, buildFileContentUrl(link.token, false));
    });
  }
  purifier.addHook('afterSanitizeAttributes', (node) => {
    // Reserve both natural and suffixed slugs within this document alone.
    if (/^H[1-6]$/.test(node.nodeName)) {
      const base =
        (node.textContent ?? '')
          .toLowerCase()
          .replace(/[^\p{L}\p{N}]+/gu, '-')
          .replace(/^-|-$/g, '') || 'heading';
      let slug = base;
      let suffix = headings.get(base) ?? 0;
      while (headings.has(slug)) slug = `${base}-${++suffix}`;
      headings.set(base, suffix);
      headings.set(slug, 0);
      node.setAttribute('data-sf-heading', slug);
    }
    if (node.hasAttribute(embedAttribute)) {
      const marker = markers.get(node.getAttribute(embedAttribute) ?? '');
      if (marker === undefined) node.removeAttribute(embedAttribute);
      else node.setAttribute(embedAttribute, String(marker));
    }
    if (node.hasAttribute('href')) {
      const href = (node.getAttribute('href') ?? '').trim();
      if (
        !SAFE_URI_PATTERN.test(href) ||
        (href.startsWith('/') &&
          !(allowAppRoutes && APP_ROUTE.test(href)) &&
          !(FILE_ROUTE.test(href) && files?.routes.has(href)))
      ) {
        node.removeAttribute('href');
      } else if (EXTERNAL_HTTP_PATTERN.test(href)) {
        node.setAttribute('target', '_blank');
        node.setAttribute('rel', 'noopener noreferrer');
      }
    }
    const image = images.get(node);
    if (image) node.setAttribute('src', image);
    if (node.hasAttribute('src')) {
      const src = (node.getAttribute('src') ?? '').trim();
      if (
        !SAFE_URI_PATTERN.test(src) ||
        (!allowAppRoutes &&
          src.startsWith('/') &&
          (node.nodeName !== 'IMG' || !files?.images.has(src)))
      ) {
        node.removeAttribute('src');
      }
    }
  });
  return purifier.sanitize(html, {
    USE_PROFILES: { html: true },
    ALLOW_UNKNOWN_PROTOCOLS: false,
    ALLOWED_URI_REGEXP: SAFE_URI_PATTERN,
    FORBID_TAGS: FORBIDDEN_TAGS,
    FORBID_ATTR: ['style', 'srcset'],
  });
}

// Inline code displays literal text, including ampersands and angle brackets.
function escapeCode(text: string): string {
  return text.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;');
}

/** Builds native grant links while keeping file content URLs independent of display hints. */
function fileRenderer(
  links: TranscriptFileLink[],
  includeImages: boolean,
  registeredBase?: string,
) {
  const routes = new Set<string>();
  const images = new Set(links.map((link) => buildFileContentUrl(link.token, false)));
  const targets = new Map(links.map((link) => [link.raw_target, link]));
  const destinations = new Map(targets);
  for (const link of links) {
    for (const normalize of [decodeURI, decodeURIComponent, encodeURI]) {
      try {
        const key = normalize(link.raw_target);
        if (!destinations.has(key)) destinations.set(key, link);
      } catch {
        // POSIX filenames may contain literal percent signs.
      }
    }
  }
  // Decode character references once, as the daemon does for Markdown destinations.
  // Escape literal '<' so the detached textarea can only contain text.
  const decoder = document.createElement('textarea');
  function decode(value: string) {
    if (!value.includes('&')) return value;
    decoder.innerHTML = value.replaceAll('<', '&lt;');
    return decoder.value;
  }
  function anchor(link: TranscriptFileLink, html: string) {
    const href = buildFileViewerRoute(link.token, link.line_start, link.line_end, registeredBase);
    routes.add(href);
    return `<a href="${href}" class="sf-file-link">${html}</a>`;
  }

  const renderer = new Renderer();
  let linkDepth = 0;
  renderer.html = function (token: Tokens.HTML | Tokens.Tag) {
    for (const [tag, close] of token.text.matchAll(
      /<!--[\s\S]*?-->|<(\/?)a(?=[\s/>])(?:[^"'<>]|"[^"]*"|'[^']*')*>/gi,
    )) {
      if (tag.startsWith('<!--')) continue;
      if (close) linkDepth = Math.max(0, linkDepth - 1);
      else if (!tag.endsWith('/>')) linkDepth++;
    }
    return Renderer.prototype.html.call(this, token);
  };
  if (includeImages) {
    renderer.image = function (token: Tokens.Image) {
      const link = destinations.get(decode(token.href));
      return Renderer.prototype.image.call(
        this,
        link ? { ...token, href: buildFileContentUrl(link.token, false) } : token,
      );
    };
  }
  renderer.link = function (token: Tokens.Link) {
    linkDepth++;
    try {
      const link = destinations.get(decode(token.href));
      if (!link) return Renderer.prototype.link.call(this, token);
      return anchor(link, this.parser.parseInline(token.tokens));
    } finally {
      linkDepth--;
    }
  };
  renderer.codespan = function (token: Tokens.Codespan) {
    const html = Renderer.prototype.codespan.call(this, token);
    if (linkDepth) return html;
    const value = token.text.trim();
    const link = targets.get(value) ?? targets.get(decode(value));
    if (link) return anchor(link, html);
    let cursor = 0;
    let inner = '';
    for (const { link, start, length } of fileTokens(token.text, targets)) {
      inner += escapeCode(token.text.slice(cursor, start));
      cursor = start + length;
      inner += anchor(link, escapeCode(token.text.slice(start, cursor)));
    }
    return cursor ? `<code>${inner}${escapeCode(token.text.slice(cursor))}</code>` : html;
  };
  renderer.text = function (token: Tokens.Text | Tokens.Escape) {
    if (linkDepth || ('tokens' in token && token.tokens)) {
      return Renderer.prototype.text.call(this, token);
    }
    // Let marked escape both the surrounding prose and the exact matched label.
    const render = (text: string) => Renderer.prototype.text.call(this, { ...token, text });
    let cursor = 0;
    let html = '';
    for (const { link, start, length } of fileTokens(token.text, targets)) {
      html += render(token.text.slice(cursor, start));
      cursor = start + length;
      html += anchor(link, render(token.text.slice(start, cursor)));
    }
    return html + render(token.text.slice(cursor));
  };
  return { renderer, destinations, routes, images };
}

// Grant and navigation policy for the surface displaying the Markdown.
export interface MarkdownOptions {
  /** Files the caller can offer through this document's links. */
  fileLinks?: TranscriptFileLink[];
  /** Optional display base for generated viewer links, not a file grant. */
  registeredBase?: string;
  /** Whether ordinary workbench routes can be followed from the document. */
  allowAppRoutes?: boolean;
}

// Pairs sanitized Markdown HTML with the original input for each authenticated enhancement slot.
export function renderMarkdownDocument(markdown: string, options?: MarkdownOptions) {
  const rich = markdownEmbeds();
  const allowAppRoutes = options?.allowAppRoutes ?? true;
  const links = options?.fileLinks ?? [];
  const files = links.length
    ? fileRenderer(links, !allowAppRoutes, options?.registeredBase)
    : undefined;
  if (allowAppRoutes && files) {
    for (const link of links) files.routes.add(buildFileViewerRoute(link.token));
  }
  const parsed = rich.parser.parse(markdown, files ? { renderer: files.renderer } : undefined);
  return {
    html: sanitize(typeof parsed === 'string' ? parsed : '', allowAppRoutes, files, rich.markers),
    embeds: rich.embeds,
  };
}
