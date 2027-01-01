import {
  CopyOutlined,
  ScissorOutlined,
  SearchOutlined,
  SelectOutlined,
  SnippetsOutlined,
} from '@ant-design/icons';
import { selectAll } from '@codemirror/commands';
import type { EditorView } from '@codemirror/view';
import { App, type MenuProps } from 'antd';
import { useCallback, useId, useState } from 'react';
import { formatLineLocator } from '../../utils/fileReferences';
import { type SymbolHit, symbolAt } from '../codenav/navigationExtension';
import { useOpenInEditorMenuItem } from '../editor/OpenInEditorMenuItem';
import { type ReferenceActionsProps, useCopyReferenceItems } from '../files/ReferenceActions';
import { PointDropdown, type PointMenuAnchor, useDismissPointMenuOnScroll } from '../ui/ActionRow';
import { editorLines } from './lineSelection';
import './EditorContextMenu.css';

/** Menu commands and platform-specific keyboard hints. */
const findLabel = 'Find References',
  cut = 'Cut',
  copyLabel = 'Copy',
  paste = 'Paste',
  restricted = 'Paste (restricted)',
  selectLabel = 'Select all',
  copied = 'Copied';
const mod = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘' : 'Ctrl+';
const pasteShortcut = `${mod}V`;
const useShortcut = `Use ${pasteShortcut}`;
const restrictedHint = `Clipboard read is unavailable over plain HTTP. Press ${pasteShortcut} or Shift+Right-click.`;
const deniedHint = `Cannot read the clipboard. ${useShortcut} to paste.`;

/** Keep shortcuts and resolved line tags aligned beside the primary label. */
function withHint(label: string, hint: string) {
  return (
    <span className="sf-editor-menu-label">
      <span>{label}</span>
      {hint === useShortcut ? <kbd>{hint}</kbd> : <small>{hint}</small>}
    </span>
  );
}

/** Path capabilities supplied by the active viewer. */
export interface EditorMenuOptions extends Pick<ReferenceActionsProps, 'absPath' | 'baseDir'> {
  /** Existing host file eligible for external launch. */
  editorPath?: string;
}

/** A context target snapshots text before dropdown autofocus clears browser selection. */
interface MenuTarget {
  /** Pane owning the command. */
  view: EditorView;
  /** Opening document and selection used to validate clipboard edits. */
  state: EditorView['state'];
  /** Client point for the shared floating dropdown. */
  anchor: PointMenuAnchor;
  /** Old-side text never identifies a line on disk. */
  baseline: boolean;
  /** Selected text from CodeMirror or a deleted widget. */
  text: string;
  /** Deleted widget, outside the CodeMirror document. */
  chunk?: Element;
  /** Hit before the dropdown takes focus. */
  symbol?: SymbolHit;
}

/** A refresh can preserve offsets but replace the selected text. */
function isCurrent({ view, state }: MenuTarget) {
  return view.state.doc === state.doc && view.state.selection.eq(state.selection);
}

/** Test the pointer against a rendered text rectangle in client coordinates. */
function hitsText(event: MouseEvent, rect: Pick<DOMRect, 'left' | 'right' | 'top' | 'bottom'>) {
  const { clientX: x, clientY: y } = event;
  return rect.left <= x && x < rect.right && rect.top <= y && y < rect.bottom;
}

/** Deleted chunks are DOM widgets, not positions in the editable document. */
function selectedChunkText(chunk: Element, event: MouseEvent) {
  const selection = window.getSelection();
  if (!selection?.rangeCount || selection.isCollapsed) return '';
  const range = selection.getRangeAt(0);
  if (!chunk.contains(range.commonAncestorContainer)) return '';
  const hit = Array.from(range.getClientRects()).some((rect) => hitsText(event, rect));
  return hit ? selection.toString() : '';
}

/** Mouse actions handled by the editor rather than the browser. */
function customPointer(event: MouseEvent) {
  return (
    !event.shiftKey &&
    !('pointerType' in event && event.pointerType === 'touch') &&
    !window.matchMedia?.('(hover: none)').matches &&
    !(event.target instanceof Element && event.target.closest('a[href]'))
  );
}

/** Stop native focus from overwriting the editor selection between press and contextmenu. */
export function preserveMenuSelection(event: PointerEvent) {
  if (event.button === 2 && customPointer(event)) event.preventDefault();
}

/** Resolve keyboard and pointer targets without stealing native browser gestures. */
function menuTarget(
  event: MouseEvent | KeyboardEvent,
  view: EditorView,
  baseline: boolean,
  navigable: boolean,
): MenuTarget | undefined {
  const element = event.target instanceof Element ? event.target : null;
  const origin = view.contentDOM;
  const { main } = view.state.selection;
  let anchor: PointMenuAnchor;
  let offset: number | undefined;
  if (event instanceof KeyboardEvent) {
    if (element?.closest('a[href]')) return;
    if (event.key !== 'ContextMenu' && !(event.shiftKey && event.key === 'F10')) return;
    const caret = view.coordsAtPos(main.head);
    const point = caret
      ? { left: caret.left, top: caret.bottom }
      : view.scrollDOM.getBoundingClientRect();
    anchor = { left: point.left, top: point.top, origin };
  } else {
    if (!customPointer(event)) return;
    anchor = { left: event.clientX, top: event.clientY, origin };
    const chunk = element?.closest('.cm-deletedChunk');
    if (chunk) {
      const text = selectedChunkText(chunk, event);
      return { view, state: view.state, anchor, baseline: true, chunk, text };
    }
    // At a shared insertion boundary, CodeMirror identifies which glyph was hit.
    const { pos, assoc } = view.posAndSideAtCoords({ x: event.clientX, y: event.clientY }, false);
    const hit = assoc < 0 ? pos - 1 : pos;
    offset = hit;
    // Beyond a row's text the closest glyph may still be its selected last character.
    const inside = hit >= main.from && hit < main.to;
    const edge = inside && (pos === main.from || pos === main.to) && view.coordsForChar(hit);
    if (!inside || (edge && !hitsText(event, edge))) view.dispatch({ selection: { anchor: pos } });
  }
  const { from, to } = view.state.selection.main;
  return {
    view,
    state: view.state,
    anchor,
    baseline,
    symbol: navigable && !baseline ? symbolAt(view, event, offset) : undefined,
    text: view.state.sliceDoc(from, to),
  };
}

