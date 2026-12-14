/**
 * @jest-environment jsdom
 */
// Builds the extension (development and production, every target) on a copy
// of the project in a temp dir, then runs each built content script in this
// jsdom page and asks it for a page extract over its real message listener.
// Unit tests transpile with their own class-field settings; only the bundle
// shows what the build emitted. A decorated model field emitted as a real
// class field shadows splice's accessor: splice throws "Decorated property
// ... shadowed" and extraction silently falls back to Readability.
// Each bundle is then run a second time in the same page, as when the worker
// injects a tab the registered copy already started in: it must start once.
// Hermetic: fixture server URL, a throwaway HOME, no untracked env files, no
// network, a stub runtime.

import { CONTENT_SCRIPT } from './permissions/register';

// Jest runs this on Node; the project types target the extension runtime
// (no Node typings), so the Node calls used here are typed locally.
declare const require: (id: string) => unknown;
declare const __dirname: string;
declare const process: { env: Record<string, string | undefined> };
const { execFileSync } = require('node:child_process') as {
  execFileSync(
    file: string,
    args: string[],
    opts: { cwd: string; stdio: 'pipe'; env: Record<string, string | undefined> },
  ): unknown;
};
const fs = require('node:fs') as {
  cpSync(src: string, dest: string, opts: { recursive: boolean; filter(src: string): boolean }): void;
  mkdtempSync(prefix: string): string;
  readFileSync(p: string, enc: 'utf8'): string;
  rmSync(p: string, opts: { recursive: boolean; force: boolean }): void;
  symlinkSync(target: string, p: string): void;
};
const { tmpdir } = require('node:os') as { tmpdir(): string };
const { join, resolve } = require('node:path') as {
  join(...parts: string[]): string;
  resolve(...parts: string[]): string;
};

const ROOT = resolve(__dirname, '..');
const SKIP = new Set(['node_modules', '.exo', 'test-results', 'playwright-report']);
// The only tracked env file: development defaults the build reads. Any other
// .env* (untracked .local overrides) may hold real values; never copy it.
const TRACKED_ENV = '.env.development';

/** Whether a project-relative path goes into the temp copy. */
function copied(rel: string): boolean {
  if (SKIP.has(rel.split('/')[0])) return false;
  const base = rel.split('/').pop() as string;
  return !base.startsWith('.env') || rel === TRACKED_ENV;
}

const EXT_ID = 'guardextensionid';

/** Build output per target and mode, relative to the project. */
const BUNDLES: Record<string, string> = {
  'chrome development': '.exo/dist-chrome-mv3-development',
  'firefox development': '.exo/dist-firefox-mv3-development',
  'chrome production': '.exo/dist-chrome-mv3',
  'firefox production': '.exo/dist-firefox-mv3',
};

// The article tier holds a short marker; the long paragraph outside it is
// what Readability picks. Content equal to the marker proves the selector tier.
const MARKER = 'Article tier marker';
const PROSE = (
  'Readability would pick this paragraph instead of the article element, because it is the ' +
  'only block on the page with enough prose to score, and the selector tier is meant to win ' +
  'whenever an article element with text exists. '
).repeat(2);
const PAGE = `<div id="story"><p>${PROSE}</p></div><article><span>${MARKER}</span></article>`;

let work: string;
const sources = new Map<string, string>();

beforeAll(() => {
  work = fs.mkdtempSync(join(tmpdir(), 'exo-content-'));
  const home = fs.mkdtempSync(join(tmpdir(), 'exo-home-'));
  try {
    fs.cpSync(ROOT, work, {
      recursive: true,
      filter: (src) => copied(src.slice(ROOT.length + 1)),
    });
    fs.symlinkSync(join(ROOT, 'node_modules'), join(work, 'node_modules'));
    for (const mode of ['development', 'production']) {
      execFileSync(join(work, 'node_modules', '.bin', 'exo'), ['build', '--mode', mode, '--quiet', '--no-color'], {
        cwd: work,
        stdio: 'pipe',
        env: {
          PATH: process.env.PATH,
          HOME: home,
          CI: '1',
          EXO_PUBLIC_CTXT_SERVER_URL: 'https://ctxt.example.test',
        },
      });
    }
  } finally {
    fs.rmSync(home, { recursive: true, force: true });
  }
  for (const [name, dir] of Object.entries(BUNDLES)) {
    // The path the worker registers: a build that moves the script fails here.
    sources.set(name, fs.readFileSync(join(work, dir, ...CONTENT_SCRIPT.js[0].split('/')), 'utf8'));
  }
}, 240_000);

