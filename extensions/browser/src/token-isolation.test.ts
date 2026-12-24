/**
 * The API token lives only in the worker. Content scripts and extension
 * pages never read it: they reach the server and the settings through
 * worker services (src/services/). Static check over the import graph:
 * type-only imports are erased from the bundle and are not followed.
 */
declare const require: (id: string) => unknown;
declare const __dirname: string;
const { existsSync, readFileSync, readdirSync, statSync } = require('node:fs') as {
  existsSync(p: string): boolean;
  readFileSync(p: string, enc: 'utf8'): string;
  readdirSync(p: string): string[];
  statSync(p: string): { isDirectory(): boolean };
};
const { dirname, join, relative, sep } = require('node:path') as {
  dirname(p: string): string;
  join(...parts: string[]): string;
  relative(from: string, to: string): string;
  sep: string;
};

const src = __dirname;
const rel = (p: string) => relative(src, p).split(sep).join('/');

/** The token store, the key it persists under and the database it lives in. */
const TOKEN_MODULE = 'worker/token.ts';
const TOKEN_KEY = /['"`]apiToken['"`]/;
const TOKEN_DATABASE = /ctxt-secrets/;
const stripComments = (code: string) => code.replace(/\/\*[\s\S]*?\*\/|\/\/.*$/gm, '');

/** Names the token's key or its database in code (comments skipped). */
export const namesToken = (code: string) => TOKEN_KEY.test(code) || TOKEN_DATABASE.test(stripComments(code));

const WORKER_ENTRY = 'entrypoints/background.ts';

function walk(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name);
    return statSync(p).isDirectory() ? walk(p) : [p];
  });
}

const shared = ['page-tools', 'redact'].map((name) => join(src, '..', '..', 'packages', name, 'src'));
const appFiles = [src, ...shared].flatMap(walk)
  .map(rel)
  .filter((p) => /\.(ts|tsx)$/.test(p) && !/\.test\.tsx?$/.test(p) && !p.includes('/testing/'));

