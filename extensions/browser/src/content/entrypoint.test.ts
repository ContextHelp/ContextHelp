// Lives here, not beside the entrypoint: every file under src/entrypoints/
// is built as an entrypoint.
declare const require: (id: string) => unknown;
declare const __dirname: string;

const mockServeContent = jest.fn(() => () => {});
const mockServeCardOpener = jest.fn(() => () => {});
const mockServeUnmark = jest.fn(() => () => {});
const mockServePainter = jest.fn(() => () => {});
const mockStartRepaint = jest.fn((_d: unknown) => ({ paint: jest.fn(), unpaint: jest.fn(), stop: jest.fn() }));
const mockDefineMessages = jest.fn((opts: unknown) => ({ opts }));
const mockSetLevel = jest.fn();
const mockStartCard = jest.fn();
const mockUnmark = jest.fn((_: string) => true);
const mockStartCaptureMode = jest.fn((_: unknown) => ({ mode: true, unmark: (id: string) => mockUnmark(id) }));
const mockGetService = jest.fn();
const mockServePreview = jest.fn(() => () => {});
const mockShowPreview = jest.fn();
const mockHidePreview = jest.fn();

jest.mock('@exo/cli', () => ({ defineContentScript: (def: unknown) => def }));
jest.mock('@exo/messaging', () => ({
  defineMessages: (o: unknown) => mockDefineMessages(o),
  defineService: (key: string) => ({ key, get: (o: unknown) => mockGetService(o) }),
}));
jest.mock('./card/mount', () => ({ startCard: (d: unknown) => mockStartCard(d) }));
jest.mock('./mode/mode', () => ({ startCaptureMode: (d: unknown) => mockStartCaptureMode(d) }));
jest.mock('./card/card.css?inline', () => ({ __esModule: true, default: '.shipped{}' }), { virtual: true });
jest.mock('./preview/preview.css?inline', () => ({ __esModule: true, default: '.preview{}' }), { virtual: true });
jest.mock('./preview/overlay', () => ({
  showPreview: (s: unknown, d: unknown) => mockShowPreview(s, d),
  hidePreview: () => mockHidePreview(),
}));
jest.mock('./preview/serve', () => ({
  servePreview: (bus: unknown, p: unknown) => (mockServePreview as jest.Mock)(bus, p),
}));
jest.mock('../ui/tokens.css?inline', () => ({ __esModule: true, default: ':root{--stance-agree:#010101;--stance-lean-agree:#020202;--stance-neutral:#030303;--stance-lean-disagree:#040404;--stance-disagree:#050505;--stance-none:#060606;}' }), { virtual: true });
jest.mock('./repaint/paint', () => ({
  ...(jest.requireActual('./repaint/paint') as object),
  startRepaint: (d: unknown) => mockStartRepaint(d),
}));
jest.mock('@exo/splice', () => ({ Logger: { setLevel: (l: number) => mockSetLevel(l) }, LogLevel: { ERROR: 3 } }));
jest.mock('./repaint/serve', () => ({
  servePainter: (bus: unknown, painter: unknown) => (mockServePainter as jest.Mock)(bus, painter),
}));
jest.mock('./protocol', () => ({
  CONTENT_NAMESPACE: 'ctxt.content',
  serveContent: (bus: unknown) => (mockServeContent as jest.Mock)(bus),
  serveCardOpener: (bus: unknown, card: unknown) => (mockServeCardOpener as jest.Mock)(bus, card),
  serveUnmark: (bus: unknown, marks: unknown) => (mockServeUnmark as jest.Mock)(bus, marks),
}));

const { readFileSync } = require('node:fs') as { readFileSync(p: string, enc: 'utf8'): string };
const { join } = require('node:path') as { join(...parts: string[]): string };