afterAll(() => {
  fs.rmSync(work, { recursive: true, force: true });
});

type Listener = (message: unknown, sender: unknown) => Promise<unknown> | undefined | void;

/** Minimal promise-shaped runtime: the content script only listens. */
function stubRuntime(): { listeners: Set<Listener> } {
  const listeners = new Set<Listener>();
  (globalThis as Record<string, unknown>).chrome = {
    runtime: {
      id: EXT_ID,
      getURL: (path: string) => `chrome-extension://${EXT_ID}/${path.replace(/^\//, '')}`,
      sendMessage: async () => undefined,
      onMessage: {
        addListener: (fn: Listener) => listeners.add(fn),
        removeListener: (fn: Listener) => listeners.delete(fn),
        hasListener: (fn: Listener) => listeners.has(fn),
      },
    },
  };
  return { listeners };
}

/** A worker request as exo's extension transport puts it on the wire. */
const extractRequest = (id: string) => ({
  proto: 'exo-msg/1',
  kind: 'request',
  ns: 'ctxt.content',
  id,
  type: 'content.extract',
  data: { kind: 'page' },
  timestamp: Date.now(),
  origin: 'background',
  source: 'worker',
});

describe('project copy', () => {
  it.each(['.env.production.local', '.env.local', '.env', '.env.staging', 'src/.env.local'])(
    'leaves out %s',
    (rel) => {
      expect(copied(rel)).toBe(false);
    },
  );

  it.each(['.env.development', 'exo.config.ts', 'src/content.ts'])('keeps %s', (rel) => {
    expect(copied(rel)).toBe(true);
  });
});

describe.each(Object.keys(BUNDLES))('built content script (%s)', (name) => {
  const errors: string[] = [];
  const onError = (event: ErrorEvent) => {
    errors.push(String(event.error?.message ?? event.message));
    event.preventDefault();
  };
  let consoleError: jest.SpyInstance;
  let reply: unknown;
  let started = 0;
  let again = 0;
  // Symbols the bundle leaves on the page's global (exo's per-frame run-once
  // flag among them): removed afterwards so the next bundle starts in a
  // fresh page, as in another frame.
  let symbolsBefore: Set<symbol>;

  beforeAll(async () => {
    symbolsBefore = new Set(Object.getOwnPropertySymbols(globalThis));
    document.title = 'Guard page';
    document.body.innerHTML = PAGE;
    window.addEventListener('error', onError);
    consoleError = jest.spyOn(console, 'error').mockImplementation((...args: unknown[]) => {
      errors.push(args.map((a) => (a instanceof Error ? a.message : String(a))).join(' '));
    });
    const { listeners } = stubRuntime();
    // Indirect eval: the bundle runs in this page's global scope, as injected.
    (0, eval)(sources.get(name) as string);
    await new Promise((r) => setTimeout(r, 0));
    const replies = await Promise.all(
      [...listeners].map((fn) => fn(extractRequest(`guard-${name}`), { id: EXT_ID })),
    );
    // Let splice's post-construction shadow check (a microtask) run.
    await new Promise((r) => setTimeout(r, 0));
    reply = replies.find((r) => r !== undefined);
    started = listeners.size;
    (0, eval)(sources.get(name) as string);
    await new Promise((r) => setTimeout(r, 0));
    again = listeners.size;
  });

  afterAll(() => {
    for (const key of Object.getOwnPropertySymbols(globalThis)) {
      if (!symbolsBefore.has(key)) delete (globalThis as Record<symbol, unknown>)[key];
    }
    window.removeEventListener('error', onError);
    consoleError.mockRestore();
    delete (globalThis as Record<string, unknown>).chrome;
  });

  it('starts once per page: a second run of the bundle adds no listener', () => {
    expect(started).toBeGreaterThan(0);
    expect(again).toBe(started);
  });

  it('raises no shadowed-decorator error', () => {
    expect(errors.filter((e) => /Decorated property .* shadowed/.test(e))).toEqual([]);
  });

  it('logs no error at all', () => {
    expect(errors).toEqual([]);
  });

  it('extracts the page from the article tier, not Readability', () => {
    expect(reply).toEqual({
      ok: true,
      res: expect.objectContaining({ kind: 'page', title: 'Guard page', content: MARKER, truncated: false }),
    });
  });
});

export {};
