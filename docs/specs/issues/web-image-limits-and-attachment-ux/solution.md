# Technical Solution: Remove artificial image attachment limits (ISS.41)

## Problem Statement

[Problem statement](problem.md) · [Terms](terms.md) · [Requirements](prd.md)

Subfleet currently conflates "images are supported" with positive numeric ceilings and enforces fixed host limits (`4` images, `5 MiB` per image, `12 MiB` combined, `24` megapixels, PNG/JPEG only), `16 MiB` outbound driver framing checks, and a `2000 px` Pi steering dimension cap across managed chats. Removing these artificial limits requires decoupling image support from optional tool-reported constraints across domain, drivers, HTTP upload/serving, SQLite storage and persisted controls migration, TypeSpec contracts, and Web Workbench, while surfacing Pi's tool-generated image omissions and handling its actual steering normalization output.

## Proposed Solution

1. **Decouple support from constraints in `domain/chat`:** Replace `Capabilities.ImageCounts` (`map[string]int`) and `Capabilities.ImageBytes` (`int32`) with `Capabilities.Images` (`map[string]ImageLimits`), where `ImageLimits` carries `Supported bool` plus optional tool-reported `MaxPerMessage mo.Option[int32]` and `MaxPerRequest mo.Option[int32]`. Remove all six host limit constants (`MaxImages`, `MaxImageBytes`, `MaxTotalBytes`, `MaxPixels`, `PNG`, `JPEG`) from `domain/chat`.
2. **Pass through only genuine tool constraints in drivers:**
   - **Pi:** Map `input` containing `"image"` to `ImageLimits{Supported: true}` with unclamped optional `MaxPerMessage` and `MaxPerRequest` from `model.inputLimits.images`. Remove `framing.MaxFrameBytes` and `model.Limits.RequestBytes` RPC pre-marshal rejections (provider HTTP request size is a different payload from the local RPC command), remove `maxSteerDimension = 2000`, correlate Pi's ordered image normalization evidence via reverse traversal in `managed_steer.go`, and report Pi's explicit `[Image omitted: ...]` user-echo omissions via existing attempt diagnostics (ordinary/skill prompts) or an ordered `uncertain` action outcome (steering).
   - **Codex:** Map `inputModalities` containing `"image"` to `ImageLimits{Supported: true}` with no artificial count or byte cap. Remove `CheckRequest` and `checkFrame` outbound `16 MiB` rejections while keeping `earlyNotifications` inbound backlog bounding decoupled.
   - **ACP (generic and Antigravity):** Map `promptCapabilities.image` to `ImageLimits{Supported: true}` for active and selectable models with no artificial count or byte cap. Remove `submitManaged`'s `16 MiB` pre-marshal check.
3. **Remove artificial upload caps, adopt reliable MIME detection, and migrate persisted state:**
   - Remove body size, file size, count, pixel, and PNG/JPEG-only caps from `internal/controller/web/upload.go`, and drop full `image.Decode`.
   - Separate MIME recognition from admission policy in `internal/controller/web`: use `github.com/gabriel-vasile/mimetype` (`v1.4.17`, confirmed) paired with stdlib `encoding/xml` root-element verification for SVG candidates and text/markup fallbacks, trusting the canonical detected image MIME when bytes are a recognized image format, plus header-only `image.DecodeConfig` for Go-decodable raster formats (`PNG`, `JPEG`, `GIF`).
   - Add forward SQLite migration `033_managed_image_limits.sql` to (a) add `media_type TEXT NOT NULL DEFAULT ''` to `managed_image_blobs`, and (b) convert persisted `managed_chats.controls` JSON from `ImageCounts`/`ImageBytes` into `Capabilities.Images` (`{"Supported":true}` for positive entries, preserving unnamed `""` keys and zero/absent entries as unsupported) while clearing obsolete `EncodedOverflow` / `EncodedOverflowModel` without altering `Paused`, `EditOwner`, or settings.
   - Pin one consumer-owned retrieval contract: `viewrow.ReadImage` returns `chat.ImageBlob{Data, MediaType}`, `execution.ManagedRepository.ReadImage` remains `([]byte, error)` (discarding `MediaType`), and `workbench.Inspection.ReadImage` / `web.WorkbenchUsecase.MessageImage` return `(chat.ImageBlob, error)`. Legacy empty `MediaType` fallback (2-format PNG/JPEG sniff via `http.DetectContentType`) lives once in `internal/controller/web/images.go`.
   - Serve `GetMessageImage` via the generated strict handler (`GetMessageImage200AsteriskResponse`) returning the stored `Content-Type`, `Content-Length`, `X-Content-Type-Options: nosniff`, and sandboxed `Content-Security-Policy`.
