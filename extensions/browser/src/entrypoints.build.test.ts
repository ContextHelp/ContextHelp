/**
 * @jest-environment node
 */
// Entrypoints are additive (DR-5): a page dropped under src/entrypoints/
// builds with no config change, and the emitted manifest of every target is
// unchanged by it: no new permission, host, CSP or web-accessible entry.
// The shared stylesheet's Tailwind sources reach the new page too. Builds a
// copy of the project in a temp dir twice, without and with a throwaway
// page; the page is never committed. Hermetic: fixture server URL, a
// throwaway HOME, no untracked env files, no network.

export {};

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
  cpSync(src: string, dest: string, opts: { recursive: boolean; filter?(src: string): boolean }): void;
  existsSync(p: string): boolean;
  mkdirSync(p: string, opts: { recursive: boolean }): void;
  mkdtempSync(prefix: string): string;
  readFileSync(p: string, enc: 'utf8'): string;
  readdirSync(p: string, opts: { recursive: true }): string[];
  rmSync(p: string, opts: { recursive: boolean; force: boolean }): void;
  symlinkSync(target: string, p: string): void;
  writeFileSync(p: string, data: string): void;
};
const { tmpdir } = require('node:os') as { tmpdir(): string };
const { join, resolve } = require('node:path') as {
  join(...parts: string[]): string;
  resolve(...parts: string[]): string;
};

const ROOT = resolve(__dirname, '..');
const SKIP = new Set(['node_modules', '.exo', 'test-results', 'playwright-report']);
// The only tracked env file: development defaults the build reads. Never
// copy any other .env* (untracked local overrides may hold real values).
const TRACKED_ENV = '.env.development';

function copied(rel: string): boolean {
  if (SKIP.has(rel.split('/')[0])) return false;
  const base = rel.split('/').pop() as string;
  return !base.startsWith('.env') || rel === TRACKED_ENV;
}

const DIST = { chrome: '.exo/dist-chrome-mv3', firefox: '.exo/dist-firefox-mv3' } as const;
type Browser = keyof typeof DIST;

/** The throwaway page: a name no real page uses, and a utility class only it uses. */
const PAGE = 'zz-additive-probe';
const PROBE_CLASS = 'tracking-[0.4321em]';
const PROBE_CSS = /letter-spacing:\s*\.4321em|letter-spacing:\s*0\.4321em/;

let work: string;
const before = {} as Record<Browser, unknown>;
const after = {} as Record<Browser, unknown>;

function build() {
  const home = fs.mkdtempSync(join(tmpdir(), 'exo-home-'));
  try {
    execFileSync(join(work, 'node_modules', '.bin', 'exo'), ['build', '--mode', 'production', '--quiet', '--no-color'], {
      cwd: work,
      stdio: 'pipe',
      env: { PATH: process.env.PATH, HOME: home, CI: '1', EXO_PUBLIC_CTXT_SERVER_URL: 'https://ctxt.example.test' },
    });
  } finally {
    fs.rmSync(home, { recursive: true, force: true });
  }
}

function manifests(into: Record<Browser, unknown>) {
  for (const b of Object.keys(DIST) as Browser[]) {
    into[b] = JSON.parse(fs.readFileSync(join(work, DIST[b], 'manifest.json'), 'utf8'));
  }
}

/** Files of a built target, project-relative to its dist dir. */
function files(b: Browser): string[] {
  return fs.readdirSync(join(work, DIST[b]), { recursive: true }).map(String);
}

beforeAll(() => {
  work = fs.mkdtempSync(join(tmpdir(), 'exo-additive-'));
  fs.cpSync(ROOT, work, { recursive: true, filter: (src) => src === ROOT || copied(src.slice(ROOT.length + 1)) });
  fs.symlinkSync(join(ROOT, 'node_modules'), join(work, 'node_modules'));
  build();
  manifests(before);

  const dir = join(work, 'src', 'entrypoints', PAGE);
  fs.mkdirSync(dir, { recursive: true });
  fs.writeFileSync(
    join(dir, 'index.html'),
    '<!doctype html><html lang="en"><head><meta charset="UTF-8" /><title>probe</title></head>' +
      '<body><div id="root"></div><script type="module" src="./main.tsx"></script></body></html>',
  );
  fs.writeFileSync(
    join(dir, 'main.tsx'),
    "import { createRoot } from 'react-dom/client';\n" +
      "import '../../ui/styles.css';\n" +
      `createRoot(document.getElementById('root')!).render(<p className="${PROBE_CLASS}">probe</p>);\n`,
  );
  build();
  manifests(after);
}, 360_000);

afterAll(() => {
  if (work) fs.rmSync(work, { recursive: true, force: true });
});

describe.each(Object.keys(DIST) as Browser[])('a page added under src/entrypoints (%s)', (b) => {
  it('builds with no config change and leaves the manifest exactly as it was', () => {
    expect(after[b]).toEqual(before[b]);
  });

  it('emits the page', () => {
    expect(files(b).some((f) => f.includes(PAGE) && f.endsWith('.html'))).toBe(true);
  });

  it("gets the shared stylesheet's utilities: the Tailwind sources cover it", () => {
    const css = files(b)
      .filter((f) => f.endsWith('.css'))
      .map((f) => fs.readFileSync(join(work, DIST[b], f), 'utf8'))
      .join('\n');
    expect(css).toMatch(PROBE_CSS);
  });
});
