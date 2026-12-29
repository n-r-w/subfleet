import { expect, it, vi } from 'vitest';
import {
  buildEditorUri,
  editors,
  isLoopbackHostname,
  openEditorUri,
  resolveConnectionTarget,
  validateCustomSshHost,
} from './externalEditor';

// Auto detection uses the page hostname, not a configured SSH port or daemon username on loopback.
it('resolves loopback and remote targets without an override', () => {
  // Arrange and act on the accepted loopback names.
  const loopbacks = ['localhost', '127.0.0.1', '::1', '[::1]', 'Dev.Localhost'];
  // Assert local loopback and remote IPv6 with optional user.
  expect(loopbacks.every(isLoopbackHostname)).toBe(true);
  expect(isLoopbackHostname('localhost.example')).toBe(false);
  expect(resolveConnectionTarget({ hostname: '127.0.0.1', override: { mode: 'auto' } })).toEqual({
    kind: 'local',
    source: 'auto',
  });
  expect(
    resolveConnectionTarget({
      hostname: '2001:db8::1',
      hostUser: 'dev',
      override: { mode: 'auto' },
    }),
  ).toEqual({ kind: 'ssh', host: 'dev@[2001:db8::1]', source: 'auto' });
  expect(resolveConnectionTarget({ hostname: 'workbox', override: { mode: 'auto' } })).toEqual({
    kind: 'ssh',
    host: 'workbox',
    source: 'auto',
  });
});

// A valid custom host overrides auto detection and a malformed value does not.
it('validates and resolves SSH aliases, ports, users and bracketed IPv6', () => {
  // Arrange representative inputs.
  const valid = ['devbox', 'host:22', 'me@host:2222', '[::1]', 'me@[::1]:22'];
  const invalid = [
    '',
    'host/a',
    'host?x',
    'host#x',
    'host\\a',
    'me@',
    '@host',
    'a@@b',
    'my host',
    'a\u0000b',
  ];
  // Act and assert.
  expect(valid.every(validateCustomSshHost)).toBe(true);
  expect(invalid.some(validateCustomSshHost)).toBe(false);
  const resolve = (sshHost: string) =>
    resolveConnectionTarget({ hostname: 'localhost', override: { mode: 'ssh', sshHost } });
  expect(resolve('  devbox  ')).toEqual({ kind: 'ssh', host: 'devbox', source: 'custom' });
  expect(resolve('bad/host')).toEqual({ kind: 'local', source: 'auto' });
  expect(resolveConnectionTarget({ hostname: 'workbox', override: { mode: 'local' } })).toEqual({
    kind: 'local',
    source: 'custom',
  });
});

// Directory and line formatting are distinct for both editor protocol families.
it('formats absolute POSIX paths and line locators for all seven editors', () => {
  // Arrange local and remote targets and a directory with reserved characters.
  const target = { kind: 'ssh', host: 'dev@host', source: 'auto' } as const;
  const local = { kind: 'local', source: 'auto' } as const;
  const absPath = '/work//dot.repo /a#?%//';
  // Act and assert each preset, file line, root and invalid path.
  expect(editors).toEqual([
    'vscode',
    'vscode-insiders',
    'cursor',
    'windsurf',
    'antigravity',
    'vscodium',
    'zed',
  ]);
  for (const editor of editors) {
    expect(buildEditorUri({ editor, absPath, isDir: true, line: 22, target })).toBe(
      editor === 'zed'
        ? 'zed://ssh/dev@host/work/dot.repo%20/a%23%3F%25/'
        : `${editor}://vscode-remote/ssh-remote+dev@host/work/dot.repo%20/a%23%3F%25/?windowId=_blank`,
    );
    expect(buildEditorUri({ editor, absPath, isDir: false, target })).toBe(
      editor === 'zed'
        ? 'zed://ssh/dev@host/work/dot.repo%20/a%23%3F%25'
        : `${editor}://vscode-remote/ssh-remote+dev@host/work/dot.repo%20/a%23%3F%25:1`,
    );
    expect(buildEditorUri({ editor, absPath, isDir: false, line: 22, target })).toBe(
      editor === 'zed'
        ? 'zed://ssh/dev@host/work/dot.repo%20/a%23%3F%25:22'
        : `${editor}://vscode-remote/ssh-remote+dev@host/work/dot.repo%20/a%23%3F%25:22`,
    );
  }
  expect(buildEditorUri({ editor: 'zed', absPath, isDir: false, line: 22, target: local })).toBe(
    'zed://file/work/dot.repo%20/a%23%3F%25:22',
  );
  expect(buildEditorUri({ editor: 'vscode', absPath: '/', isDir: true, target: local })).toBe(
    'vscode://file/?windowId=_blank',
  );
  expect(
    buildEditorUri({ editor: 'vscode', absPath: '/file/', isDir: false, line: 1.5, target: local }),
  ).toBe('vscode://file/file');
  expect(buildEditorUri({ editor: 'vscode', absPath: 'file', isDir: false, target: local })).toBe(
    '',
  );
});

// Launch hands the URI to a detached anchor in the caller's gesture.
it('clicks a detached anchor synchronously', () => {
  // Arrange an intercepted native click.
  const clicked = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (
    this: HTMLAnchorElement,
  ) {
    expect(this.isConnected).toBe(false);
    expect(this.getAttribute('href')).toBe('vscode://file/path');
    expect(this.rel).toBe('noopener noreferrer');
  });
  // Act.
  openEditorUri('vscode://file/path');
  // Assert.
  expect(clicked).toHaveBeenCalledOnce();
  clicked.mockRestore();
});