4. **Update TypeSpec and Web Workbench:** Change `WebImageLimits` to optional `{ max_per_message?: int32; max_per_request?: int32; }` (object presence = supported), widen `WebImage.size` to `int64`, update `getMessageImage` response contract, switch file pickers to `accept="image/*"`, preview any browser-supported image format, keep unpreviewable `image/*` tiles non-blocking, drive lightbox slides solely from `onReady` URLs (never reconstructing failed saved slides), expose direct download on unavailable stored tiles, omit open-in-new-tab for local `blob:` SVG previews, and validate only availability, published count limits, non-empty size, and known non-image types in `useImages.problem`.

### Folder structure

No new packages or folders are introduced. Changes stay strictly within existing package boundaries:

- `internal/domain/chat/` (existing): updated `Image`, `ImageBlob`, `ImageLimits`, `Capabilities`, `State.ImageBudget`, `ResolveImages`.
- `internal/repository/sqlite/migrations/` (existing): new forward migration `033_managed_image_limits.sql`.
- `internal/repository/execution/` and `internal/repository/inspection/` (existing): store `media_type` in `managed_image_blobs`; return `chat.ImageBlob` from `viewrow.ReadImage` and `inspection.Service.ReadImage` while keeping `execution.Service.ReadImage` bytes-only.
- `internal/usecase/execution/` and `internal/usecase/workbench/` (existing): `workbench.Service.MessageImage` and `workbench.Inspection.ReadImage` return `chat.ImageBlob`; execution interfaces remain unchanged for `ReadImage`.
- `internal/infra/driver/{pi,codex,acp}/` (existing): driver capability reporting, outbound check cleanup, Pi omission diagnostics, and Pi steering delivery correlation.
- `api/operator/` (existing): TypeSpec updates in `main.tsp` and regenerated OpenAPI/Go/TypeScript artifacts.
- `internal/controller/web/` (existing): upload parsing/detection (`upload.go`), image projection/serving (`images.go`), controls projection (`controls.go`), consumer interface (`interfaces.go`).
- `web/src/components/composer/` (existing): `Attachments.tsx`, `Composer.tsx`, `Queue.tsx` validation, picker `accept`, preview, viewer, and download behavior.

### Data Models

#### Domain (`internal/domain/chat/images.go`, `controls.go`)

- `Image`:
  - `ID string`: immutable attachment part identifier.
  - `MediaType string`: validated `image/*` MIME type.
  - `Size int64`: raw encoded file byte length (widened from `int32`; JSON-compatible with existing manifests).
  - `Width, Height int32`: optional pixel dimensions (`0` when not locally decoded).
- `ImageBlob`:
  - `Data []byte`: original stored image bytes.
  - `MediaType string`: persisted MIME type (may be empty for pre-migration rows).
- `ImageLimits`:
  - `Supported bool`: whether the model/operation accepts image attachments.
  - `MaxPerMessage mo.Option[int32]`: optional tool-reported per-message count ceiling (`> 0` when set).
  - `MaxPerRequest mo.Option[int32]`: optional tool-reported per-request count ceiling (`> 0` when set).
  - Methods:
    - `Check(count int) error`: returns `nil` when `count <= 0`; rejects when `!Supported`; rejects when `MaxPerMessage` is set and `count > int(max)`; rejects when `MaxPerRequest` is set and `count > int(max)`.
    - `CheckGroup(group []Message) error`: sums `len(m.Images)` across group members without copying metadata slices and delegates to `Check(total)` (accurate because all current drivers combine a claimed group into one native user message within one backend request).
    - `Intersect(other ImageLimits) ImageLimits`: returns unsupported if either side is unsupported; otherwise returns `Supported: true` with the narrower of each present optional ceiling.
