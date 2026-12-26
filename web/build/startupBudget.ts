// Byte divisor used when formatting size diagnostics in KiB.
const BYTES_PER_KIB = 1024;

// Subset of a Rollup/Rolldown chunk descriptor needed to trace static startup reachability.
export interface BundleChunkLike {
  // Discriminator identifying JavaScript chunks inside a Vite output bundle.
  readonly type: 'chunk';
  // Output path relative to the build directory.
  readonly fileName: string;
  // Marks chunks loaded directly as initial entry points rather than dynamically imported.
  readonly isEntry: boolean;
  // Output file names imported statically on startup; dynamic imports are excluded.
  readonly imports: readonly string[];
  // Resolved module IDs bundled into this chunk.
  readonly moduleIds: readonly string[];
  // Vite-attached metadata listing stylesheets imported statically by this chunk.
  readonly viteMetadata?: {
    // Output CSS file names statically imported alongside this chunk.
    readonly importedCss?: ReadonlySet<string>;
  };
}

// Non-chunk bundle entry ignored during static JavaScript graph traversal.
export interface BundleAssetLike {
  // Discriminator identifying emitted non-chunk assets inside a Vite output bundle.
  readonly type: 'asset';
  // Output path relative to the build directory.
  readonly fileName: string;
  /** Emitted asset contents, including the final CSS. */
  readonly source?: string | Uint8Array;
}

// Emitted Vite bundle item inspected by startup transfer validation.
export type BundleItemLike = BundleChunkLike | BundleAssetLike;

// Written byte sizes for one emitted asset and its optional pre-compressed sidecars.
export interface WrittenAssetSize {
  // Uncompressed file size in bytes.
  readonly rawBytes: number;
  // Brotli sidecar size in bytes when pre-compression produced a smaller file.
  readonly brotliBytes?: number;
  // Gzip sidecar size in bytes when pre-compression produced a smaller file.
  readonly gzipBytes?: number;
}

// Named module-ID matcher for heavy dependencies or views that must remain lazy-loaded.
export interface DeferredModuleRule {
  // Human-readable label shown in build failures when a deferred module leaks into startup.
  readonly label: string;
  // Matcher evaluated against slash-normalized module IDs inside statically reachable startup chunks.
  readonly pattern: RegExp;
}

// Build-time startup wire-transfer limits and lazy-load boundary rules.
export interface StartupBundlePolicy {
  // Minimum raw asset size in bytes that requires both Brotli and gzip sidecars.
  readonly minCompressBytes: number;
  // Maximum allowed Brotli wire size in bytes for each volatile entry JS chunk.
  readonly maxEntryBrotliBytes: number;
  // Maximum allowed combined Brotli wire size in bytes across all startup JS and CSS files.
  readonly maxTotalStartupBrotliBytes: number;
  // Module matchers forbidden from appearing in any statically reachable startup chunk.
  readonly deferredModules: readonly DeferredModuleRule[];
  /** Board and other lazy-only selectors forbidden in startup CSS. */
  readonly deferredCssSelectors?: readonly string[];
}

// Per-file size metrics reported for each statically loaded startup asset.
export interface StartupAssetReport {
  // Output path relative to the build directory.
  readonly fileName: string;
  // Uncompressed asset size in bytes.
  readonly rawBytes: number;
  // Wire size in bytes using Brotli when available, otherwise raw bytes.
  readonly wireBytes: number;
}

// Verified startup transfer summary returned after a bundle passes policy checks.
export interface StartupBundleSummary {
  // Combined startup JS and CSS wire transfer size in bytes (Brotli when present, else raw).
  readonly totalWireBytes: number;
  // Wire transfer sizes in bytes for each entry chunk, keyed by output file name.
  readonly entryWireBytes: Readonly<Record<string, number>>;
  // Per-file wire transfer breakdown across all startup JS and CSS assets, sorted largest first.
  readonly files: readonly StartupAssetReport[];
}

// Formats byte counts in KiB with one decimal digit for budget diagnostics.
function formatKiB(bytes: number): string {
  return `${(bytes / BYTES_PER_KIB).toFixed(1)} KiB`;
}

