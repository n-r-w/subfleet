import { Marked, type MarkedExtension, type Tokens } from 'marked';

// Only this reserved attribute can be used to pass authenticated slots through sanitization.
export const embedAttribute = 'data-sf-markdown-embed';

// Canonical fence languages and the names displayed in the diagram viewer.
export const diagramLabels = new Map([
  ['mermaid', 'Mermaid'],
  ['plantuml', 'PlantUML'],
  ['dot', 'Graphviz'],
  ['d2', 'D2'],
  ['nomnoml', 'nomnoml'],
]);

// The Graphviz fence name aliases the engine's canonical DOT identifier.
const graphvizAlias = 'graphviz';
const dotLanguage = 'dot';

// Matches an opening fence and captures its marker, not its info string.
const fenceOpen = /^ {0,3}(`{3,}|~{3,})[^\n]*\n/;

// Extracts the first non-whitespace token from a fenced code block's info string.
function codeLanguage(token: Tokens.Code) {
  return token.lang?.trim().split(/\s/, 1)[0] || undefined;
}

// Marked also emits code tokens for unclosed fences. Require a real closing line.
function diagramLanguage(token: Tokens.Code) {
  const info = token.lang?.toLowerCase().split(/\s/, 1)[0] ?? '';
  const language = info === graphvizAlias ? dotLanguage : info;
  if (!diagramLabels.has(language)) return;
  const open = fenceOpen.exec(token.raw);
  const fence = open?.[1];
  if (!open || !fence) return;
  const close = new RegExp(`^ {0,3}${fence.charAt(0)}{${fence.length},}[ \\t]*$`);
  // Inspect the last nonblank line, so a shorter or differently indented fence cannot close it.
  const body = token.raw.slice(open[0].length).replace(/(?:\n[ \t]*)+$/, '');
  if (close.test(body.slice(body.lastIndexOf('\n') + 1))) return language;
}

// Display delimiters are accepted on a line of their own or around one complete line.
const displayPatterns = [
  /^ {0,3}\$\$[ \t]*\n([\s\S]*?)(?<=\n) {0,3}\$\$[ \t]*(?:\n|$)/,
  /^ {0,3}\\\[[ \t]*\n([\s\S]*?)(?<=\n) {0,3}\\\][ \t]*(?:\n|$)/,
  /^ {0,3}\$\$((?:\\[^\n]|[^$\\\n])+?)\$\$[ \t]*(?:\n|$)/,
  /^ {0,3}\\\[((?:\\(?!\])[^\n]|[^\\\n])+?)\\\][ \t]*(?:\n|$)/,
];

// Single dollars must touch their operands. A closing dollar cannot start a word or price;
// an unmatched dollar in prose cannot consume ordinary Markdown code or link destinations.
const inlinePatterns = [
  /^\$(?![\s$])((?:\\[^\n]|(?!\]\()[^$`\\\n])+?)(?<!\s)\$(?![\p{L}\p{N}$])/u,
  /^\\\(((?:\\(?!\))[^\n]|[^\\\n])+?)\\\)/,
];

// Finds an anchored math token without scanning for it in later Markdown blocks.
function matchMath(src: string, patterns: RegExp[]) {
  for (const pattern of patterns) {
    const match = pattern.exec(src);
    const source = match?.[1];
    if (match?.index === 0 && source?.trim()) return { raw: match[0], source };
  }
}

// Token types must be distinct so Marked can dispatch them in either parser context.
const inlineMath = 'sfInlineMath';
const displayMath = 'sfDisplayMath';

// A source fragment paired with the rendering mode selected by the Markdown syntax.
export type MarkdownEmbed =
  | {
      /** Canonical diagram renderer identifier. */
      language: string;
      /** Code body, without the Markdown fence. */
      source: string;
    }
  | {
      /** True for standalone equations and false for prose math. */
      display: boolean;
      /** LaTeX body, without its delimiters. */
      source: string;
    }
  | {
      /** Raw code body without Markdown fences or indentation. */
      code: string;
      /** Optional first info-string token from a fenced code block. */
      fenceLang?: string;
    };

// Builds a parser and a render-local map of slots that only its token renderers can mint.
export function markdownEmbeds() {
  const nonce = Array.from(crypto.getRandomValues(new Uint32Array(4))).join('-');
  const embeds: MarkdownEmbed[] = [];
  const markers = new Map<string, number>();
  function slot(embed: MarkdownEmbed) {
    const index = embeds.push(embed) - 1;
    const marker = `${nonce}-${index}`;
    markers.set(marker, index);
    const tag = 'display' in embed && !embed.display ? 'span' : 'div';
    return `<${tag} ${embedAttribute}="${marker}"></${tag}>`;
  }

  const mathExtensions: MarkedExtension['extensions'] = [
    {
      name: inlineMath,
      level: 'inline',
      start: (src) => src.search(/\$|\\\(/),
      tokenizer(src, tokens) {
        if (this.lexer.state.inRawBlock) return;
        // Do not reinterpret the second dollar of a display delimiter as inline math.
        if (tokens.at(-1)?.raw.endsWith('$')) return;
        const match = matchMath(src, inlinePatterns);
        if (match) return { type: inlineMath, raw: match.raw, text: match.source };
      },
      renderer: (token) => slot({ display: false, source: token.text }),
    },
    {
      name: displayMath,
      level: 'block',
      start(src) {
        // Marked passes the remaining document for each paragraph. Only a display
        // opener before the first blank line can interrupt this paragraph.
        for (const match of src.matchAll(/\n(?:[ \t]*\n|(?= {0,3}(?:\$\$|\\\[)))/g)) {
          if (match[0].length > 1) return;
          const start = match.index + 1;
          if (matchMath(src.slice(start), displayPatterns)) return start;
        }
      },
      tokenizer(src) {
        if (!/^ {0,3}(?:\$\$|\\\[)/.test(src)) return;
        const match = matchMath(src, displayPatterns);
        if (match) return { type: displayMath, raw: match.raw, text: match.source.trim() };
      },
      renderer: (token) => slot({ display: true, source: token.text }),
    },
    {
      name: 'code',
      renderer(token) {
        const code = token as Tokens.Code;
        const language = diagramLanguage(code);
        if (language) return slot({ language, source: code.text });
        const fenceLang = codeLanguage(code);
        return slot(fenceLang ? { code: code.text, fenceLang } : { code: code.text });
      },
    },
  ];
  const parser = new Marked({
    gfm: true,
    breaks: false,
    extensions: mathExtensions,
    walkTokens(token) {
      if (token.type !== 'image') return;
      // An image's alt text is plain text, not a destination for an HTML slot.
      parser.walkTokens((token as Tokens.Image).tokens, (child) => {
        if (child.type === inlineMath) Object.assign(child, { type: 'text', text: child.raw });
      });
    },
  });
  return { parser, embeds, markers };
}