- `Capabilities`:
  - Replace `ImageCounts map[string]int` and `ImageBytes int32` with `Images map[string]ImageLimits`.
  - Keep `SteerImages bool` (gated by both `Steer` and `Images[effective.Model].Supported`).
  - `Capabilities.ImageBudget(choice Selection, steer bool) ImageLimits`: returns `c.Images[choice.Model]` if `Supported && (!steer || (c.Steer && c.SteerImages))`, else zero `ImageLimits{}`.
  - `State.ImageBudget(steer bool) ImageLimits`: returns `ImageLimits{Supported: true}` (provisional unbounded) when `!steer && s.Status == Starting && caps.Revision == 0`; otherwise delegates to `caps.ImageBudget` using `Desired.OrElse(Effective)` for ordinary input and `Effective` for steering. Existing lifecycle eligibility (`CanSend`, `CanQueue`, `CanSteer`) is unchanged.

#### Storage (`internal/repository/sqlite/migrations/033_managed_image_limits.sql`)

```sql
-- +goose Up
ALTER TABLE managed_image_blobs ADD COLUMN media_type TEXT NOT NULL DEFAULT '';

UPDATE managed_chats
SET controls = json_set(
    json_remove(controls, '$.Capabilities.ImageCounts', '$.Capabilities.ImageBytes'),
    '$.Capabilities.Images',
    CASE
        WHEN json_type(controls, '$.Capabilities.ImageCounts') = 'object' THEN json(
            coalesce(
                (
                    SELECT json_group_object(je.key, json('{"Supported":true}'))
                    FROM json_each(controls, '$.Capabilities.ImageCounts') AS je
                    WHERE je.value > 0
                ),
                '{}'
            )
        )
        ELSE json('null')
    END,
    '$.EncodedOverflow', '',
    '$.EncodedOverflowModel', ''
)
WHERE json_valid(controls)
  AND (
    json_type(controls, '$.Capabilities.ImageCounts') IS NOT NULL
    OR json_type(controls, '$.Capabilities.ImageBytes') IS NOT NULL
    OR coalesce(json_extract(controls, '$.EncodedOverflow'), '') != ''
  );
```

- Positive legacy `ImageCounts` entries (including the unnamed `""` key) become `{"Supported":true}` with unknown ceilings (`MaxPerMessage`/`MaxPerRequest` absent -> `mo.None`), because old clamped counts (such as `4`) cannot reliably distinguish unlimited from a tool ceiling. Zero/absent entries stay unsupported.
- `EncodedOverflow` and `EncodedOverflowModel` are cleared because pre-upgrade encoded rejections could stem from removed host/framing caps. `Paused`, `EditOwner`, `Desired`, `Effective`, `Revision`, `QueueRevision`, `SettingsRevision`, pending memberships, receipts, and diagnostics remain untouched; held queues never auto-resume.
- `storeImages` writes `(owner, part_id, content, media_type)` using `input.MediaType`.
- `viewrow.ReadImage` selects `content, media_type` and returns `chat.ImageBlob{Data, MediaType}` without importing any HTTP or upload-detection package.

### Programming Interfaces

- `internal/usecase/execution.DriverEventKind`: add ordered action-scoped barrier event `SteeringUncertain` (symmetric to `SteeringDelivered`, carrying `epoch`, `attemptID`, `ItemID = operation`, `Cause`) so a driver can resolve a partially consumed steer (such as Pi omitting an image during delivery) as `chat.Uncertain` with the original diagnostic in stream order before settlement or Stop drain without retiring the handle, rejecting the active turn, or falsely claiming full delivery or safe non-delivery.
- `internal/repository/execution/viewrow.ReadImage(ctx, db, owner, part) (chat.ImageBlob, error)`: single owner-scoped query returning content and recorded media type.
- `internal/usecase/execution.ManagedRepository.ReadImage(ctx, owner, part) ([]byte, error)`: unchanged signature (`internal/repository/execution.Service.ReadImage` delegates to `viewrow.ReadImage` and returns `blob.Data`, since `chat_handle.go` already pairs bytes with `chat.Image.MediaType` from the message manifest).
- `internal/usecase/workbench.Inspection.ReadImage(ctx, owner, part) (chat.ImageBlob, error)`: updated consumer interface implemented by `internal/repository/inspection.Service.ReadImage`.
- `internal/controller/web.WorkbenchUsecase.MessageImage(ctx, owner, part) (chat.ImageBlob, error)`: updated consumer interface implemented by `internal/usecase/workbench.Service.MessageImage`.
- Regenerate mocks via `go generate` for updated interfaces.

