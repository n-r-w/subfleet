import { RightOutlined } from '@ant-design/icons';
import type { MenuProps } from 'antd';
import { useExternalEditor } from '../../state/useExternalEditor';
import { type EditorLocation, isEditorPath } from '../../utils/externalEditor';
import { EditorIcon } from './EditorIcons';
import { buildEditorPresetItems, openInEditorLabel } from './editorPresetItems';
import './OpenInEditorButton.css';

/** Menu key namespace shared by the default command and its preset choices. */
const openKey = 'open-in-editor';
const presetPrefix = 'editor:';

/** Lets parent menus distinguish editor commands from their own actions. */
export function isEditorMenuKey(key: string) {
  return key === openKey || key.startsWith(presetPrefix);
}

/** Builds a default launch action with a separate arrow for choosing a preset. */
export function useOpenInEditorMenuItem({
  onAction,
  ...location
}: EditorLocation & {
  /** Dismisses the surrounding dropdown after launching from the submenu title. */
  onAction?: () => void;
}): NonNullable<MenuProps['items']>[number] {
  const prefs = useExternalEditor();
  if (!prefs || !isEditorPath(location.absPath)) return null;
  const { editor, openTarget } = prefs;
  return {
    key: openKey,
    className: 'sf-editor-submenu',
    label: openInEditorLabel(editor),
    icon: <EditorIcon editor={editor} />,
    expandIcon: (
      <span className="ant-dropdown-menu-submenu-expand-icon sf-editor-submenu-arrow" aria-hidden>
        <RightOutlined />
      </span>
    ),
    onTitleClick: ({ domEvent }) => {
      // The arrow is for browsing presets, not for launching the default.
      if (domEvent.target instanceof Element && domEvent.target.closest('.sf-editor-submenu-arrow'))
        return;
      openTarget(location);
      onAction?.();
    },
    children: buildEditorPresetItems(prefs, location, presetPrefix),
  };
}
