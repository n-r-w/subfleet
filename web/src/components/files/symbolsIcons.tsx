import { BracketsYellow, CodeBlue, Gear, Patch } from '@react-symbols/icons/files';
import {
  DefaultFolderOpenedIcon,
  type ExtensionType,
  getIconForFile,
  getIconForFolder,
} from '@react-symbols/icons/utils';
import type { ReactElement } from 'react';

/** Additional filename-to-icon mappings not covered by the default Symbols table. */
const extraFileNames: ExtensionType = {
  makefile: Gear,
  gnumakefile: Gear,
};

/** Additional extension-to-icon mappings for formats common in Subfleet repositories. */
const extraFileExtensions: ExtensionType = {
  cfg: Gear,
  conf: Gear,
  ini: Gear,
  jsonc: BracketsYellow,
  tsp: CodeBlue,
  diff: Patch,
};

/** Rendering inputs for a loaded Symbols file or folder icon. */
export interface SymbolIconArgs {
  /** Entry kind distinguishing files from directories. */
  kind: 'file' | 'dir';
  /** Basename of the file or directory used to choose a semantic glyph. */
  name: string;
  /** Whether a directory is currently expanded. */
  open?: boolean;
  /** Square icon size in pixels. */
  size: number;
  /** Optional CSS classes attached to the root SVG element. */
  className?: string;
}

/** Renders the matching Symbols SVG for a file or closed/open directory. */
export function renderSymbolIcon({
  kind,
  name,
  open,
  size,
  className,
}: SymbolIconArgs): ReactElement {
  const shared = {
    width: size,
    height: size,
    className,
    'aria-hidden': true as const,
  };
  if (kind === 'dir') {
    if (open) return <DefaultFolderOpenedIcon {...shared} />;
    return getIconForFolder({ folderName: name.toLowerCase(), ...shared });
  }
  return getIconForFile({
    fileName: name,
    autoAssign: true,
    editFileNameData: extraFileNames,
    editFileExtensionData: extraFileExtensions,
    ...shared,
  });
}