### Contracts

#### TypeSpec (`api/operator/main.tsp`)

- `WebImage`:
  ```tsp
  model WebImage {
    id: string;
    media_type: string;
    size: int64;
    width: int32;
    height: int32;
  }
  ```
- `WebImageLimits`:
  ```tsp
  /** Present when images are supported for this operation. Omitted fields mean the tool publishes no such limit. */
  model WebImageLimits {
    max_per_message?: int32;
    max_per_request?: int32;
  }
  ```
  - `WebControls.images` and `WebControls.steer_images` remain optional (`WebImageLimits`); absent means unsupported, present (`{}` or populated) means supported.
  - `WebModelChoice.images` derives from `caps.Images[m.Name].Supported`.
- `WebUpload<T>` doc comment updated from "PNG or JPEG" to "image".
- `getMessageImage`:
  ```tsp
  @get
  @route("/api/v1/web/tasks/{id}/images/{part}")
  @operationId("GetMessageImage")
  @tag("web")
  op getMessageImage(@path id: string, @path part: string):
    {
      @statusCode status: 200;
      @header contentType: string;
      @header("X-Content-Type-Options") contentTypeOptions: string;
      @header("Content-Security-Policy") contentSecurityPolicy: string;
      @body image: bytes;
    }
    | { @statusCode status: 404; @body detail: WebCommandError; }
    | { @statusCode status: 500; @body detail: WebCommandError; };
  ```
  - Uses the existing strict `webapi` route (`GetMessageImage200AsteriskResponse` with `Body io.Reader`, `ContentType string`, `ContentLength int64`, and both security headers). No streaming route or second serving handler is added.

### Behavior and Configuration

#### 1. HTTP Upload, MIME Detection, and Image Serving (`internal/controller/web/upload.go`, `images.go`)

- `validateMultipart`:
  - Continues validating `Content-Type: multipart/form-data` with a non-empty `boundary` across `POST /messages`, `POST /queue`, and `PATCH /queue/{item}`.
  - Removes `maxUpload`, `r.ContentLength > maxUpload`, and `http.MaxBytesReader` on multipart bodies so Subfleet imposes no artificial upload byte cap.
  - Retains `maxMetadata = 1 << 20` on the JSON `metadata` part only.
- `readImages` and `editImages`:
  - Remove `chat.MaxImages`, `chat.MaxTotalBytes`, and `chat.MaxImageBytes` checks.
  - Retain strict multipart structure checks (`metadata` first, only `images` parts afterward, bare `io.EOF` termination, non-nil `image_ids` alignment on edit).
