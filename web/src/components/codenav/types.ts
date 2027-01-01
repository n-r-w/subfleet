import type { Text } from '@codemirror/state';
import type { components } from '../../api/schema.gen';
import type { WorkspaceTarget } from '../../api/types';

/** A verified target with its opening token and logical document range. */
export type CodeLocation = components['schemas']['WebCodeNavigationLocation'];

/** Editor offsets use the same zero-based UTF-16 coordinates as the API. */
export type CodePosition = Pick<CodeLocation, 'line' | 'character' | 'end_line' | 'end_character'>;

/** A mounted touch surface exposes an action only for a tapped identifier. */
export interface TouchReferences {
  /** Search the current revision for the tapped identifier. */
  open?: () => void;
}

/** The viewer owns its revision and any transition away from the editor. */
export interface CodeNavigation {
  /** Viewer grant or working-tree selector. */
  source:
    | {
        /** Grant selecting the inspected source file. */
        token: string;
      }
    | {
        /** Owning checkout selector. */
        target: WorkspaceTarget;
        /** Last verified Git root. */
        root: string;
        /** Path relative to that root. */
        path: string;
      };
  /** File path for local language detection. */
  path: string;
  /** Exact disk hash or current logical draft. */
  revision: { expected_hash: string } | { content: Text };
  /** Publish the optional file toolbar action for a touch surface. */
  onTouchReferences?: (action?: TouchReferences) => void;
  /** Let the inspection host reveal, confirm or record a return location. */
  onJump: (destination: CodeLocation, origin: CodePosition) => void;
}
