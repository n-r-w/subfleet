import { RightOutlined } from '@ant-design/icons';
import type { MenuProps } from 'antd';
import { useExternalEditor } from '../../state/useExternalEditor';
import { type EditorLocation, editorLabels, isEditorPath } from '../../utils/externalEditor';
import { EditorIcon } from './EditorIcons';
import './OpenInEditorButton.css';

/** Menu key namespace shared by the default command and its preset choices. */
const openKey = 'open-in-editor';
const presetPrefix = 'editor:';

/** Lets parent menus distinguish editor commands from their own actions. */
export function isEditorMenuKey(key: string) {
  return key === openKey || key.startsWith(presetPrefix);
}

/** Reusable menu configuration for the split title and submenu arrow. */
export const editorSubmenuTrigger = 'click' satisfies MenuProps['triggerSubMenuAction'];

/** Builds a default launch action with a separate arrow for choosing a preset. */
export function useOpenInEditorMenuItem({
  onAction,
  ...location
}: EditorLocation & {
  /** Dismisses the surrounding dropdown after launch. */
  onAction?: () => void;
}): NonNullable<MenuProps['items']>[number] {
  const prefs = useExternalEditor();
  if (!prefs || !isEditorPath(location.absPath)) return null;
  const { editor, editors, openTarget, selectEditor } = prefs;
  return {
    key: openKey,
    label: `Open in ${editorLabels[editor]}`,
    icon: <EditorIcon editor={editor} />,
    expandIcon: (
      <span className="ant-dropdown-menu-submenu-expand-icon sf-editor-submenu-arrow" aria-hidden>
        <RightOutlined />
      </span>
    ),
    onTitleClick: ({ domEvent }) => {
      // Leave arrow clicks to AntD's normal submenu trigger (also usable by keyboard).
      if (domEvent.target instanceof Element && domEvent.target.closest('.sf-editor-submenu-arrow'))
        return;
      openTarget(location);
      onAction?.();
    },
    children: editors.map((id) => ({
      key: `${presetPrefix}${id}`,
      label: editorLabels[id],
      icon: <EditorIcon editor={id} />,
      onClick: () => {
        openTarget(location, id);
        selectEditor(id);
        onAction?.();
      },
    })),
  };
}
