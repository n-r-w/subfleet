# RM73 Proposal: Web Workbench File Management and Upload

## Problem

Web Workbench's `Files` panel supports browsing (`RM14`) and editing already-open text files (`RM64`), but does not allow creating new files or folders, renaming entries, deleting files or folders, or inserting/uploading files from the desktop without leaving the browser.

## Planned Scope

- **Backend-executed operations via Operator API:**
  - Create new file and create new folder.
  - Rename file or folder.
  - Delete file or folder (permanent deletion with explicit confirmation, including clear confirmation for non-empty directories).
  - Upload files and folders via HTML5 Drag & Drop (`DataTransfer.files` and `webkitGetAsEntry()`), a standard file/folder picker (`<input type="file">`), and optional native clipboard paste (`Ctrl+V` / `Cmd+V` via `ClipboardEvent.clipboardData.files`).
- **Browser modes:** Available in both `Project` and `File system` modes of the `Files` panel.
- **Upload name conflicts:** Show a conflict dialog allowing overwrite, skip, or saving a copy under a new name.
- **Plain-HTTP compatibility:** Must work over plain HTTP (non-secure contexts such as LAN or Tailscale access) without relying on Secure-Context-only APIs (`File System Access API` or async `navigator.clipboard.read()`).
- **Binary uploads:** Support arbitrary binary files through streaming multipart or binary upload endpoints rather than reusing text-editor JSON save paths.

## Out of Initial Scope

- Moving files or folders by dragging rows inside the `Files` tree.

## Coordination Notes

- Shares `hostfile` and `filebrowser` paths with `RM72`; align host path-policy handling if both items are worked on near each other.

## Open Questions

- Detailed requirements, Operator API contracts, upload size limits, UX flows (inline vs. modal creation/rename, drop-target highlighting, multi-file conflict batch actions), and interaction with open or dirty `FileViewer` buffers remain to be designed when work on `RM73` begins.