describe('content entrypoint', () => {
  it('serves repaint on the content bus, with the shipped stylesheet and the stance colours from the tokens', () => {
    const def = (require('../entrypoints/content') as { default: { main(): void } }).default;
    def.main();
    expect(mockStartRepaint).toHaveBeenCalledWith({
      css: '.shipped{}',
      colors: {
        light: {
          agree: '#010101',
          'lean-agree': '#020202',
          neutral: '#030303',
          'lean-disagree': '#040404',
          disagree: '#050505',
          none: '#060606',
        },
        dark: {},
      },
    });
    expect(mockServePainter).toHaveBeenCalledWith({ opts: { context: 'content-script', namespace: 'ctxt.content' } }, mockStartRepaint.mock.results.at(-1)!.value);
  });

  it('serves the content protocol on a content-script bus', () => {
    const def = (require('../entrypoints/content') as { default: { matches: string[]; main(): void } }).default;
    expect(def.matches).toEqual(['<all_urls>']);
    def.main();
    const opts = { context: 'content-script', namespace: 'ctxt.content' };
    expect(mockDefineMessages).toHaveBeenCalledWith(opts);
    expect(mockServeContent).toHaveBeenCalledWith({ opts });
    expect(mockSetLevel).toHaveBeenCalledWith(3);
  });

  it('mounts the in-page card with the shipped stylesheet; its service bus opens on first use, with no event port', async () => {
    const def = (require('../entrypoints/content') as { default: { main(): void } }).default;
    mockDefineMessages.mockClear();
    def.main();
    expect(mockStartCard).toHaveBeenCalledWith(expect.objectContaining({ css: '.shipped{}' }));
    const deps = mockStartCard.mock.calls.at(-1)![0] as {
      service: { stageSelection(d: unknown): Promise<unknown>; defaults(): Promise<unknown> };
    };
    expect(deps).not.toHaveProperty('stanceDefault');
    expect(mockGetService).not.toHaveBeenCalled();
    const stageSelection = jest.fn(async () => ({ captureId: 'c1' }));
    const defaults = jest.fn(async () => ({ stance: 'agree' }));
    mockGetService.mockReturnValue({ stageSelection, defaults });
    await expect(deps.service.defaults()).resolves.toEqual({ stance: 'agree' });
    await expect(deps.service.stageSelection({ selection: 'a' })).resolves.toEqual({ captureId: 'c1' });
    await deps.service.stageSelection({ selection: 'b' });
    expect(mockGetService).toHaveBeenCalledTimes(1);
    expect(mockDefineMessages).toHaveBeenLastCalledWith({ context: 'content-script', streams: false });
    expect(stageSelection).toHaveBeenCalledTimes(2);
    expect(defaults).toHaveBeenCalledTimes(1);
  });

  it("answers the worker's open-card request with the mounted card, on the content protocol bus", async () => {
    const def = (require('../entrypoints/content') as { default: { main(): void } }).default;
    const open = jest.fn(async () => true);
    mockStartCard.mockReturnValue({ open, close: jest.fn(), stop: jest.fn() });
    mockServeCardOpener.mockClear();
    def.main();
    expect(mockServeCardOpener).toHaveBeenCalledTimes(1);
    const [bus, card] = mockServeCardOpener.mock.calls[0] as unknown as [unknown, { open(): Promise<boolean> }];
    expect(bus).toEqual({ opts: { context: 'content-script', namespace: 'ctxt.content' } });
    await expect(card.open()).resolves.toBe(true);
    expect(open).toHaveBeenCalledTimes(1);
  });

  it('passes the gesture of an open request and of defaults through, nothing else', async () => {
    const def = (require('../entrypoints/content') as { default: { main(): void } }).default;
    const open = jest.fn(async () => true);
    mockStartCard.mockReturnValue({ open, close: jest.fn(), stop: jest.fn() });
    mockServeCardOpener.mockClear();
    def.main();
    const [, card] = mockServeCardOpener.mock.calls[0] as unknown as [unknown, { open(o?: object): Promise<boolean> }];
    await card.open({ gesture: 'g-1' });
    expect(open).toHaveBeenLastCalledWith({ gesture: 'g-1' });
    const deps = mockStartCard.mock.calls.at(-1)![0] as { service: { defaults(r?: object): Promise<unknown> } };
    const defaults = jest.fn(async () => ({ stance: null, owner: false }));
    mockGetService.mockReturnValue({ stageSelection: jest.fn(), defaults });
    await deps.service.defaults({ gesture: 'g-1' });
    expect(defaults).toHaveBeenLastCalledWith({ gesture: 'g-1' });
  });

  it("answers the worker's preview request on the content protocol bus, drawn with the preview stylesheet and no include seam", () => {
    const def = (require('../entrypoints/content') as { default: { main(): void } }).default;
    mockServePreview.mockClear();
    def.main();
    expect(mockServePreview).toHaveBeenCalledTimes(1);
    const [bus, previewer] = mockServePreview.mock.calls[0] as unknown as [
      unknown,
      { show(s: unknown): void; remove(): void },
    ];
    expect(bus).toEqual({ opts: { context: 'content-script', namespace: 'ctxt.content' } });
    previewer.show({ kind: 'page', include: [] });
    expect(mockShowPreview).toHaveBeenLastCalledWith({ kind: 'page', include: [] }, { css: '.preview{}' });
    previewer.remove();
    expect(mockHidePreview).toHaveBeenCalledTimes(1);
  });

  it('starts capture mode with the same service and stylesheet, and hands it to the card', () => {
    const def = (require('../entrypoints/content') as { default: { main(): void } }).default;
    def.main();
    const modeDeps = mockStartCaptureMode.mock.calls.at(-1)![0] as { service: unknown; css: string };
    const cardDeps = mockStartCard.mock.calls.at(-1)![0] as { service: unknown; mode: unknown };
    expect(modeDeps.css).toBe('.shipped{}');
    expect(modeDeps.service).toBe(cardDeps.service);
    expect(cardDeps.mode).toBe(mockStartCaptureMode.mock.results.at(-1)!.value);
  });

  it("answers the worker's unmark on the content protocol bus by clearing capture mode's marks", () => {
    const def = (require('../entrypoints/content') as { default: { main(): void } }).default;
    mockServeUnmark.mockClear();
    def.main();
    expect(mockServeUnmark).toHaveBeenCalledTimes(1);
    const [bus, marks] = mockServeUnmark.mock.calls[0] as unknown as [unknown, { remove(id: string): boolean }];
    expect(bus).toEqual({ opts: { context: 'content-script', namespace: 'ctxt.content' } });
    expect(marks.remove('c7')).toBe(true);
    expect(mockUnmark).toHaveBeenLastCalledWith('c7');
  });

  it('the capture-mode staging methods go through the same lazily opened service', async () => {
    const def = (require('../entrypoints/content') as { default: { main(): void } }).default;
    def.main();
    const deps = mockStartCaptureMode.mock.calls.at(-1)![0] as {
      service: Record<'stageElement' | 'stagePage' | 'stageNote', (d: object) => Promise<unknown>>;
    };
    const proxy = {
      stageElement: jest.fn(async () => ({ captureId: 'e' })),
      stagePage: jest.fn(async () => ({ captureId: 'p' })),
      stageNote: jest.fn(async () => ({ captureId: 'n' })),
    };
    mockGetService.mockReturnValue(proxy);
    await expect(deps.service.stageElement({ selector: 'main', stance: null })).resolves.toEqual({ captureId: 'e' });
    await expect(deps.service.stagePage({ stance: null })).resolves.toEqual({ captureId: 'p' });
    await expect(deps.service.stageNote({ text: 'x', stance: null })).resolves.toEqual({ captureId: 'n' });
    expect(proxy.stageElement).toHaveBeenCalledWith({ selector: 'main', stance: null });
  });

  describe('the content script, walked from its entrypoint through every module it imports', () => {
    const { existsSync } = require('node:fs') as { existsSync(p: string): boolean };
    const { dirname, relative } = require('node:path') as {
      dirname(p: string): string;
      relative(a: string, b: string): string;
    };
    const SRC = join(__dirname, '..');
    // Value imports and re-exports; `import type` / `export type` never reach the bundle.
    const IMPORT = /^\s*(?:import|export)\s+(?!type\s)(?:[^'";]*?\sfrom\s+)?'([^']+)'/gm;

    function resolve(from: string, spec: string): string | null {
      const base = join(dirname(from), spec.replace(/\?.*$/, ''));
      for (const c of [base, `${base}.ts`, `${base}.tsx`, join(base, 'index.ts'), join(base, 'index.tsx')]) {
        if (/\.tsx?$/.test(c) && existsSync(c)) return c;
      }
      return null;
    }

    /** Every source file in the bundle graph, and every package it imports. */
    function walk(entry: string): { files: string[]; packages: string[] } {
      const files = new Set<string>();
      const packages = new Set<string>();
      const todo = [join(SRC, entry)];
      while (todo.length) {
        const f = todo.pop()!;
        if (files.has(f)) continue;
        files.add(f);
        for (const [, spec] of readFileSync(f, 'utf8').matchAll(IMPORT)) {
          if (!spec.startsWith('.')) {
            packages.add(spec);
            continue;
          }
          const next = resolve(f, spec);
          if (next) todo.push(next);
        }
      }
      return { files: [...files].map((f) => relative(SRC, f)).sort(), packages: [...packages].sort() };
    }

    const graph = walk('entrypoints/content.ts');

    it('reaches the card, the shared ui and the selection helper (the walk follows imports)', () => {
      expect(graph.files).toEqual(
        expect.arrayContaining([
          'content/card/Card.tsx',
          'content/card/mount.ts',
          'content/mode/mode.ts',
          'content/mode/Toolbar.tsx',
          'content/mode/marks.ts',
          'content/selection.ts',
          'content/preview/overlay.ts',
          'content/preview/serve.ts',
          'services/page-capture.ts',
          'ui/composites/StancePicker.tsx',
          'ui/shadow.tsx',
          'ui/primitives/button.tsx',
        ]),
      );
      expect(graph.files.length).toBeGreaterThan(15);
    });

    it('touches no extension storage: no storage.local / session / sync, no @exo/storage adapter', () => {
      for (const p of graph.packages) expect(p).not.toMatch(/^@exo\/storage|\/storage$/);
      for (const f of graph.files) {
        const src = readFileSync(join(SRC, f), 'utf8');
        expect([f, src.match(/storage\.(local|session|sync)|chrome\.storage|browser\.storage|persisted\(|createChromeStorageAdapter|createIndexedDbAdapter/)?.[0]]).toEqual([f, undefined]);
      }
    });

    it('reaches neither the server nor the token: no api, settings, env or worker code, no fetch', () => {
      for (const f of graph.files) {
        expect(f).not.toMatch(/^(api|settings|env|worker|jobs)\/|^settings\.ts$/);
        const src = readFileSync(join(SRC, f), 'utf8');
        expect([f, src.match(/\bfetch\(|XMLHttpRequest|createApiClient/)?.[0]]).toEqual([f, undefined]);
      }
    });
  });
});

export {};