- `decodeImage`:
  - Reads the complete image part via `io.ReadAll(p)` and rejects `len(data) == 0` (`"empty image"`).
  - Separates **content recognition** from **admission policy**:
    1. **Recognition:** Call `mimetype.Detect(data)` (`github.com/gabriel-vasile/mimetype`) and parse its base media type (`mime.ParseMediaType`) to strip parameters such as `; charset=utf-8`. Normalize `image/apng` (which `mimetype` returns as a subtype of PNG) to canonical `image/png` so animated PNGs remain compatible with existing PNG handling, PNG header inspection, and backends. Whenever the base detected type is `image/svg+xml`, `text/xml`, `application/xml`, `text/plain`, or `text/html`, run a bounded stdlib `encoding/xml.NewDecoder` check on the first `xml.StartElement`: if its local name is `"svg"` (with empty or `"http://www.w3.org/2000/svg"` namespace), classify as `image/svg+xml`; otherwise classify as non-image (`text/xml` / `text/plain`) so non-SVG XML containing nested `<svg/>` or `<svg` comments is never admitted as SVG or allowed to fall through as opaque binary.
    2. **Admission policy:**
       - Parse optional part `Content-Type` header (`claimed`) when present, rejecting syntactically malformed headers.
       - If recognized base MIME is `image/*`: accept with canonical `media = detected` (bytes establish the true image format without maintaining an alias table or rejecting valid images carrying an unusual browser image label).
       - If recognized base MIME is `application/octet-stream`: accept with `media = claimed` (normalizing `image/jpg` -> `image/jpeg`) only when `claimed` is a valid `image/*` type that is NOT in the strictly recognized magic-byte format set (preventing random bytes spoofed as `image/png`, `image/jpeg`, `image/svg+xml`, etc., while allowing exotic binary image formats to pass best-effort). Otherwise reject (`"expected an image"`).
       - If recognized base MIME is any non-image type (for example `application/pdf`, `text/plain`, `text/xml`, `text/html`, `application/zip`, `video/*`, `audio/*`): reject (`"expected an image"`).
    3. **Local header inspection:** Register stdlib `_ "image/gif"`, `_ "image/jpeg"`, `_ "image/png"`. For `image/png` (including APNG normalized to `image/png`), `image/jpeg`, and `image/gif`, run header-only `image.DecodeConfig(bytes.NewReader(data))` (O(1) memory) to validate header structure and positive dimensions (`Width`, `Height`) with no pixel cap. Drop full `image.Decode`. For other image formats, record `Width: 0, Height: 0`.
  - Assign UUID and record `Size: int64(len(data))`, `MediaType`, unmodified `Data`.
- `GetMessageImage`:
  - Loads `chat.ImageBlob` from `workbench.MessageImage`.
  - If `blob.MediaType == ""` (legacy pre-migration PNG/JPEG row), resolves once via `http.DetectContentType(blob.Data)` (`image/png` vs `image/jpeg`).
  - Returns `webapi.GetMessageImage200AsteriskResponse` with `ContentType: mediaType`, `ContentLength: int64(len(blob.Data))`, `Headers.XContentTypeOptions: "nosniff"`, and `Headers.ContentSecurityPolicy`: `svgCSP` when `mediaType == "image/svg+xml"`, `sandboxCSP` otherwise (reusing the constants in `files.go`).

#### 2. Driver Updates

