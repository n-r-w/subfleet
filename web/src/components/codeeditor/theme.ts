import { HighlightStyle, syntaxHighlighting } from '@codemirror/language';
import type { Extension } from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import { tags } from '@lezer/highlight';

/**
 * Syntax highlighting style mapped directly onto Subfleet's existing theme tokens so dark and
 * light themes stay consistent without duplicating color tables.
 */
export const subfleetHighlightStyle = HighlightStyle.define([
  {
    tag: [
      tags.keyword,
      tags.operatorKeyword,
      tags.controlKeyword,
      tags.moduleKeyword,
      tags.modifier,
    ],
    color: 'var(--sf-hl-keyword)',
  },
  { tag: [tags.deleted, tags.invalid], color: 'var(--sf-hl-keyword)' },
  {
    tag: [tags.string, tags.special(tags.string), tags.regexp, tags.escape],
    color: 'var(--sf-hl-string)',
  },
  {
    tag: [
      tags.number,
      tags.bool,
      tags.null,
      tags.atom,
      tags.self,
      tags.literal,
      tags.attributeName,
      tags.propertyName,
      tags.constant(tags.name),
    ],
    color: 'var(--sf-hl-value)',
  },
  {
    tag: [
      tags.function(tags.variableName),
      tags.function(tags.propertyName),
      tags.className,
      tags.typeName,
      tags.namespace,
      tags.tagName,
      tags.heading,
      tags.labelName,
    ],
    color: 'var(--sf-hl-symbol)',
  },
  {
    tag: [tags.comment, tags.lineComment, tags.blockComment, tags.docComment, tags.meta],
    color: 'var(--sf-hl-comment)',
    fontStyle: 'italic',
  },
  { tag: [tags.inserted], color: 'var(--sf-hl-addition)' },
  {
    tag: [tags.changed, tags.annotation, tags.processingInstruction],
    color: 'var(--sf-hl-warning)',
  },
  { tag: [tags.strong], fontWeight: '600' },
  { tag: [tags.emphasis], fontStyle: 'italic' },
  { tag: [tags.link], color: 'var(--sf-link)', textDecoration: 'underline' },
]);

/** Base CodeMirror 6 visual theme shared by FileViewer source and DiffView surfaces. */
export const subfleetCodeTheme = EditorView.theme({
  '&': {
    color: 'var(--sf-text)',
    backgroundColor: 'var(--sf-code-bg)',
    fontFamily: 'var(--sf-font-mono)',
    fontSize: '13px',
    lineHeight: '1.6',
  },
  '.cm-scroller': {
    fontFamily: 'var(--sf-font-mono)',
    lineHeight: '1.6',
  },
  '.cm-content': {
    caretColor: 'var(--sf-text)',
    padding: '6px 0',
  },
  '.cm-line': {
    padding: '0 12px 0 10px',
  },
  '&.cm-focused': {
    outline: 'none',
  },
  '.cm-cursor, .cm-dropCursor': {
    borderLeftColor: 'var(--sf-text)',
  },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection':
    {
      backgroundColor: 'color-mix(in srgb, var(--sf-accent) 28%, transparent)',
    },
  '.cm-activeLine': {
    backgroundColor: 'color-mix(in srgb, var(--sf-text) 4%, transparent)',
  },
  '.cm-gutters': {
    backgroundColor: 'var(--sf-surface)',
    color: 'var(--sf-text-muted)',
    borderRight: '1px solid var(--sf-border)',
    userSelect: 'none',
  },
  '.cm-activeLineGutter': {
    backgroundColor: 'color-mix(in srgb, var(--sf-text) 7%, var(--sf-surface))',
    color: 'var(--sf-text)',
  },
  '.cm-lineNumbers .cm-gutterElement': {
    padding: '0 10px 0 8px',
    minWidth: '42px',
    textAlign: 'right',
    fontVariantNumeric: 'tabular-nums',
  },
  '.cm-foldPlaceholder': {
    backgroundColor: 'var(--sf-surface-hover)',
    border: '1px solid var(--sf-border)',
    color: 'var(--sf-text-muted)',
    borderRadius: '3px',
    padding: '0 6px',
  },
});

/** Combined theme and syntax highlighting extension for Subfleet code surfaces. */
export const subfleetCodeThemeExtensions: readonly Extension[] = [
  subfleetCodeTheme,
  syntaxHighlighting(subfleetHighlightStyle),
];
