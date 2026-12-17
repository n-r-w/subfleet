import { describe, expect, it } from 'vitest';
import { highlightCodeLines, splitHighlightedLines } from './highlight';

describe('offline highlighting', () => {
  it('preserves nested multiline spans with independently balanced rows', () => {
    const start = '<span class="hljs-string"><span class="hljs-subst">';
    expect(splitHighlightedLines(`${start}a\n\nb</span></span>`)).toEqual(
      ['a', '', 'b'].map((line) => `${start + line}</span></span>`),
    );
    const lines = highlightCodeLines('/* x\r\ny */\r\n', 'go');
    expect(lines).toHaveLength(2);
    for (const line of lines) expect(line).toMatch(/^<span class="hljs-comment">.+<\/span>$/);
  });
  it('normalizes line endings, retaining real blank lines and escaping unsupported code', () => {
    expect(highlightCodeLines('<b>\r&\r\n\n', 'unknown')).toEqual(['&lt;b&gt;', '&amp;', '']);
    expect(highlightCodeLines('package main', 'go')[0]).toContain('hljs-keyword');
  });
  it('bypasses highlighting above either UTF-8 bytes or lines', () => {
    for (const extra of ['é'.repeat(131072), `${'\n'.repeat(10000)}end`]) {
      const lines = highlightCodeLines(`package <script>${extra}`, 'go');
      expect(lines[0]).toMatch(/^package &lt;script&gt;/);
    }
  });
});