- **Pi (`internal/infra/driver/pi/`):**
  - `nativeModel.imageLimits()`: if `input` lacks `"image"`, return `chat.ImageLimits{}`; otherwise return `Supported: true` with `MaxPerMessage` and `MaxPerRequest` populated via `mo.Some` only when `> 0`.
  - `nativeRegistry.capabilities()`: drop `reservedBytes` / `maxImageBytes` and `chat.MaxImages`. Merge active `state.Model` and matching catalog entry via `ImageLimits.Intersect`.
  - `rpcCall.attach`: validate `len(images)` once against `model.imageLimits().Intersect(caps.ImageBudget(caps.Effective.OrEmpty(), call.command.Type == commandSteer))` (no intermediate `[]chat.Image` copy). Remove `framing.MaxFrameBytes` and `model.Limits.RequestBytes` pre-marshal size checks (Pi's `maxRequestBytes` applies to the provider HTTP request after Pi's own resizing and context assembly, not to the local RPC JSONL command). Remove unused `framing.MaxFrameBytes` and `nativeModel.Limits.RequestBytes`.
  - **Pi omission observation (`managed_stream.go`, `managed_prompt.go`, `managed_steer.go`) and action-scoped negative barrier (`usecase/execution/chat_events.go`):**
    - Keep one Pi-local parser for Pi's user-echo normalization/omission lines appended after `<expectedBody>\n\n` (`[Image omitted: ...]`, `[Image converted from <from> to <to>.]`, `[Image: original <W>x<H>, displayed at <w>x<h>. Multiply coordinates by <scale> to map to original image.]`).
    - For **ordinary `SubmitManaged`** when `len(images) > 0`: retain any verified `/skill:...` invocation from `preflight` alongside expected prompt text and sent image count on `managedTurn` (cleared after inspecting the first `role == "user"` `message_start` of that attempt). When that correlated user `message_start` arrives with fewer image blocks than sent, split the message text into body + trailing Pi notice lines after `\n\n` (matching the body via plain equality or existing `matchesExpansion` for a verified skill) and verify one or more `[Image omitted: ...]` lines exist (never triggering when all sent image blocks are intact). Emit those exact Pi omission lines as an attempt-scoped `execution.Progress{Kind: execution.Diagnostic}` via the existing `observeManaged` path. Keep the turn running normally; never convert an already-started turn into a retry.
    - For **`managed_steer.go`**:
      - Remove `maxSteerDimension = 2000` and its preflight refusal in `prepareSteer`.
      - Store only the original source dimensions (`[]imageDimensions{Width, Height}`) alongside `call.command.Images` (`[]framing.Image` already carries wire MIME and bytes).
      - Update `matchesSteer` on `EventMessageStart` (`role == "user"`):
        1. **Explicit omission:** If the user message has fewer image blocks than sent AND its trailing lines after `d.text + "\n\n"` contain Pi `[Image omitted: ...]` notice(s), transition `m.delivery.phase` to `queueOmitted` carrying Pi's exact omission notice(s). In `resolve`, emit the ordered barrier event `uc.SteeringUncertain` (with `epoch`, `attemptID`, `ItemID = m.operation`, `Cause = omissionErr`) on the reader **before** releasing `m.done <- nil` so `usecase/execution` resolves the matching action as `chat.Uncertain` with Pi's exact diagnostic in wire order (including before immediate settlement or during Stop drain) without calling `ClearQueue`, retiring the handle, or failing the active turn.
        2. **Exact unmodified delivery:** `gotText == d.text`, `len(gotImages) == len(sent)`, and every slot matches exact `MIME` and `Data`.
        3. **Deterministic ordered Pi normalization delivery via reverse traversal (only when `len(sent) > 0` and `len(gotImages) == len(sent)`):** `gotText` starts with `d.text + "\n\n"`. Split the suffix lines into `hints` and walk `i = len(sent)-1` down to `0`, consuming `hints` from the end:
           - Exact unmodified slot (`got.MIME == want.MIME && bytes.Equal(got.Data, want.Data)`): consumes `0` hints.
           - Changed native-MIME slot (`want.MIME` in `{"image/png", "image/jpeg", "image/gif", "image/webp"}`): requires consuming **1** trailing resize hint (`[Image: original <W>x<H>, displayed at <w>x<h>. Multiply coordinates by <scale> to map to original image.]`), `got.MIME` in `{"image/png", "image/jpeg"}`, `image.DecodeConfig(bytes.NewReader(got.Data))` matching `<w>x<h>`, and `<W>x<H>` matching known source dimensions (or swapped for EXIF orientation) when recorded `> 0`.
           - Changed non-native-MIME slot: if the current trailing hint is a matching resize hint (same delivered format/dimensions/optional source dimensions checks), consume it; then require consuming **1** trailing conversion hint (`[Image converted from <from> to <to>.]` with `<from> == want.MIME` and `<to> == got.MIME` in `{"image/png", "image/jpeg"}`).
           - Succeed only when all hints are consumed (`remaining == 0`) with zero leftovers.
        4. Any other mismatch remains `queueAmbiguous` -> `errSteeringAmbiguous`.
- **Codex (`internal/infra/driver/codex/`):**
  - `session/controls.go`: `models` returns `map[string]chat.ImageLimits`; populate `chat.ImageLimits{Supported: true}` when `inputModalities` contains `"image"`. Drop `reservedBytes`, `maxImageBytes`, and `ImageBytes`.
  - `session/app_server_session.go`, `submission/managed_turn.go`, `submission/managed_steer.go`, `submission/images.go`: remove `CheckRequest` and `checkFrame` outbound `16 MiB` rejections. Keep `earlyNotifications` inbound backlog cap in `submission/turn_submission.go` as a local constant (`maxEarlyNotificationBytes`) independent of outbound attachments, and remove unused `framing.MaxRPCFrame`.
- **ACP (`internal/infra/driver/acp/`):**
  - `controls.go`: when `p.caps.Images` is true, set `caps.Images[name] = chat.ImageLimits{Supported: true}` for `actual.Model` and each selectable model. Drop `chat.MaxImages` and `chat.MaxTotalBytes`.
  - `submission/managed.go`: remove the pre-marshal `len(data) >= framing.MaxRPCFrame` check in `submitManaged` and remove unused `framing.MaxRPCFrame`.

