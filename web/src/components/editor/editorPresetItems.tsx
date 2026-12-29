import type { MenuProps } from 'antd';
import type { useExternalEditor } from '../../state/useExternalEditor';
import {
  type EditorId,
  type EditorLocation,
  editorLabels,
  editors,
} from '../../utils/externalEditor';
import { CurrentEditorMark, EditorIcon } from './EditorIcons';

/** Names the action that launches the current default editor. */
export function openInEditorLabel(editor: EditorId) {
  return `Open in ${editorLabels[editor]}`;
}

/** Builds preset choices that launch synchronously before remembering the selected editor. */
export function buildEditorPresetItems(
  { editor, openTarget, selectEditor }: NonNullable<ReturnType<typeof useExternalEditor>>,
  location: EditorLocation,
  keyPrefix = '',
  afterSelect?: () => void,
): NonNullable<MenuProps['items']> {
  return editors.map((id) => ({
    key: `${keyPrefix}${id}`,
    icon: <EditorIcon editor={id} />,
    label: editorLabels[id],
    extra: id === editor ? <CurrentEditorMark /> : undefined,
    onClick: () => {
      openTarget(location, id);
      selectEditor(id);
      afterSelect?.();
    },
  }));
}
