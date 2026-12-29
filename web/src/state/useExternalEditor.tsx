import { createContext, type ReactNode, useCallback, useContext, useMemo } from 'react';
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

/** Computes the connection and launch callback once for the current provider scope. */
function useEditorScope(
  { editor, selectEditor, connection, setConnection }: ReturnType<typeof useEditorPreferences>,
  hostUser: string | undefined,
) {
  const hostname = window.location.hostname;
  const effectiveTarget = useMemo(
    () => resolveConnectionTarget({ hostname, hostUser, override: connection }),
    [hostname, hostUser, connection],
  );
  const openTarget = useCallback(
    (location: EditorLocation, preset = editor) => {
      openEditorUri(buildEditorUri({ ...location, editor: preset, target: effectiveTarget }));
    },
    [editor, effectiveTarget],
  );
  return { editor, selectEditor, connection, setConnection, hostUser, effectiveTarget, openTarget };
}

/** Editor choices and launcher for the nearest daemon user. */
const EditorScope = createContext<ReturnType<typeof useEditorScope> | undefined>(undefined);

/** Inputs shared by the root and nested editor providers. */
interface EditorProviderProps {
  /** Surfaces that can launch an external editor. */
  children: ReactNode;
  /** Confirmed daemon username, or undefined to inherit it. */
  hostUser?: string;
}

/** Owns browser preferences for the top-level Workbench or standalone view. */
function RootEditorProvider({ children, hostUser }: EditorProviderProps) {
  const scope = useEditorScope(useEditorPreferences(), hostUser);
  return <EditorScope.Provider value={scope}>{children}</EditorScope.Provider>;
}

/** Rebinds the launcher to a nested view while reusing the root preferences. */
function NestedEditorProvider({
  children,
  hostUser,
  parent,
}: EditorProviderProps & {
  /** Inherited user and browser preferences. */
  parent: ReturnType<typeof useEditorScope>;
}) {
  const scope = useEditorScope(parent, hostUser ?? parent.hostUser);
  return <EditorScope.Provider value={scope}>{children}</EditorScope.Provider>;
}

/** Shares preferences across surfaces while allowing nested views to supply daemon metadata. */
export function ExternalEditorProvider(props: EditorProviderProps) {
  const parent = useContext(EditorScope);
  if (!parent) return <RootEditorProvider {...props} />;
  return <NestedEditorProvider {...props} parent={parent} />;
}

/** Provides current choices and synchronous launch for the nearest host. */
export function useExternalEditor() {
  return useContext(EditorScope);
}
