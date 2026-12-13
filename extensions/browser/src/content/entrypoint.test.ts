// Lives here, not beside the entrypoint: every file under src/entrypoints/
// is built as an entrypoint.
declare const require: (id: string) => unknown;
declare const __dirname: string;

const mockServeContent = jest.fn(() => () => {});
const mockServeCardOpener = jest.fn(() => () => {});
const mockDefineMessages = jest.fn((opts: unknown) => ({ opts }));
const mockSetLevel = jest.fn();
const mockStartCard = jest.fn();
const mockGetService = jest.fn();

jest.mock('@exo/cli', () => ({ defineContentScript: (def: unknown) => def }));
jest.mock('@exo/messaging', () => ({
  defineMessages: (o: unknown) => mockDefineMessages(o),
  defineService: (key: string) => ({ key, get: (o: unknown) => mockGetService(o) }),
}));
jest.mock('./card/mount', () => ({ startCard: (d: unknown) => mockStartCard(d) }));
jest.mock('./card/card.css?inline', () => ({ __esModule: true, default: '.shipped{}' }), { virtual: true });
jest.mock('@exo/splice', () => ({ Logger: { setLevel: (l: number) => mockSetLevel(l) }, LogLevel: { ERROR: 3 } }));
jest.mock('./protocol', () => ({
  CONTENT_NAMESPACE: 'ctxt.content',
  serveContent: (bus: unknown) => (mockServeContent as jest.Mock)(bus),
  serveCardOpener: (bus: unknown, card: unknown) => (mockServeCardOpener as jest.Mock)(bus, card),
}));

const { readFileSync } = require('node:fs') as { readFileSync(p: string, enc: 'utf8'): string };
const { join } = require('node:path') as { join(...parts: string[]): string };

describe('content entrypoint', () => {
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

  it('content-script code imports nothing that reaches the server or the token', () => {
    const files = [
      'entrypoints/content.ts',
      'content/protocol.ts',
      'content/extract.ts',
      'content/picker.ts',
      'content/selection.ts',
      'models/readable-page.ts',
      'models/markdown.ts',
      'content/card/Card.tsx',
      'content/card/mount.ts',
      'content/card/place.ts',
      'services/page-capture.ts',
    ];
    for (const f of files) {
      const src = readFileSync(join(__dirname, '..', f), 'utf8');
      expect(src).not.toMatch(/from '\.\.?\/(?:\.\.\/)?(api|settings|env)\//);
      expect(src).not.toMatch(/from '\.\.?\/(?:\.\.\/)?settings'/);
      expect(src).not.toMatch(/\bfetch\(|chrome\.storage|XMLHttpRequest/);
      // Worker code reaches the content script as types only.
      expect(src).not.toMatch(/^import (?!type )[^;]*from '\.\.?\/(?:\.\.\/)?worker\//m);
    }
  });

  it('nothing in the content script touches extension storage: the card gets its defaults from the worker', () => {
    const { readdirSync } = require('node:fs') as { readdirSync(p: string): string[] };
    const card = readdirSync(join(__dirname, 'card'))
      .filter((f) => /\.tsx?$/.test(f) && !/\.test\./.test(f))
      .map((f) => `content/card/${f}`);
    expect(card).not.toContain('content/card/stance-default.ts');
    for (const f of ['entrypoints/content.ts', 'content/protocol.ts', 'services/page-capture.ts', ...card]) {
      const src = readFileSync(join(__dirname, '..', f), 'utf8');
      expect(src).not.toMatch(/@exo\/storage|persisted\(|createChromeStorageAdapter|chrome\.storage|browser\.storage/);
    }
  });
});

export {};
