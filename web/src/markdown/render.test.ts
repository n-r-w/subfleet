import { describe, expect, it } from 'vitest';
import { renderMarkdownDocument } from './render';

describe('renderMarkdownDocument', () => {
  // Formatted headings share a document-local namespace without global IDs.
  it('disambiguates repeated heading slugs', () => {
    // Arrange
    const box = document.createElement('div');
    // Act
    box.innerHTML = renderMarkdownDocument('# **Read** This!\n## Read This\n### Read This').html;
    // Assert
    expect(
      [...box.children].map((node) => [node.getAttribute('data-sf-heading'), node.id]),
    ).toEqual([
      ['read-this', ''],
      ['read-this-1', ''],
      ['read-this-2', ''],
    ]);
  });

  it('rewrites only granted destinations, preserving formatting and exact targets ahead of normalized variants', () => {
    const markdown =
      '[**report**](50%_report.md) [one](a%20b) [two](<c d>) [three](file:///a#L4-L8) [abs](/a) [exact](x%20y)';
    const fileLinks = [
      { raw_target: '50%_report.md', token: 'a/b' },
      { raw_target: 'a b', token: 'one' },
      { raw_target: 'c%20d', token: 'two' },
      { raw_target: 'file:///a#L4-L8', token: 'three', line_start: 4, line_end: 8 },
      { raw_target: '/a', token: 'four', line_start: 1 },
      { raw_target: 'x%20y', token: 'exact' },
      { raw_target: 'x y', token: 'other' },
    ];
    const box = document.createElement('div');
    box.innerHTML = renderMarkdownDocument(markdown, { fileLinks }).html;
    expect(
      [...box.querySelectorAll('a[href^="/files/"]')].map((a) => a.getAttribute('href')),
    ).toEqual([
      '/files/a%2Fb',
      '/files/one',
      '/files/two',
      '/files/three#L4-L8',
      '/files/four#L1',
      '/files/exact',
    ]);
    expect(box.querySelector('a strong')?.textContent).toBe('report');
    box.innerHTML = renderMarkdownDocument(markdown).html;
    expect(box.querySelector('a[href]')).toBeNull();
  });

  it('links complete prose and code spans without rewriting labels or code blocks', () => {
    // Arrange grants repeated in prose, link labels, code and longer ungranted paths.
    const source = [
      'README.md\u00a0(foo(1).go), `service.go` `a&b.go` [id]/page.tsx',
      '[README.md](https://example.com) [`service.go`](internal/service.go)',
      '<a href="https://example.com">README.md</a> <a href="https://example.com">`service.go`</a>',
      '<a href="https://example.com"><code>README.md</code></a> README.md',
      'README.md.old `cat service.go` <img src=x onerror=alert(1)> &lt;script&gt;',
      '',
      '```',
      'README.md',
      '```',
      '',
      '    service.go',
    ].join('\n');
    const fileLinks = [
      'README.md',
      'foo(1).go',
      'service.go',
      'a&b.go',
      '[id]/page.tsx',
      'internal/service.go',
    ].map((raw_target, i) => ({ raw_target, token: String(i) }));

    // Act through the sanitized transcript renderer.
    const box = document.createElement('div');
    const rendered = renderMarkdownDocument(source, { fileLinks });
    box.innerHTML = rendered.html;

    // Assert each original label has one anchor and only exact path tokens are rewritten.
    expect(
      [...box.querySelectorAll('a')].map((a) => [a.textContent, a.getAttribute('href')]),
    ).toEqual([
      ['README.md', '/files/0'],
      ['foo(1).go', '/files/1'],
      ['service.go', '/files/2'],
      ['a&b.go', '/files/3'],
      ['[id]/page.tsx', '/files/4'],
      ['README.md', 'https://example.com'],
      ['service.go', '/files/5'],
      ['README.md', 'https://example.com'],
      ['service.go', 'https://example.com'],
      ['README.md', 'https://example.com'],
      ['README.md', '/files/0'],
      ['service.go', '/files/2'],
    ]);
    expect(box.querySelector('code > a[href="/files/2"]')?.parentElement?.textContent).toBe(
      'cat service.go',
    );
    expect(box.querySelectorAll('a[href^="/files/"] > code')).toHaveLength(3);
    expect(rendered.embeds).toEqual([{ code: 'README.md' }, { code: 'service.go' }]);
    expect(box.querySelectorAll('[data-sf-markdown-embed]')).toHaveLength(2);
    expect(box.querySelector('pre a, a a, script, [onerror]')).toBeNull();
    expect(box.textContent).toContain('<script>');
  });

  // Quoted literal paths and inline command arguments reuse grants without creating nested anchors.
  it('links literal names and preserves code text and locator routes', () => {
    // Arrange transcript Markdown, grant-backed paths, and an ungranted quote.
    const source = [
      `"docs/My Notes.md#L12-L15" "docs/O'Brien.md#L4" ".env" "LICENSE#L12" "#notes.md" docs/c#guide.md#L12 [see internal/retry.go#L31] "ordinary prose"`,
      '`go test ./foo.go ./bar.go && <tag>` `docs/My Notes.md#L12-L15`',
      '[`go test ./foo.go`](https://example.com)',
      '',
      '```',
      './foo.go',
      '```',
    ].join('\n');
    const fileLinks = [
      { raw_target: 'docs/My Notes.md#L12-L15', token: 'notes', line_start: 12, line_end: 15 },
      { raw_target: "docs/O'Brien.md#L4", token: 'apostrophe', line_start: 4 },
      { raw_target: '.env', token: 'env' },
      { raw_target: 'LICENSE#L12', token: 'license', line_start: 12 },
      { raw_target: '#notes.md', token: 'leading-hash' },
      { raw_target: 'docs/c#guide.md#L12', token: 'hash', line_start: 12 },
      { raw_target: 'internal/retry.go#L31', token: 'retry', line_start: 31 },
      { raw_target: './foo.go', token: 'foo' },
      { raw_target: './bar.go', token: 'bar' },
    ];
    // Act through the sanitized Markdown renderer.
    const box = document.createElement('div');
    box.innerHTML = renderMarkdownDocument(source, { fileLinks }).html;
    // Assert complete links take precedence and inner links do not alter the code text.
    expect(
      [...box.querySelectorAll('a[href^="/files/"]')].map((a) => a.getAttribute('href')),
    ).toEqual([
      '/files/notes#L12-L15',
      '/files/apostrophe#L4',
      '/files/env',
      '/files/license#L12',
      '/files/leading-hash',
      '/files/hash#L12',
      '/files/retry#L31',
      '/files/foo',
      '/files/bar',
      '/files/notes#L12-L15',
    ]);
    expect(box.querySelector('code > a')?.parentElement?.textContent).toBe(
      'go test ./foo.go ./bar.go && <tag>',
    );
    expect(box.querySelector('pre a, a a, tag')).toBeNull();
  });

  it('matches Markdown destinations after exactly one HTML entity decoding pass', () => {
    // Arrange escaped punctuation and named, decimal and hex references.
    const source = String.raw`[x](foo\(1\)&amp;x.go#L10C1-L20C5) [y](a&#32;b&#x26;c) [z](a&amp;amp;b)`;
    const fileLinks = [
      { raw_target: 'foo(1)&x.go#L10C1-L20C5', token: 'x', line_start: 10, line_end: 20 },
      { raw_target: 'a b&c', token: 'y' },
      { raw_target: 'a&amp;b', token: 'z' },
      { raw_target: 'a&b', token: 'other' },
    ];

    // Act on the same destinations the daemon extracts.
    const box = document.createElement('div');
    box.innerHTML = renderMarkdownDocument(source, { fileLinks }).html;

    // Assert the original ranges and exact decoded targets are preserved.
    expect([...box.querySelectorAll('a')].map((a) => a.getAttribute('href'))).toEqual([
      '/files/x#L10-L20',
      '/files/y',
      '/files/z',
    ]);
  });

  it('uses granted document routes for paths and local images, including raw HTML', () => {
    const source = [
      '[**next**](../next.md#L3) `src.go` bare.txt [host](/etc/hosts) [task](/tasks/t)',
      '![banner](assets/a.png) <img src="assets/b.png" onerror="bad()">',
      "<img src='file:///tmp/icon.svg' onload='bad()'> ![other](/local.png)",
      '<img src="/etc/hosts"><img src="javascript:bad()"><img src="/api/v1/web/files/x/content?download=true">',
      '<img src="/api/v1/web/files/forged/content">',
    ].join('\n');
    const fileLinks = [
      { raw_target: '../next.md#L3', token: 'next', line_start: 3 },
      { raw_target: 'src.go', token: 'code' },
      { raw_target: 'bare.txt', token: 'plain' },
      { raw_target: 'assets/a.png', token: 'a/b' },
      { raw_target: 'assets/b.png', token: 'b' },
      { raw_target: 'file:///tmp/icon.svg', token: 'svg' },
    ];
    const box = document.createElement('div');
    box.innerHTML = renderMarkdownDocument(source, { fileLinks, allowAppRoutes: false }).html;
    expect([...box.querySelectorAll('a[href]')].map((a) => a.getAttribute('href'))).toEqual([
      '/files/next#L3',
      '/files/code',
      '/files/plain',
    ]);
    expect([...box.querySelectorAll('img[src]')].map((img) => img.getAttribute('src'))).toEqual([
      '/api/v1/web/files/a%2Fb/content',
      '/api/v1/web/files/b/content',
      '/api/v1/web/files/svg/content',
    ]);
    expect(box.querySelector('[onload], [onerror]')).toBeNull();
  });

  it('ignores anchor tags inside HTML comments when rewriting subsequent prose and code links', () => {
    const source = '<!-- <a href="old"> -->\n\nSee README.md and `README.md`.';
    const box = document.createElement('div');
    box.innerHTML = renderMarkdownDocument(source, {
      fileLinks: [{ raw_target: 'README.md', token: 'readme' }],
    }).html;
    expect([...box.querySelectorAll('a[href]')].map((a) => a.getAttribute('href'))).toEqual([
      '/files/readme',
      '/files/readme',
    ]);
  });

  it('isolates app routes and local images from previews without leaking policy across calls', () => {
    const source =
      '[host](/home/dev) [file](file:///x) [rel](a.md) [js](javascript:alert) [task](/tasks/t) [session](/sessions/s) [grant](/files/t) [web](https://example.com) [anchor](#a) ![](/local.png)';
    const box = document.createElement('div');
    for (const allowAppRoutes of [true, false, true]) {
      box.innerHTML = renderMarkdownDocument(source, {
        fileLinks: [{ raw_target: 'missing', token: 't' }],
        allowAppRoutes,
      }).html;
      expect([...box.querySelectorAll('a[href]')].map((a) => a.getAttribute('href'))).toEqual([
        ...(allowAppRoutes ? ['/tasks/t', '/sessions/s', '/files/t'] : []),
        'https://example.com',
        '#a',
      ]);
      expect(box.querySelector('img')?.getAttribute('src')).toBe(
        allowAppRoutes ? '/local.png' : null,
      );
    }
  });

  // Verifies script tags, inline event handlers, and javascript:/data: URIs are stripped while safe links and code blocks remain intact.
  it('strips dangerous HTML and unsafe URI schemes while preserving safe links and fenced code blocks', () => {
    // Arrange malicious and benign Markdown payloads.
    const input = [
      '# Report',
      '',
      '<script>window.__xss = true</script>',
      '<img src="x" onerror="alert(1)" />',
      '<img src="data:image/svg+xml;base64,PHN2Zy8+" alt="inline-data" />',
      '<img src="https://example.com/ok.png" alt="safe-img" />',
      '<img src="/local.png" alt="local-img" />',
      '',
      '[evil js](javascript:alert(1))',
      '[evil data](data:text/html,<script>alert(1)</script>)',
      '[evil proto-rel](//evil.example/phish)',
      '[safe https](https://example.com/docs)',
      '[safe http](http://localhost:7337/projects)',
      '[safe mail](mailto:ops@example.com)',
      '[safe path](/tasks/t_1)',
      '[safe anchor](#section-1)',
      '',
      '```ts',
      'const value = 42;',
      '```',
    ].join('\n');

    // Act render sanitized HTML and parse into a detached DOM container.
    const { html, embeds } = renderMarkdownDocument(input);
    const container = document.createElement('div');
    container.innerHTML = html;

    // Assert dangerous tags and attributes are absent.
    expect(container.querySelector('script')).toBeNull();
    expect(html.toLowerCase()).not.toContain('javascript:');
    expect(html.toLowerCase()).not.toContain('onerror');
    expect(html.toLowerCase()).not.toContain('data:image');
    expect(html.toLowerCase()).not.toContain('data:text/html');
    expect(html).not.toContain('//evil.example');

    // Assert image URI allowlist stripped data: and kept safe https:/ and / URLs.
    const images = Array.from(container.querySelectorAll('img'));
    const imgSrcs = images.map((img) => img.getAttribute('src'));
    expect(imgSrcs).toContain('https://example.com/ok.png');
    expect(imgSrcs).toContain('/local.png');
    for (const src of imgSrcs) {
      if (src !== null) {
        expect(src.startsWith('data:')).toBe(false);
      }
    }

    // Assert anchor URI allowlist preserved http/https/mailto///# and stripped unsafe hrefs.
    const linksByText = new Map(
      Array.from(container.querySelectorAll('a')).map((a) => [
        a.textContent,
        a.getAttribute('href'),
      ]),
    );
    expect(linksByText.get('evil js')).toBeNull();
    expect(linksByText.get('evil data')).toBeNull();
    expect(linksByText.get('evil proto-rel')).toBeNull();
    expect(linksByText.get('safe https')).toBe('https://example.com/docs');
    expect(linksByText.get('safe http')).toBe('http://localhost:7337/projects');
    expect(linksByText.get('safe mail')).toBe('mailto:ops@example.com');
    expect(linksByText.get('safe path')).toBe('/tasks/t_1');
    expect(linksByText.get('safe anchor')).toBe('#section-1');

    // Assert fenced code block is preserved cleanly as an authenticated embed slot.
    expect(embeds).toEqual([{ code: 'const value = 42;', fenceLang: 'ts' }]);
    expect(container.querySelectorAll('[data-sf-markdown-embed]')).toHaveLength(1);
  });
});
