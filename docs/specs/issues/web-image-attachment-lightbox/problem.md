# Problem Statement

**ISS.11 — Open.**

## Key definitions and abbreviations

- **Attachment preview (`Attachments`):** The shared thumbnail strip component (`web/src/components/Attachments.tsx`) used for images in the composer draft, queued messages, chat timeline messages, and failure recovery blocks.
- **In-page preview (lightbox / modal overlay):** Viewing a full-size image on top of the current chat view without leaving the page or opening a separate browser tab.

## Context

Operators can attach images to messages in Web Workbench and see image thumbnails in the composer before sending, in the pending queue, and in the chat timeline. Clicking a thumbnail should let the operator inspect the image without losing context in the active chat.

## Observed Problem

- PRM.01: Clicking an attached image in Web Workbench navigates away to a separate tab or page instead of previewing the image over the current chat, and returning back can leave the operator with an empty composer draft.
  - PRB.01: In the composer draft (as well as in the queue and chat history), clicking an image thumbnail opens the raw `blob:` or API image URL in a new tab/page (`target="_blank"`) rather than an in-page overlay.
  - PRB.02: When an operator attaches an image in the composer, clicks it to inspect it, and then returns back to the chat, the unsent draft content can be lost.

## Affected Audience

Operators attaching or reviewing images in Web Workbench chats.

## Evidence

- Observed in Web Workbench when attaching an image to a chat message and clicking its preview: the image opened in a separate tab/page, and returning back left the composer empty.
- [Attachments.tsx](../../../../web/src/components/Attachments.tsx#L55-L68) wraps every attachment thumbnail in `<a href={src} target="_blank" rel="noreferrer">` instead of opening an in-page preview overlay.
- `Attachments` is shared across [Composer.tsx](../../../../web/src/components/Composer.tsx#L50), [Queue.tsx](../../../../web/src/components/Queue.tsx#L27), [History.tsx](../../../../web/src/components/History.tsx#L157), and [ManagedControls.tsx](../../../../web/src/components/ManagedControls.tsx#L69), so all attached images across the Workbench suffer from the same external-tab navigation behavior.

## Impact

MEDIUM. Inspecting an attached image breaks reading and composing flow, forces tab switching or page navigation, and risks losing unsent composer input.

## Current State

Every attached image thumbnail is a `<a href={src} target="_blank" rel="noreferrer">` link that opens the raw image URL in a new browser tab/page.

## Desired State

Clicking any attached image in Web Workbench (draft, queue, or chat timeline) opens an in-page lightbox/modal preview over the current chat (with keyboard dismiss such as `Escape` and navigation between multiple images in the same group when applicable), keeping the active chat and composer draft intact.

## Problem Boundary

This issue covers image attachment previews rendered by `Attachments` in `web/src/components/Attachments.tsx` and its callers in Web Workbench. File-viewer drawer previews for Markdown-linked files (`RM10`) already open in-page and are outside this defect.

## Open Questions

- Should the in-page image lightbox also include an optional "Open in new tab" or "Download" action in its toolbar for full-resolution inspection outside the modal?
