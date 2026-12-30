import { CodeOutlined, ExpandOutlined } from '@ant-design/icons';
import { Modal } from 'antd';
import { useContext, useEffect, useState } from 'react';
import { ChunkReloadButton } from '../components/ui/ChunkErrorBoundary';
import { CopyButton } from '../components/ui/CopyButton';
import { IconButton } from '../components/ui/ViewHeader';
import { ThemeModeContext } from '../state/theme';
import { DiagramViewport } from './DiagramViewport';
import { diagramLabels, type MarkdownEmbed } from './embeds';
import { renderDiagram, renderMath } from './engines';
import { RendererImportError } from './engines/importRenderer';
import './markdownEmbeds.css';

// Labels for Markdown code block and diagram utilities.
const copyCode = 'Copy code';
const copySource = 'Copy diagram source';
const expand = 'Expand diagram';
const showSource = 'Show diagram source';
const hideSource = 'Hide diagram source';
const imageFailure = 'Rendered diagram could not be displayed.';

// Shows the diagnostic as text and offers reload only when a renderer import failed.
function RenderError({ error }: { error: unknown }) {
  return (
    <span className="sf-md-render-error">
      {error instanceof Error ? error.message : String(error)}
      {error instanceof RendererImportError && (
        <>
          {' '}
          <ChunkReloadButton />
        </>
      )}
    </span>
  );
}

// Shows the launched renderer's output or its original diagnostic.
type RenderResult =
  | {
      /** SVG image URL or trusted KaTeX HTML, depending on the caller. */
      output: string;
    }
  | {
      /** Original rejection, which distinguishes import failures from source diagnostics. */
      error: unknown;
    };

// Shows a bounded image and uses the existing modal affordance for full-size inspection.
function Diagram({ source, language }: Extract<MarkdownEmbed, { language: string }>) {
  const dark = useContext(ThemeModeContext) === 'dark';
  const [result, setResult] = useState<RenderResult & { dark: boolean }>();
  const [expanded, setExpanded] = useState(false);
  const [sourceShown, setSourceShown] = useState(false);
  useEffect(() => {
    let current = true;
    void renderDiagram(language, source, dark)
      // An SVG in an image cannot execute scripts or expose active links to the workbench.
      .then((svg) => {
        if (current) setResult({ dark, output: `data:image/svg+xml,${encodeURIComponent(svg)}` });
      })
      .catch((error: unknown) => {
        if (current) setResult({ dark, error });
      });
    return () => {
      current = false;
    };
  }, [source, language, dark]);

  const title = `${diagramLabels.get(language) ?? language} diagram`;
  // Keep the last image mounted while only the theme changes so the stream does not reflow.
  const url = result && 'output' in result ? result.output : undefined;
  const failure = result?.dark === dark && 'error' in result ? result : undefined;
  function closeDiagram() {
    setExpanded(false);
  }
  function showImageFailure() {
    setResult((previous) =>
      previous && 'output' in previous && previous.output === url
        ? { dark: previous.dark, error: imageFailure }
        : previous,
    );
    closeDiagram();
  }
  return (
    <div className="sf-md-diagram">
      <div className="sf-md-diagram-tools">
        <CopyButton text={source} actionLabel={copySource} payload />
        {url && (
          <>
            <IconButton
              icon={<CodeOutlined />}
              label={sourceShown ? hideSource : showSource}
              aria-expanded={sourceShown}
              onClick={() => setSourceShown((shown) => !shown)}
            />
            <IconButton
              icon={<ExpandOutlined />}
              label={expand}
              onClick={() => setExpanded(true)}
            />
          </>
        )}
      </div>
      {url && !sourceShown ? (
        <img
          className="sf-md-diagram-image"
          src={url}
          alt={title}
          decoding="async"
          onError={showImageFailure}
        />
      ) : (
        <>
          {failure && (
            <div>
              <RenderError error={failure.error} />
            </div>
          )}
          <pre>
            <code>{source}</code>
          </pre>
        </>
      )}
      {expanded && url && (
        <Modal
          open
          centered
          title={title}
          width="min(96vw, 100rem)"
          className="sf-md-diagram-modal"
          footer={null}
          onCancel={closeDiagram}
        >
          <DiagramViewport url={url} title={title} onError={showImageFailure}>
            <CopyButton text={source} actionLabel={copySource} payload />
          </DiagramViewport>
        </Modal>
      )}
    </div>
  );
}

// Renders trusted KaTeX HTML separately from Markdown, which always crosses DOMPurify.
function MathView({ source, display }: Extract<MarkdownEmbed, { display: boolean }>) {
  const [result, setResult] = useState<RenderResult>();
  useEffect(() => {
    let current = true;
    void renderMath(source, display).then(
      (output) => {
        if (current) setResult({ output });
      },
      (error: unknown) => {
        if (current) setResult({ error });
      },
    );
    return () => {
      current = false;
    };
  }, [source, display]);

  const className = display ? 'sf-md-math-block' : undefined;
  if (result && 'output' in result) {
    // biome-ignore lint/security/noDangerouslySetInnerHtml: renderMath returns trusted KaTeX HTML with trust disabled.
    return <span className={className} dangerouslySetInnerHTML={{ __html: result.output }} />;
  }
  return (
    <span className={className}>
      <code>{source}</code>
      {result && (
        <>
          {' '}
          <RenderError error={result.error} />
        </>
      )}
    </span>
  );
}

// Renders a Markdown code block with a sticky header bar and stationary copy control.
function CodeBlock({ code, fenceLang }: Extract<MarkdownEmbed, { code: string }>) {
  const copyLabel = fenceLang ? `Copy ${fenceLang} code` : copyCode;
  return (
    <div className="sf-md-code">
      <div className="sf-md-code-head">
        {fenceLang && <span className="sf-md-code-lang">{fenceLang}</span>}
        <CopyButton text={code} actionLabel={copyLabel} payload />
      </div>
      <pre>
        <code className={fenceLang ? `language-${fenceLang}` : undefined}>{code}</code>
      </pre>
    </div>
  );
}

// Dispatches a validated Markdown slot to its renderer.
export function EmbedView({ embed }: { embed: MarkdownEmbed }) {
  if ('code' in embed) return <CodeBlock {...embed} />;
  return 'language' in embed ? <Diagram {...embed} /> : <MathView {...embed} />;
}