// Validates that statically loaded startup assets stay compressed, bounded, and free of deferred modules.
export function verifyStartupBundle(
  bundle: Readonly<Record<string, BundleItemLike>>,
  assetSizes: ReadonlyMap<string, WrittenAssetSize>,
  policy: StartupBundlePolicy,
): StartupBundleSummary {
  const entryChunks = Object.values(bundle).filter(
    (item): item is BundleChunkLike => item.type === 'chunk' && item.isEntry,
  );
  if (entryChunks.length === 0) {
    throw new Error('Startup bundle check failed: no entry chunks found in production bundle.');
  }

  // Walk only static chunk imports from entries so dynamic lazy imports stay outside startup scope.
  const startupChunks = new Map<string, BundleChunkLike>();
  const startupCss = new Set<string>();
  const queue: BundleChunkLike[] = [...entryChunks];
  while (queue.length > 0) {
    const chunk = queue.shift();
    if (!chunk || startupChunks.has(chunk.fileName)) continue;
    startupChunks.set(chunk.fileName, chunk);

    for (const cssFile of chunk.viteMetadata?.importedCss ?? []) {
      startupCss.add(cssFile);
    }
    for (const importedFile of chunk.imports) {
      const target = bundle[importedFile];
      if (target?.type === 'chunk' && !startupChunks.has(target.fileName)) {
        queue.push(target);
      }
    }
  }

  const violations: string[] = [];

  // Enforce lazy-load boundaries across every module bundled into statically reachable startup chunks.
  const seenDeferred = new Set<string>();
  for (const chunk of startupChunks.values()) {
    for (const rawModuleId of chunk.moduleIds) {
      const moduleId = rawModuleId.replaceAll('\\', '/');
      for (const rule of policy.deferredModules) {
        const key = `${chunk.fileName}:${rule.label}`;
        if (!seenDeferred.has(key) && rule.pattern.test(moduleId)) {
          seenDeferred.add(key);
          violations.push(
            `Deferred module "${rule.label}" leaked into startup chunk "${chunk.fileName}" (${moduleId}).`,
          );
        }
      }
    }
  }

  // Vite can extract CSS even when the importing module contains no runtime code.
  for (const fileName of startupCss) {
    const asset = bundle[fileName];
    const source = asset?.type === 'asset' ? asset.source : undefined;
    if (source === undefined) continue;
    const css = typeof source === 'string' ? source : new TextDecoder().decode(source);
    for (const selector of policy.deferredCssSelectors ?? []) {
      if (css.includes(selector))
        violations.push(
          `Deferred CSS selector "${selector}" leaked into startup stylesheet "${fileName}".`,
        );
    }
  }

  // Collect startup wire sizes and require both .br and .gz sidecars for compressible startup assets.
  const startupFiles = new Set<string>([...startupChunks.keys(), ...startupCss]);
  const files: StartupAssetReport[] = [];
  const entryWireBytes: Record<string, number> = {};
  let totalWireBytes = 0;

  for (const fileName of startupFiles) {
    const size = assetSizes.get(fileName);
    if (!size) {
      violations.push(`Startup asset "${fileName}" is missing from written output sizes.`);
      continue;
    }
    if (size.rawBytes >= policy.minCompressBytes) {
      if (size.brotliBytes === undefined) {
        violations.push(
          `Startup asset "${fileName}" (${formatKiB(size.rawBytes)} raw) is missing a .br sidecar.`,
        );
      }
      if (size.gzipBytes === undefined) {
        violations.push(
          `Startup asset "${fileName}" (${formatKiB(size.rawBytes)} raw) is missing a .gz sidecar.`,
        );
      }
    }

    const wireBytes = size.brotliBytes ?? size.rawBytes;
    totalWireBytes += wireBytes;
    files.push({ fileName, rawBytes: size.rawBytes, wireBytes });
  }

  // Verify each volatile entry chunk stays within its individual Brotli budget.
  for (const entry of entryChunks) {
    const size = assetSizes.get(entry.fileName);
    if (!size) continue;
    const wireBytes = size.brotliBytes ?? size.rawBytes;
    entryWireBytes[entry.fileName] = wireBytes;
    if (wireBytes > policy.maxEntryBrotliBytes) {
      violations.push(
        `Entry chunk "${entry.fileName}" wire size ${formatKiB(wireBytes)} exceeds limit ${formatKiB(policy.maxEntryBrotliBytes)}.`,
      );
    }
  }

  // Verify combined initial JS and CSS transfer stays within the remote cold-load budget.
  if (totalWireBytes > policy.maxTotalStartupBrotliBytes) {
    violations.push(
      `Total startup JS+CSS wire size ${formatKiB(totalWireBytes)} exceeds limit ${formatKiB(policy.maxTotalStartupBrotliBytes)}.`,
    );
  }

  files.sort((left, right) => right.wireBytes - left.wireBytes);

  if (violations.length > 0) {
    const breakdown = files
      .map(
        (file) =>
          `  - ${file.fileName}: ${formatKiB(file.wireBytes)} wire (${formatKiB(file.rawBytes)} raw)`,
      )
      .join('\n');
    throw new Error(
      `Startup bundle check failed:\n${violations.map((item) => `- ${item}`).join('\n')}\nStartup assets:\n${breakdown}`,
    );
  }

  return { totalWireBytes, entryWireBytes, files };
}
