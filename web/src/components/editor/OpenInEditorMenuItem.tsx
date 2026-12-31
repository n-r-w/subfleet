import { RightOutlined, SettingOutlined } from '@ant-design/icons';
import type { MenuProps } from 'antd';
import { type ReactNode, useState } from 'react';
import { useExternalEditor } from '../../state/useExternalEditor';
import { type EditorLocation, isEditorPath } from '../../utils/externalEditor';
import { menuItemWithReason } from '../ui/ViewHeader';
import { EditorIcon } from './EditorIcons';
import { buildEditorPresetItems, openInEditorLabel } from './editorPresetItems';
import { EditorConnectionModal } from './OpenInEditorButton';
import './OpenInEditorButton.css';

/** Menu key namespace shared by the default command, preset choices, and connection settings. */
const openKey = 'open-in-editor';
const presetPrefix = 'editor:';
const connectionKey = `${presetPrefix}connection`;
const connectionLabel = 'Connection settings…';
const localMachineLabel = 'Local machine';

/** Lets parent menus distinguish editor commands from their own actions. */
export function isEditorMenuKey(key: string) {
  return key === openKey || key.startsWith(presetPrefix);
}

/** Options for building an external-editor submenu item. */
interface EditorMenuItemOptions extends EditorLocation {
  /** Dismisses the surrounding dropdown after launching from the submenu title or opening settings. */
  onAction?: () => void;
  /** Adds context such as a target line beside the default editor label. */
  renderLabel?: (label: string) => ReactNode;
  /** Disables opening when the target path is known to be unavailable on disk. */
  disabled?: boolean;
  /** Inline explanation shown alongside the disabled editor menu entry. */
  disabledReason?: string;
  /** Opens the local/SSH connection override dialog when supplied by a header overflow menu. */
  onOpenConnection?: () => void;
}

/** Builds a default launch action with a separate arrow for choosing a preset. */
export function useOpenInEditorMenuItem({
  onAction,
  renderLabel,
  disabled,
  disabledReason,
  onOpenConnection,
  ...location
}: EditorMenuItemOptions): NonNullable<MenuProps['items']>[number] {
  const prefs = useExternalEditor();
  if (!prefs || !isEditorPath(location.absPath)) return null;
  const { editor, effectiveTarget, openTarget } = prefs;
  if (disabled) {
    return {
      key: openKey,
      disabled: true,
      icon: <EditorIcon editor={editor} />,
      title: disabledReason,
      label: menuItemWithReason(openInEditorLabel(editor), disabledReason),
    };
  }
  const children: NonNullable<MenuProps['items']> = buildEditorPresetItems(
    prefs,
    location,
    presetPrefix,
  );
  if (onOpenConnection) {
    const targetSummary = `${effectiveTarget.kind === 'ssh' ? effectiveTarget.host : localMachineLabel} · ${effectiveTarget.source}`;
    children.push(
      { type: 'divider' },
      {
        key: connectionKey,
        icon: <SettingOutlined aria-hidden />,
        label: menuItemWithReason(connectionLabel, targetSummary),
        onClick: () => {
          onAction?.();
          onOpenConnection();
        },
      },
    );
  }
  return {
    key: openKey,
    className: 'sf-editor-submenu',
    label: renderLabel ? renderLabel(openInEditorLabel(editor)) : openInEditorLabel(editor),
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
    children,
  };
}

/** Pairs a header overflow editor menu item with its shared connection override dialog. */
export function useHeaderEditorMenu(options: Omit<EditorMenuItemOptions, 'onOpenConnection'>) {
  const [connectionOpen, setConnectionOpen] = useState(false);
  const item = useOpenInEditorMenuItem({
    ...options,
    onOpenConnection: () => setConnectionOpen(true),
  });
  return {
    item,
    modal: <EditorConnectionModal open={connectionOpen} onClose={() => setConnectionOpen(false)} />,
  };
}