/** Shares one context menu between the panes of a viewer. */
export function useEditorContextMenu(
  { absPath, baseDir, editorPath }: EditorMenuOptions = {},
  findReferences?: (view: EditorView, hit: SymbolHit) => void,
) {
  const [opened, setTarget] = useState<MenuTarget>();
  const target = opened && isCurrent(opened) ? opened : undefined;
  if (opened && !target) setTarget(undefined);
  const dismiss = useCallback(() => setTarget(undefined), []);
  useDismissPointMenuOnScroll(target?.anchor.origin, dismiss);
  const openMenu = useCallback(
    (event: MouseEvent | KeyboardEvent, view: EditorView, baseline = false) => {
      const next = menuTarget(event, view, baseline, !!findReferences);
      if (!next) return false;
      event.preventDefault();
      setTarget(next);
      return true;
    },
    [findReferences],
  );
  const { message } = App.useApp();
  const noticeKey = useId();
  const lineRange = target && !target.baseline ? editorLines(target.view) : undefined;
  const references = useCopyReferenceItems(
    { absPath, baseDir, lineRange },
    noticeKey,
    lineRange ? (label) => withHint(label, formatLineLocator(lineRange)) : undefined,
  );
  const open = useOpenInEditorMenuItem({
    absPath: editorPath,
    isDir: false,
    line: lineRange?.start,
    onAction: dismiss,
    renderLabel: lineRange ? (label) => withHint(label, `L${lineRange.start}`) : undefined,
  });
  const items: NonNullable<MenuProps['items']> = [];
  if (target) {
    const { view, text, baseline, chunk } = target;
    const editable = !baseline && !view.state.readOnly;
    const canPaste = typeof navigator.clipboard?.readText === 'function';
    // A clipboard permission prompt can outlive the selection or the pane.
    const canEdit = () => view.dom.isConnected && !view.state.readOnly && isCurrent(target);
    function replace(value: string, userEvent: string) {
      if (!canEdit()) return;
      view.dispatch({ ...view.state.replaceSelection(value), userEvent, scrollIntoView: true });
      view.focus();
    }
    async function pasteClipboard() {
      let value: string;
      try {
        value = await navigator.clipboard.readText();
      } catch {
        if (canEdit()) view.focus();
        void message.info(deniedHint);
        return;
      }
      if (value) replace(value, 'input.paste');
    }
    if (editable)
      items.push({
        key: cut,
        icon: <ScissorOutlined aria-hidden />,
        label: withHint(cut, `${mod}X`),
        disabled: !text,
        onClick: async () => {
          if (canEdit() && (await references.copy(text))) replace('', 'delete.cut');
        },
      });
    items.push({
      key: copyLabel,
      icon: <CopyOutlined aria-hidden />,
      label: withHint(copyLabel, `${mod}C`),
      disabled: !text,
      onClick: async () => {
        if (await references.copy(text)) void message.success({ key: noticeKey, content: copied });
      },
    });
    if (editable)
      items.push({
        key: paste,
        icon: <SnippetsOutlined aria-hidden />,
        disabled: !canPaste,
        title: canPaste ? undefined : restrictedHint,
        label: canPaste ? withHint(paste, pasteShortcut) : withHint(restricted, useShortcut),
        onClick: pasteClipboard,
      });
    items.push({
      key: selectLabel,
      icon: <SelectOutlined aria-hidden />,
      label: withHint(selectLabel, `${mod}A`),
      onClick: () => {
        if (chunk) window.getSelection()?.selectAllChildren(chunk);
        else {
          selectAll(view);
          view.focus();
        }
      },
    });
    const { symbol } = target;
    if (symbol && findReferences)
      items.push(
        { type: 'divider' },
        {
          key: findLabel,
          label: findLabel,
          icon: <SearchOutlined aria-hidden />,
          onClick: () => {
            dismiss();
            if (view.dom.isConnected && isCurrent(target)) findReferences(view, symbol);
          },
        },
      );
    if (references.items.length) items.push({ type: 'divider' }, ...references.items);
    if (open) items.push({ type: 'divider' }, open);
  }
  const menu = (
    <>
      {target && (
        <PointDropdown
          anchor={target.anchor}
          menu={{
            items,
            onKeyDown: (event) => {
              if (event.key === 'Escape') target.view.focus();
            },
          }}
          onOpenChange={(visible) => {
            if (!visible) dismiss();
          }}
        />
      )}
      {references.manualDialog}
    </>
  );
  return { openMenu, menu };
}
