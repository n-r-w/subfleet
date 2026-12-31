import { describe, expect, it } from 'vitest';
import {
  type BundleItemLike,
  type StartupBundlePolicy,
  verifyStartupBundle,
  type WrittenAssetSize,
} from './startupBudget';
import { STARTUP_BUNDLE_POLICY } from './startupPolicy';

// Shared policy mirroring production startup compression, budget, and lazy-boundary rules.
const TEST_POLICY: StartupBundlePolicy = {
  minCompressBytes: 1024,
  maxEntryBrotliBytes: 140 * 1024,
  maxTotalStartupBrotliBytes: 550 * 1024,
  deferredCssSelectors: ['.sf-board-grid', '.sf-swimlane'],
  deferredModules: [
    { label: '@codemirror/merge', pattern: /(^|\/)node_modules\/@codemirror\/merge\// },
    { label: 'FileViewer', pattern: /(^|\/)src\/components\/fileviewer\/FileViewer\.tsx(\?|$)/ },
  ],
};

// Builds a baseline valid bundle with static vendor chunks, startup CSS, and an unreachable lazy viewer chunk.
function createValidFixture(): {
  bundle: Record<string, BundleItemLike>;
  sizes: Map<string, WrittenAssetSize>;
} {
  const bundle: Record<string, BundleItemLike> = {
    'assets/index-entry.js': {
      type: 'chunk',
      fileName: 'assets/index-entry.js',
      isEntry: true,
      imports: ['assets/vendor-core.js', 'assets/runtime.js'],
      moduleIds: ['/repo/web/src/main.tsx', '/repo/web/src/App.tsx'],
      viteMetadata: { importedCss: new Set(['assets/index-entry.css']) },
    },
    'assets/vendor-core.js': {
      type: 'chunk',
      fileName: 'assets/vendor-core.js',
      isEntry: false,
      imports: [],
      moduleIds: ['/repo/web/node_modules/react/index.js'],
    },
    'assets/runtime.js': {
      type: 'chunk',
      fileName: 'assets/runtime.js',
      isEntry: false,
      imports: [],
      moduleIds: ['\0rolldown/runtime.js'],
    },
    'assets/FileViewer-lazy.js': {
      type: 'chunk',
      fileName: 'assets/FileViewer-lazy.js',
      isEntry: false,
      imports: [],
      moduleIds: [
        '/repo/web/src/components/fileviewer/FileViewer.tsx',
        '/repo/web/node_modules/@codemirror/merge/dist/index.js',
      ],
    },
    'assets/index-entry.css': {
      type: 'asset',
      fileName: 'assets/index-entry.css',
    },
  };

  const sizes = new Map<string, WrittenAssetSize>([
    ['assets/index-entry.js', { rawBytes: 250_000, brotliBytes: 90_000, gzipBytes: 98_000 }],
    ['assets/vendor-core.js', { rawBytes: 600_000, brotliBytes: 180_000, gzipBytes: 195_000 }],
    ['assets/runtime.js', { rawBytes: 779 }],
    ['assets/index-entry.css', { rawBytes: 50_000, brotliBytes: 10_000, gzipBytes: 11_000 }],
    ['assets/FileViewer-lazy.js', { rawBytes: 130_000, brotliBytes: 36_000, gzipBytes: 44_000 }],
  ]);

  return { bundle, sizes };
}

describe('verifyStartupBundle', () => {
  // Valid cold-load bundles pass while excluding dynamically loaded lazy chunks from startup totals.
  it('accepts a valid startup graph and excludes non-static lazy chunks', () => {
    // Arrange a valid bundle containing both startup chunks and an unreferenced lazy viewer chunk.
    const { bundle, sizes } = createValidFixture();

    // Act by validating the startup bundle against the policy.
    const summary = verifyStartupBundle(bundle, sizes, TEST_POLICY);

    // Assert startup totals include only static JS, runtime, and CSS assets, not the lazy chunk.
    expect(summary.totalWireBytes).toBe(90_000 + 180_000 + 779 + 10_000);
    expect(summary.entryWireBytes).toEqual({ 'assets/index-entry.js': 90_000 });
    expect(summary.files.map((file) => file.fileName)).toEqual([
      'assets/vendor-core.js',
      'assets/index-entry.js',
      'assets/index-entry.css',
      'assets/runtime.js',
    ]);
  });

  // Opening a chat without rich Markdown should not download its rendering libraries.
  it.each([
    'mermaid',
    '@mermaid-js/core',
    '@plantuml/core',
    '@viz-js/viz',
    '@d2lang/d2',
    'nomnoml',
    'katex',
  ])('rejects %s in the startup graph', (library) => {
    // Arrange a renderer statically imported by the application.
    const { bundle, sizes } = createValidFixture();
    const entry = bundle['assets/index-entry.js'];
    if (entry?.type !== 'chunk') throw new Error('Missing fixture entry');
    bundle[entry.fileName] = {
      ...entry,
      moduleIds: [`/repo/web/node_modules/${library}/index.js`],
    };

    // Act and assert that the production build rejects the eager import.
    expect(() => verifyStartupBundle(bundle, sizes, STARTUP_BUNDLE_POLICY)).toThrow('Markdown');
  });

  // Production allows board and manager styles only outside the startup graph.
  it.each(['.sf-board-grid', '.sf-stage-manager-content'])(
    'rejects %s only in emitted startup CSS',
    (selector) => {
      // Arrange CSS in a deferred chunk.
      const { bundle, sizes } = createValidFixture();
      const fileName = 'assets/board.css';
      bundle[fileName] = { type: 'asset', fileName, source: `${selector}{display:grid}` };
      sizes.set(fileName, { rawBytes: 32 });

      // Act and assert: the same style is safe until attached to the startup graph.
      expect(() => verifyStartupBundle(bundle, sizes, STARTUP_BUNDLE_POLICY)).not.toThrow();
      const entry = bundle['assets/index-entry.js'];
      if (entry?.type !== 'chunk') throw new Error('Missing fixture entry');
      bundle[entry.fileName] = { ...entry, viteMetadata: { importedCss: new Set([fileName]) } };
      expect(() => verifyStartupBundle(bundle, sizes, STARTUP_BUNDLE_POLICY)).toThrow(selector);
    },
  );

  // Code surface, diff engine, and syntax-language packs stay off the cold startup graph.
  it.each([
    ['/repo/web/node_modules/@codemirror/merge/dist/index.js', '@codemirror/merge'],
    ['/repo/web/node_modules/@codemirror/language-data/dist/index.js', '@codemirror/language-data'],
    ['/repo/web/node_modules/@codemirror/lang-go/dist/index.js', '@codemirror/lang-*'],
    ['/repo/web/node_modules/@codemirror/legacy-modes/mode/shell.js', '@codemirror/legacy-modes'],
    ['/repo/web/src/components/codeeditor/CodeSourceSurface.tsx', 'Unified code editor'],
  ])('rejects deferred code editor module %s in the startup graph', (moduleId, label) => {
    // Arrange a startup chunk that accidentally imports a lazy code editor or language dependency.
    const { bundle, sizes } = createValidFixture();
    const entry = bundle['assets/index-entry.js'];
    if (entry?.type !== 'chunk') throw new Error('Missing fixture entry');
    bundle[entry.fileName] = { ...entry, moduleIds: [moduleId] };

    // Act and assert that the production policy rejects the eager import.
    expect(() => verifyStartupBundle(bundle, sizes, STARTUP_BUNDLE_POLICY)).toThrow(label);
  });

  // Statically importing a deferred dependency anywhere in the startup graph fails the build.
  it('rejects deferred modules leaked into statically reachable startup chunks', () => {
    // Arrange a vendor chunk reached statically from the entry that accidentally pulls in @codemirror/merge.
    const { bundle, sizes } = createValidFixture();
    bundle['assets/vendor-core.js'] = {
      type: 'chunk',
      fileName: 'assets/vendor-core.js',
      isEntry: false,
      imports: [],
      moduleIds: [
        '/repo/web/node_modules/react/index.js',
        '/repo/web/node_modules/@codemirror/merge/dist/index.js',
        '/repo/web/node_modules/@codemirror/merge/dist/diff.js',
      ],
    };

    // Act and Assert the validator rejects the leak once per chunk and rule label.
    expect(() => verifyStartupBundle(bundle, sizes, TEST_POLICY)).toThrowError(
      /Deferred module "@codemirror\/merge" leaked into startup chunk "assets\/vendor-core\.js"/,
    );
  });

  // Compressible startup assets without pre-compressed sidecars fail the build.
  it('rejects compressible startup assets missing .br or .gz sidecars', () => {
    // Arrange a startup stylesheet above the compression threshold without its Brotli sidecar.
    const { bundle, sizes } = createValidFixture();
    sizes.set('assets/index-entry.css', { rawBytes: 50_000, gzipBytes: 11_000 });

    // Act and Assert the validator reports the missing .br sidecar.
    expect(() => verifyStartupBundle(bundle, sizes, TEST_POLICY)).toThrowError(
      /Startup asset "assets\/index-entry\.css".*missing a \.br sidecar/,
    );
  });

  // A volatile entry chunk exceeding its individual Brotli cap fails even when total startup stays within budget.
  it('rejects an oversized entry chunk', () => {
    // Arrange an entry chunk whose Brotli wire size exceeds the 140 KiB entry cap.
    const { bundle, sizes } = createValidFixture();
    sizes.set('assets/index-entry.js', {
      rawBytes: 450_000,
      brotliBytes: 150_000,
      gzipBytes: 165_000,
    });

    // Act and Assert the validator flags the entry chunk budget overrun.
    expect(() => verifyStartupBundle(bundle, sizes, TEST_POLICY)).toThrowError(
      /Entry chunk "assets\/index-entry\.js" wire size .* exceeds limit/,
    );
  });

  // Combined startup JS and CSS transfer exceeding the cold-load budget fails with a breakdown.
  it('rejects combined startup wire transfer above the total budget', () => {
    // Arrange vendor code that pushes combined startup transfer above the 550 KiB cap.
    const { bundle, sizes } = createValidFixture();
    sizes.set('assets/vendor-core.js', {
      rawBytes: 1_500_000,
      brotliBytes: 480_000,
      gzipBytes: 520_000,
    });

    // Act and Assert the validator flags the total startup budget overrun and prints the breakdown.
    expect(() => verifyStartupBundle(bundle, sizes, TEST_POLICY)).toThrowError(
      /Total startup JS\+CSS wire size .* exceeds limit[\s\S]*assets\/vendor-core\.js/,
    );
  });

  // Empty bundles with no entry chunks fail rather than passing vacuously.
  it('rejects bundles with no entry chunks', () => {
    // Arrange a bundle containing only non-entry chunks.
    const bundle: Record<string, BundleItemLike> = {
      'assets/vendor-core.js': {
        type: 'chunk',
        fileName: 'assets/vendor-core.js',
        isEntry: false,
        imports: [],
        moduleIds: [],
      },
    };

    // Act and Assert the validator fails explicitly on the missing entry chunk.
    expect(() => verifyStartupBundle(bundle, new Map(), TEST_POLICY)).toThrowError(
      /no entry chunks found/,
    );
  });
});