#### 3. Web Workbench Frontend (`web/src/components/composer/`)

- `Composer.tsx` & `Queue.tsx`:
  - Replace `accept={limits.media_types.join(',')}` with `accept="image/*"` whenever `limits` / `controls.images` is present.
  - Preserve existing availability and operation selection rules (`Composer` continues validating the actual operation's budget: `steer_images` for immediate Steer, `images` for Send/Queue; `Queue` edit continues skipping upload validation when `!hasUploads` so retain-only reductions remain allowed).
- `Attachments.tsx`:
  - Remove `formatNames`, `matchesType`, `Dimensions`, `sizes` state, and `measured` callback.
  - Share `localFileProblem` between preview and submission validation. It rejects zero-byte files and files with a non-empty normalized MIME type other than `application/octet-stream` or `image/*`.
  - In `Preview`:
    - Create an object URL for valid local files and render `<img>` when a preview URL is available and decoding has not failed.
    - Register readiness directly with the parent via `onReady(image.id, src)` inside `<img>` `onLoad`, and unregister via `onReady(image.id, undefined)` inside `onError` and URL/unmount cleanup (no duplicate child `loaded` state). Lightbox membership is driven strictly by successful image decode.
    - A stored image whose preview fails shows a neutral image icon, a format label derived from its media type when available, and a direct download link. A valid local file whose preview fails shows a neutral image icon and the filename; an invalid local file shows a warning icon and the filename. A remove control is available only when the attachments are editable.
    - The attachment strip wraps into multiple rows and scrolls when it reaches its bounded height.
  - In `Attachments` lightbox (`viewable`):
    - Derive `viewable` **solely** from `urls[image.id]` reported by `Preview`'s `onReady` callback for both local and saved images — never reconstruct `imageUrl` after a saved preview failed or before it loaded.
    - Gate the "Open in new tab" (`target="_blank"`) button independently of preview success: show it for stored server-served images (`!file`, which carry `nosniff` + sandbox CSP) and for local `blob:` files whose normalized base type is a known passive raster format (`image/png`, `image/jpeg`, `image/gif`, `image/webp`, `image/bmp`, `image/avif`, `image/x-icon`); omit it for local SVG (including parameterized `image/svg+xml;charset=utf-8`) and unknown/empty-type local blobs while keeping inline preview and Download intact.
  - In `useImages.problem(limits?: ImageLimits)`:
    - If `!images.length`: return `undefined`.
    - If `!limits`: return `'Images unavailable. Remove images or change the model.'`.
    - If `limits.max_per_message !== undefined && images.length > limits.max_per_message`: return ``Remove extra images (maximum ${limits.max_per_message} per message).``.
    - If `limits.max_per_request !== undefined && images.length > limits.max_per_request`: return ``Remove extra images (maximum ${limits.max_per_request} per request).``.
    - For local files, report the first `localFileProblem`: `'Remove empty image file.'` or `'Replace unsupported file. Choose an image.'`.
    - Never block submission solely because the browser cannot decode a preview thumbnail (including empty-type files such as untyped SVG whose canonical type the server detects on upload).

## Performance and Resource Considerations

- **Improved upload memory profile:** Dropping full `image.Decode` eliminates O(W×H) uncompressed framebuffer allocations (for example, ~400 MiB for a 100 MP screenshot), replacing it with O(1)-memory header inspection via `image.DecodeConfig`.
- **Reduced ACP peak memory:** Removing the redundant `json.Marshal` preflight check in `acp/submission/managed.go` avoids encoding large base64 prompts twice.
- **Unchanged wire/storage isolation:** Image bytes remain out of task snapshots, activity pages, and SSE feeds; only compact metadata manifests are projected. Existing HTTP `readTimeout` (`60s` server / `65s` client) bounds stalled uploads without imposing an artificial byte cap.

## Release Process and Data Migration

- **Prerequisites, compatibility, and migrations:** Forward Goose migration `033_managed_image_limits.sql` adds `media_type TEXT NOT NULL DEFAULT ''` to `managed_image_blobs` and migrates persisted `managed_chats.controls` JSON (`ImageCounts`/`ImageBytes` -> `Images`, clearing obsolete `EncodedOverflow`). Legacy blobs with empty `media_type` fall back to two-format PNG/JPEG sniffing on `GetMessageImage`. Existing `managed_messages.images` and `managed_operations.images` manifests unmarshal seamlessly into `Size int64`. Because daemon and embedded Web Workbench ship together in one binary, there is no mixed-version Web API deployment.
- **Release order:** Single binary rollout (`task generate`, `task build-web`, `go build`); migration `033` runs automatically on daemon startup before actors restore. Any browser tab left open from a previous daemon binary should reload to pick up the matching embedded Workbench bundle.
- **Rollback:** `internal/repository/sqlite/migrate.go` refuses to start an older binary against a newer SQLite schema version (`current > target`). Back up the state directory with the daemon stopped before rollout; rollback requires restoring the matching pre-upgrade state snapshot alongside the previous binary.

## Security Considerations

- Subfleet operates within a single-developer local trust boundary.
- Accepting arbitrary `image/*` formats (including `image/svg+xml`) could otherwise allow active content execution if an uploaded SVG were opened directly in a new tab on the Workbench origin. Setting `X-Content-Type-Options: nosniff` and `Content-Security-Policy` (`svgCSP` for SVG, `sandboxCSP` for other images, matching existing `files.go` policy) on `GetMessageImage`, and omitting "Open in new tab" for local `blob:` SVG previews, neutralizes script execution and MIME confusion.
- Malformed part `Content-Type` headers are rejected. Recognized image bytes use their canonical detected MIME type regardless of any well-formed claim. Opaque bytes are accepted only with a valid, concrete `image/*` claim outside the strict signature set in [`requiresImageSignature`](../../../../internal/controller/web/image_mime.go), which canonicalizes known aliases via `mimetype.Lookup`. Recognized non-image content, including non-SVG XML, is rejected.

## Overengineering and Overspecification Considerations

- **Complexity:**
  - `ImageLimits` includes only the two optional numeric constraints actually reported by supported backends today (`MaxPerMessage`, `MaxPerRequest`), omitting speculative unused fields (`MaxBytes`, `MaxTotalBytes`, `MaxPixels`, `MaxDimension`, `MediaTypes`).
  - Adopting `github.com/gabriel-vasile/mimetype` (`v1.4.17`, pure Go, zero CGO, confirmed) avoids writing and maintaining bespoke magic-byte parsers for BMFF/AVIF/HEIC/HEIF/TIFF/JXL/SVG while keeping a tiny stdlib `encoding/xml` root-tag check for SVG validation.
  - Keeping the existing generic `uc.OverflowError` / `EncodedOverflow` contract in `domain/chat` and `usecase/execution` preserves approved `web-workbench` `FRQ.07` and `ISS.51` queue-overflow semantics with zero new code, while removing all artificial outbound frame/byte checks from Pi, Codex, and ACP.
  - Pi-local omission reporting and reverse-order normalization matching stay completely inside `internal/infra/driver/pi/submission/` with zero shared-layer provider leakage.
- **Overall assessment:** The limits model is simpler: the Workbench no longer measures dimensions for validation, and drivers no longer apply artificial frame, byte, or dimension caps. Pi's normalization and omission parser adds focused complexity to confirm delivery and surface explicit omissions (`FRQ.07`, `FRQ.09`). The upload MIME policy adds focused complexity to preserve original image bytes without accepting malformed claims or opaque payloads spoofing known formats (`FRQ.04`). Both mechanisms are confined to the boundary that owns the corresponding decision.
- **Implementation discretion:** Private helper names, exact layout of `upload.go` recognition helpers, exact Pi hint parser helpers, and exact test fixture construction.

## Open Questions

None.

## References

- [ISS.41 problem statement](problem.md) — approved problem statement and boundary.
- [ISS.41 requirements](prd.md) — functional and non-functional requirements and critical scenarios.
- `internal/domain/chat/{images,controls}.go`, `internal/repository/sqlite/migrate.go`, `internal/repository/execution/{controls,viewrow/controls,viewrow/images}.go`, `internal/controller/web/{upload,images,controls,files}.go`, `internal/infra/driver/{pi,codex,acp}/`, `api/operator/main.tsp`, `web/src/components/composer/{Attachments,Composer,Queue}.tsx` — primary implementation files.
