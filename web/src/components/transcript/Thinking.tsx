import { Lexer, type Token } from 'marked';
import { Fragment, type ReactNode } from 'react';
import type { TranscriptFileLink } from '../../api/types';
import type { FileSource, OpenFile } from '../../state/sourceFiles';
import { renderTextWithFileLinks } from '../fileviewer/linkText';

// Render only inline formatting as React nodes. Disclosure triggers never receive links or HTML.
export function thinking(
  text: string,
  links?: TranscriptFileLink[],
  source?: FileSource,
  onOpenFile?: OpenFile,
) {
  const literal = (value: string) =>
    links && source ? renderTextWithFileLinks(value, links, source, onOpenFile) : value;
  function inline(tokens: Token[] = []): ReactNode {
    return tokens.map((token, index) => {
      // Token order is the only identity in a stateless, streaming text fragment.
      const key = `${token.type}:${index}`;
      switch (token.type) {
        case 'strong':
          return <strong key={key}>{inline(token.tokens)}</strong>;
        case 'em':
          return <em key={key}>{inline(token.tokens)}</em>;
        case 'codespan':
          return <code key={key}>{literal(token.text)}</code>;
        case 'link':
        case 'image':
          return <Fragment key={key}>{inline(token.tokens)}</Fragment>;
        case 'br':
          return '\n';
        default:
          return <Fragment key={key}>{literal('text' in token ? token.text : token.raw)}</Fragment>;
      }
    });
  }
  return inline(Lexer.lexInline(text));
}
