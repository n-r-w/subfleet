/** Built-in scheme IDs in menu order, paired with their display names. */
export const editorLabels = {
  vscode: 'VS Code',
  'vscode-insiders': 'VS Code Insiders',
  cursor: 'Cursor',
  windsurf: 'Windsurf',
  antigravity: 'Antigravity',
  vscodium: 'VSCodium',
  zed: 'Zed',
} as const;

/** An allow-listed editor protocol. */
export type EditorId = keyof typeof editorLabels;
/** Presets in display order. */
export const editors = Object.keys(editorLabels) as EditorId[];
/** Initial editor when no supported preference is stored. */
export const defaultEditor: EditorId = 'vscode';
/** The browser's requested connection mode. */
export type EditorConnection = {
  /** Whether to infer a target, stay local, or use an SSH override. */
  mode: 'auto' | 'local' | 'ssh';
  /** SSH alias or destination, used only in SSH mode. */
  sshHost?: string;
};
/** The preference used in the absence of an override. */
export const autoConnection: EditorConnection = { mode: 'auto' };
/** The effective destination and how it was picked. */
type ConnectionTarget = (
  | { /** Launch on the browser's machine. */ kind: 'local' }
  | { /** Connect to an SSH destination. */ kind: 'ssh' /** SSH destination. */; host: string }
) & {
  /** Distinguishes inferred from explicit destinations. */
  source: 'auto' | 'custom';
};
/** The host path and optional source location to open. */
export type EditorLocation = {
  /** Absolute POSIX host path, when available. */
  absPath?: string;
  /** Directories open as editor workspaces rather than source files. */
  isDir: boolean;
  /** Optional one-based source line. */
  line?: number;
};

/** Tests whether the browser is addressing its own machine. */
export function isLoopbackHostname(hostname: string): boolean {
  return /^(?:localhost|127\.0\.0\.1|\[::1\]|::1)$|\.localhost$/i.test(hostname);
}

/** Accepts an SSH alias or user/host with optional numeric port and bracketed IPv6. */
export function validateCustomSshHost(value: string): boolean {
  return /^(?:[\w.-]+@)?(?:[\w.-]+|\[[\da-f:.]*:[\da-f:.]*\])(?::\d+)?$/i.test(value.trim());
}

/** Applies the explicit override first, falling back to the browser hostname. */
export function resolveConnectionTarget({
  hostname,
  hostUser,
  override,
}: {
  /** Hostname without the Workbench HTTP port. */
  hostname: string;
  /** Optional daemon OS username. */
  hostUser?: string;
  /** Browser-specific preference. */
  override: EditorConnection;
}): ConnectionTarget {
  if (override.mode === 'local') return { kind: 'local', source: 'custom' };
  const custom = override.sshHost?.trim();
  if (override.mode === 'ssh' && custom && validateCustomSshHost(custom))
    return { kind: 'ssh', host: custom, source: 'custom' };
  if (isLoopbackHostname(hostname)) return { kind: 'local', source: 'auto' };
  const host = hostname.includes(':') && !hostname.startsWith('[') ? `[${hostname}]` : hostname;
  return { kind: 'ssh', host: hostUser ? `${hostUser}@${host}` : host, source: 'auto' };
}

/** Determines whether the launcher has a host path rather than a relative reference. */
export function isEditorPath(path: string | undefined): path is string {
  return !!path?.startsWith('/');
}

/** Builds an allow-listed desktop protocol URI, or an empty string for invalid paths. */
export function buildEditorUri({
  editor,
  absPath,
  isDir,
  line,
  target,
}: EditorLocation & {
  /** Editor protocol to invoke. */
  editor: EditorId;
  /** Local or SSH destination. */
  target: ConnectionTarget;
}): string {
  if (!isEditorPath(absPath)) return '';
  const path = `/${absPath.split('/').filter(Boolean).map(encodeURIComponent).join('/')}`;
  const explicitLine = line && line > 0 && Number.isInteger(line) ? line : undefined;
  // VS Code's vscode-remote handler treats remote paths without :line as folder workspaces.
  const fileLine = explicitLine ?? (target.kind === 'ssh' && editor !== 'zed' ? 1 : undefined);
  const suffix = isDir ? (path === '/' ? '' : '/') : fileLine ? `:${fileLine}` : '';
  const pathPart = `${path}${suffix}`;
  if (editor === 'zed')
    return target.kind === 'ssh' ? `zed://ssh/${target.host}${pathPart}` : `zed://file${pathPart}`;
  const destination = target.kind === 'ssh' ? `vscode-remote/ssh-remote+${target.host}` : 'file';
  return `${editor}://${destination}${pathPart}${isDir ? '?windowId=_blank' : ''}`;
}

/** Invokes a desktop handler within the original gesture without changing the route. */
export function openEditorUri(uri: string): void {
  if (!uri) return;
  const link = document.createElement('a');
  link.href = uri;
  link.rel = 'noopener noreferrer';
  link.click();
}
