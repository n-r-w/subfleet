import { createContext, type ReactNode, useContext } from 'react';
import {
  autoConnection,
  buildEditorUri,
  defaultEditor,
  type EditorConnection,
  type EditorId,
  type EditorLocation,
  editors,
  openEditorUri,
  resolveConnectionTarget,
  validateCustomSshHost,
} from '../utils/externalEditor';
import { useStoredValue } from './usePreference';

/** Preference keys shared across Workbench tabs on this origin. */
const editorKey = 'subfleet.externalEditor.id';
const connectionKey = 'subfleet.externalEditor.connection';

/** Accepts only known editor schemes from browser storage. */
function parseEditor(raw: string): EditorId {
  return editors.find((id) => raw === id) ?? defaultEditor;
}

/** Recovers from missing or invalid connection data in browser storage. */
function parseConnection(raw: string): EditorConnection {
  try {
    const value = JSON.parse(raw);
    if (value?.mode === 'local') return { mode: 'local' };
    if (
      value?.mode === 'ssh' &&
      typeof value.sshHost === 'string' &&
      validateCustomSshHost(value.sshHost)
    )
      return { mode: 'ssh', sshHost: value.sshHost.trim() };
  } catch {
    // Incorrect or obsolete storage data falls back to auto detection.
  }
  return autoConnection;
}

/** Preferences and setters owned by the outermost editor provider. */
function useEditorPreferences() {
  const [editor, selectEditor] = useStoredValue<EditorId>(
    editorKey,
    defaultEditor,
    parseEditor,
    String,
    true,
  );
  const [connection, setConnection] = useStoredValue(
    connectionKey,
    autoConnection,
    parseConnection,
    JSON.stringify,
    true,
  );
  return { editor, selectEditor, connection, setConnection };
}

/** Shared browser preferences, independent of the current daemon metadata. */
const Preferences = createContext<ReturnType<typeof useEditorPreferences> | undefined>(undefined);
/** Innermost available daemon user for automatic SSH. */
const HostUser = createContext<string | undefined>(undefined);

/** Owns preferences for the top-level Workbench or standalone view. */
function EditorPreferences({
  children,
}: {
  /** Workbench surfaces sharing these choices. */ children: ReactNode;
}) {
  return <Preferences.Provider value={useEditorPreferences()}>{children}</Preferences.Provider>;
}

/** Shares preferences across surfaces while allowing nested views to supply daemon metadata. */
export function ExternalEditorProvider({
  children,
  hostUser,
}: {
  /** Surfaces that can launch an external editor. */
  children: ReactNode;
  /** Confirmed daemon username, or undefined to inherit it. */
  hostUser?: string;
}) {
  const parent = useContext(Preferences);
  const parentUser = useContext(HostUser);
  const content = <HostUser.Provider value={hostUser ?? parentUser}>{children}</HostUser.Provider>;
  return parent ? content : <EditorPreferences>{content}</EditorPreferences>;
}

/** Provides current choices and synchronous launch for the nearest host. */
export function useExternalEditor() {
  const prefs = useContext(Preferences);
  const hostUser = useContext(HostUser);
  if (!prefs) return undefined;
  const effectiveTarget = resolveConnectionTarget({
    hostname: window.location.hostname,
    hostUser,
    override: prefs.connection,
  });
  function openTarget(location: EditorLocation, editor = prefs?.editor ?? defaultEditor) {
    openEditorUri(buildEditorUri({ ...location, editor, target: effectiveTarget }));
  }
  return { ...prefs, editors, effectiveTarget, openTarget };
}