/** Value imports (and re-exports) of relative modules; `import type` skipped. */
export function valueImports(code: string): string[] {
  const out: string[] = [];
  const re = /^\s*(?:import|export)\s+(type\s+)?(?:[^'"`;]*?\sfrom\s+)?['"]((?:\.{1,2}|@ideacrafters)\/[^'"]+)['"]/gm;
  for (let m = re.exec(code); m; m = re.exec(code)) {
    if (!m[1]) out.push(m[2]);
  }
  for (const m of code.matchAll(/\bimport\(\s*['"]((?:\.{1,2}|@ideacrafters)\/[^'"]+)['"]\s*\)/g)) out.push(m[1]);
  return out;
}

function resolveImport(from: string, spec: string): string | undefined {
  // The packages shared with other extensions are part of what a page loads.
  const shared = /^@ideacrafters\/(.+)$/.exec(spec)?.[1];
  const base = shared ? join(src, '..', '..', 'packages', shared, 'src') : join(src, dirname(from), spec);
  const tries = [base, `${base}.ts`, `${base}.tsx`, join(base, 'index.ts'), join(base, 'index.tsx')];
  const hit = tries.find((p) => /\.(ts|tsx)$/.test(p) && existsSync(p) && !statSync(p).isDirectory());
  return hit && rel(hit);
}

/** Every app module `entry` loads at runtime, itself included. */
function reach(entry: string): Set<string> {
  const seen = new Set<string>();
  const stack = [entry];
  while (stack.length) {
    const f = stack.pop() as string;
    if (seen.has(f)) continue;
    seen.add(f);
    for (const spec of valueImports(readFileSync(join(src, f), 'utf8'))) {
      const r = resolveImport(f, spec);
      if (r) stack.push(r);
    }
  }
  return seen;
}

const readsToken = (f: string) => f === TOKEN_MODULE || namesToken(readFileSync(join(src, f), 'utf8'));

/** Every module under entrypoints/ except the worker: pages and content scripts. */
const nonWorkerEntries = appFiles.filter((p) => p.startsWith('entrypoints/') && p !== WORKER_ENTRY);

describe('token isolation', () => {
  it('finds the page and content-script entrypoints', () => {
    expect(nonWorkerEntries).toEqual(
      expect.arrayContaining(['entrypoints/content.ts', 'entrypoints/sidepanel/main.tsx', 'entrypoints/options/main.tsx']),
    );
  });

  it('the token store exists and the worker loads it', () => {
    expect(appFiles).toContain(TOKEN_MODULE);
    expect([...reach(WORKER_ENTRY)]).toContain(TOKEN_MODULE);
  });

  it.each(['entrypoints/content.ts', 'entrypoints/sidepanel/main.tsx', 'entrypoints/options/main.tsx'])(
    '%s loads no module that reads the token',
    (entry) => {
      expect([...reach(entry)].filter(readsToken)).toEqual([]);
    },
  );

  it('no extension page or content script loads a token reader', () => {
    const offenders = nonWorkerEntries.flatMap((e) => [...reach(e)].filter(readsToken).map((f) => `${e} -> ${f}`));
    expect(offenders).toEqual([]);
  });

  it('the token store names its database ctxt-secrets', () => {
    expect(namesToken(readFileSync(join(src, TOKEN_MODULE), 'utf8'))).toBe(true);
    expect(readFileSync(join(src, TOKEN_MODULE), 'utf8')).toContain("SECRETS_DATABASE = 'ctxt-secrets'");
  });

  it.each([
    "const req = indexedDB.open('ctxt-secrets');",
    'const db = new Dexie(`ctxt-secrets`);',
    'createIndexedDbAdapter({ database: "ctxt-secrets" })',
    "persisted('apiToken', NO_TOKEN, { adapter })",
  ])('the check sees %s', (code) => {
    expect(namesToken(code)).toBe(true);
  });

  it('the check skips the database named in a comment', () => {
    expect(namesToken('// the token is in ctxt-secrets\n/* ctxt-secrets */ const x = 1;')).toBe(false);
  });

  it('only worker modules name the token key or database, or import the token store', () => {
    const outside = appFiles.filter((p) => !p.startsWith('worker/') && p !== WORKER_ENTRY);
    const offenders = outside.filter(
      (p) =>
        namesToken(readFileSync(join(src, p), 'utf8')) ||
        valueImports(readFileSync(join(src, p), 'utf8')).some((s) => resolveImport(p, s) === TOKEN_MODULE),
    );
    expect(offenders).toEqual([]);
  });
});

/**
 * The session's active profile sits in the session area, which no
 * one widens: pages read and switch it through the worker's session
 * service, content scripts not at all. No page or content script loads the
 * store or names its key.
 */
const SESSION_MODULE = 'models/session.ts';
const SESSION_KEY = /['"`]activeProfile['"`]/;

describe('session store isolation', () => {
  it('the session store exists and the worker loads it', () => {
    expect(appFiles).toContain(SESSION_MODULE);
    expect([...reach(WORKER_ENTRY)]).toContain(SESSION_MODULE);
  });

  it('no extension page or content script loads it', () => {
    const offenders = nonWorkerEntries.flatMap((e) =>
      [...reach(e)].filter((f) => f === SESSION_MODULE).map((f) => `${e} -> ${f}`),
    );
    expect(offenders).toEqual([]);
  });

  it('only the store names its storage key', () => {
    const named = appFiles.filter((p) => SESSION_KEY.test(readFileSync(join(src, p), 'utf8').replace(/\/\*[\s\S]*?\*\/|\/\/.*$/gm, '')));
    expect(named).toEqual([SESSION_MODULE]);
  });
});

/**
 * The event stream takes the bearer token, so the worker holds it and
 * relays events to pages over a port. Pages and content scripts never
 * open it: no module they load starts a feed or names the stream path.
 */
const OPENS_STREAM = [/\bcreateEventFeed\s*\(/, /\/api\/v1\/events\b/];
const opensStream = (f: string) => {
  const code = readFileSync(join(src, f), 'utf8').replace(/\/\*[\s\S]*?\*\/|\/\/.*$/gm, '');
  return OPENS_STREAM.some((re) => re.test(code));
};

describe('event stream isolation', () => {
  it('the check sees a stream opener', () => {
    expect(OPENS_STREAM.some((re) => re.test("createEventFeed({ open: (s) => fetch('/api/v1/events') })"))).toBe(true);
  });

  it('no extension page or content script opens the event stream', () => {
    const offenders = nonWorkerEntries.flatMap((e) => [...reach(e)].filter(opensStream).map((f) => `${e} -> ${f}`));
    expect(offenders).toEqual([]);
  });
});

describe('valueImports', () => {
  it('follows value imports and re-exports, skips type-only ones', () => {
    const code = [
      "import { a } from './a';",
      "import type { B } from './b';",
      "export { c } from '../c';",
      "export type { D } from './d';",
      "import './side-effect';",
      "import x from '@exo/storage';",
      "const l = import('./lazy');",
    ].join('\n');
    expect(valueImports(code).sort()).toEqual(['../c', './a', './lazy', './side-effect']);
  });
});

/**
 * The worker is the only HTTP caller (ADR-092 rule 5): no extension page
 * or content script constructs an API client or calls fetch. Pages reach
 * the server through worker services only. The import-graph walk (reach)
 * is the gate; the pattern list is a backstop for direct network calls.
 */
const API_CLIENT_MODULE = 'api/client.ts';
const CALLS_HTTP = [
  /\bcreateApiClient\b/,
  /\bfetch\s*\(/,
  /\[\s*['"`]fetch['"`]\s*\]/,
  /\bnew\s+Request\s*\(/,
  /\bXMLHttpRequest\b/,
  /\bEventSource\b/,
  /\bWebSocket\b/,
  /\bsendBeacon\b/,
];
const callsHttp = (f: string) =>
  f === API_CLIENT_MODULE || CALLS_HTTP.some((re) => re.test(stripComments(readFileSync(join(src, f), 'utf8'))));

describe('server isolation', () => {
  it('the check sees an HTTP caller', () => {
    expect(callsHttp(API_CLIENT_MODULE)).toBe(true);
    expect(CALLS_HTTP.some((re) => re.test("await fetch('/api/v1/search')"))).toBe(true);
    expect(CALLS_HTTP.some((re) => re.test('const c = createApiClient({ baseUrl })'))).toBe(true);
  });

  it.each([
    "navigator.sendBeacon('/api/v1/inbox', body)",
    "const ws = new WebSocket('wss://h/x')",
    "fetch2(new Request('/api/v1/search'))",
    "globalThis['fetch']('/api/v1/search')",
    'self["fetch"](url)',
    'window[`fetch`](url)',
  ])('the check sees %s', (code) => {
    expect(CALLS_HTTP.some((re) => re.test(code))).toBe(true);
  });

  it('the check leaves plain names alone', () => {
    const code = 'const fetched = prefetch; const requests = new Map(); refetchOnFocus(x);';
    expect(CALLS_HTTP.some((re) => re.test(code))).toBe(false);
  });

  it('the worker reaches the API client', () => {
    expect([...reach(WORKER_ENTRY)]).toContain(API_CLIENT_MODULE);
  });

  it.each(['entrypoints/sidepanel/main.tsx', 'entrypoints/options/main.tsx'])(
    '%s loads no API client and no module that calls fetch',
    (entry) => {
      expect([...reach(entry)].filter(callsHttp)).toEqual([]);
    },
  );

  it('no extension page or content script loads an HTTP caller', () => {
    const offenders = nonWorkerEntries.flatMap((e) => [...reach(e)].filter(callsHttp).map((f) => `${e} -> ${f}`));
    expect(offenders).toEqual([]);
  });
});
