import { StopOutlined } from '@ant-design/icons';
import { Input } from 'antd';
import { IconButton } from '../ui/ViewHeader';
import { GitErrorNotice } from './GitErrorNotice';
import { WritingIcon } from './WritingIcon';

/** Popover title for commit message drafting failures. */
const draftErrorTitle = 'Commit draft failed';

/** Commit text and the index hash of its accepted AI draft, if any. */
export interface CommitDraft {
  /** Editable commit message. */
  text: string;
  /** Index snapshot used by the generator. */
  hash?: string;
}

/** Shows an editable message and makes stale AI drafts an explicit choice. */
export function CommitComposer({
  draft,
  stale,
  busy,
  disabled,
  error,
  onDismissError,
  onEdit,
  generate,
  stop,
  keep,
}: {
  /** Current checkout’s message. */ draft: CommitDraft;
  /** Whether the generated message needs explicit re-review. */ stale: boolean;
  /** Whether a generation is in flight. */ busy: boolean;
  /** Prevents editing while a Git command consumes the existing message. */ disabled: boolean;
  /** Original drafting failure. */ error?: string;
  /** Dismisses the drafting failure notice. */ onDismissError?: () => void;
  /** Applies a manual edit, invalidating any in-flight result. */ onEdit: (text: string) => void;
  /** Generates text for the current index. */ generate: () => void;
  /** Cancels generation. */ stop: () => void;
  /** Acknowledges the draft for the current index. */ keep: () => void;
}) {
  return (
    <div className="sf-commit-composer">
      <div className="sf-commit-editor">
        <Input.TextArea
          aria-label="Commit message"
          placeholder={busy ? 'Generating…' : 'Commit message'}
          value={draft.text}
          rows={2}
          disabled={disabled}
          onChange={(event) => onEdit(event.target.value)}
        />
        <IconButton
          icon={busy ? <StopOutlined /> : <WritingIcon />}
          label={busy ? 'Stop generation' : 'Generate commit message'}
          disabled={disabled}
          onClick={busy ? stop : generate}
        />
      </div>
      {stale && (
        <div role="status" className="sf-git-notice">
          Staged changes updated since this draft was generated. Review or regenerate before
          committing.
          <div className="sf-git-inline">
            <button type="button" disabled={busy} onClick={generate}>
              Regenerate
            </button>
            <button type="button" onClick={keep}>
              Keep draft
            </button>
          </div>
        </div>
      )}
      {error && (
        <GitErrorNotice title={draftErrorTitle} message={error} onDismiss={onDismissError} />
      )}
    </div>
  );
}
