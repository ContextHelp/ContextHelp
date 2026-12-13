/**
 * Storage the content scripts can reach stays out of use (ADR-092 rule 10).
 * Static checks over the non-test sources:
 *
 * - G1: nothing reads or writes `storage.local` or `storage.sync`, and no new
 *   `persisted` store or daily limit appears, except the exact call sites
 *   listed here (each must match exactly once, so a stale entry fails too).
 *   The Exo helpers that bind `storage.local` are not used at all.
 * - G2: while the day counter still sits in `storage.local` (its entry is in
 *   the G1 list), nothing registers or injects the content script.
 * - G4: no module an extension page or the content script loads opens the
 *   settings store.
 *
 * Comments are skipped; strings are not (an import specifier is one).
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

function walk(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name);
    return statSync(p).isDirectory() ? walk(p) : [p];
  });
}

const appFiles = walk(src)
  .map(rel)
  .filter((p) => /\.(ts|tsx)$/.test(p) && !/\.test\.tsx?$/.test(p) && !p.includes('/testing/'));

const read = (f: string) => readFileSync(join(src, f), 'utf8');

/** Comments blanked out, line breaks kept, so line numbers still match. */
export function stripComments(code: string): string {
  return code.replace(/\/\*[\s\S]*?\*\/|(^|[^:])\/\/.*$/gm, (m, lead: string | undefined) =>
    m.startsWith('/*') ? m.replace(/[^\n]/g, ' ') : `${lead ?? ''}${' '.repeat(m.length - (lead ?? '').length)}`,
  );
}

interface Rule {
  name: string;
  re: RegExp;
}

/** G1: what touches the areas content scripts can reach, or adds a store outside review. */
const G1: Rule[] = [
  { name: 'chrome-adapter', re: /\bcreateChromeStorageAdapter\s*\(\s*['"`](local|sync)['"`]\s*\)/g },
  { name: 'storage-area', re: /\bstorage\s*(\?\.|\.)\s*(local|sync)\b/g },
  { name: 'area-call', re: /\b(local|sync)\s*(\?\.|\.)\s*(get|set|remove|clear|getBytesInUse)\s*\(/g },
  { name: 'react-storage', re: /['"`]@exo\/adapter-react\/storage['"`]/g },
  { name: 'exo-resilience', re: /['"`]@exo\/storage\/resilience['"`]/g },
  { name: 'exo-local-binding', re: /\b(createSyncStorageAdapter|createSnapshotManager|createStorageDriversProvider)\b/g },
  // A call, not the function's own declaration.
  { name: 'daily-limit', re: /(?<!\bfunction\s+)\bcreateDailyLimit\s*\(/g },
  { name: 'persisted', re: /\bpersisted\s*(<.*?>)?\s*\(/g },
];

interface Allowed {
  file: string;
  /** Text the matching line must contain. */
  snippet: string;
  /** The G1 rules this line is allowed to match, each exactly once. */
  covers: string[];
}

/**
 * The day counter's adapter in the worker. While it is listed, G2 holds:
 * the content script is not registered (the counter must leave
 * `storage.local` first).
 */
const DAY_COUNTER_ENTRY: Allowed = {
  file: 'entrypoints/background.ts',
  snippet: "createDailyLimit({ adapter: createChromeStorageAdapter('local') })",
  covers: ['daily-limit', 'chrome-adapter'],
};

/** Phase A: the counter in `local`, the one legacy-key removal, and the reviewed stores. */
const ALLOWED: Allowed[] = [
  DAY_COUNTER_ENTRY,
  { file: 'worker/settings-store.ts', snippet: 'storage.local.remove(LEGACY_SETTINGS_KEYS)', covers: ['storage-area', 'area-call'] },
  { file: 'worker/settings-store.ts', snippet: 'persisted<StoredSettings[K]>(', covers: ['persisted'] },
  { file: 'worker/settings-store.ts', snippet: 'persisted<SettingsMeta>(', covers: ['persisted'] },
  { file: 'models/daily-limit.ts', snippet: "persisted<DayCounts>('captureDailyCounts'", covers: ['persisted'] },
  { file: 'worker/token.ts', snippet: "persisted<BoundToken>('apiToken'", covers: ['persisted'] },
  { file: 'routes/pending.ts', snippet: "persisted<PendingRoute | null>('sidebarRoute'", covers: ['persisted'] },
  { file: 'routes/pending.ts', snippet: "persisted<SwitcherRequest | null>('sidebarSwitcher'", covers: ['persisted'] },
  { file: 'models/session.ts', snippet: "persisted<PickedProfile | null>('activeProfile'", covers: ['persisted'] },
  { file: 'jobs/job-poll.ts', snippet: "persisted<Record<string, ScheduleEntry>>('captureSchedules'", covers: ['persisted'] },
];

interface Hit {
  file: string;
  line: number;
  text: string;
  rule: string;
}

function scan(file: string, code: string, rules: Rule[]): Hit[] {
  const lines = stripComments(code).split('\n');
  const raw = code.split('\n');
  const hits: Hit[] = [];
  lines.forEach((l, i) => {
    for (const r of rules) {
      for (const _ of l.matchAll(r.re)) hits.push({ file, line: i + 1, text: raw[i].trim(), rule: r.name });
    }
  });
  return hits;
}

/** Hits no entry allows, and entries that did not match exactly once per rule. */
function judge(hits: Hit[], allowed: Allowed[]) {
  const uses = new Map<string, number>();
  const key = (a: Allowed, rule: string) => `${a.file}|${a.snippet}|${rule}`;
  const offenders: string[] = [];
  for (const h of hits) {
    const entry = allowed.find((a) => a.file === h.file && a.covers.includes(h.rule) && h.text.includes(a.snippet));
    if (!entry) offenders.push(`${h.file}:${h.line} [${h.rule}] ${h.text}`);
    else uses.set(key(entry, h.rule), (uses.get(key(entry, h.rule)) ?? 0) + 1);
  }
  const stale = allowed.flatMap((a) =>
    a.covers.filter((r) => uses.get(key(a, r)) !== 1).map((r) => `${a.file} "${a.snippet}" [${r}] x${uses.get(key(a, r)) ?? 0}`),
  );
  return { offenders, stale };
}

const scanAll = (rules: Rule[]) => appFiles.flatMap((f) => scan(f, read(f), rules));

describe('G1: no storage.local or storage.sync outside the listed call sites', () => {
  it('every hit is listed, and every listed site matches exactly once', () => {
    expect(judge(scanAll(G1), ALLOWED)).toEqual({ offenders: [], stale: [] });
  });

  it.each([
    ["import { snapshot } from '@exo/storage/resilience';", 'exo-resilience'],
    ["import { createSnapshotManager } from '@exo/storage';", 'exo-local-binding'],
    ["import { createSyncStorageAdapter } from '@exo/storage';", 'exo-local-binding'],
    ["import { createStorageDriversProvider } from '@exo/storage/container';", 'exo-local-binding'],
    ['const a = createChromeStorageAdapter("sync");', 'chrome-adapter'],
    ['await chrome.storage.local.set({ serverUrl: x });', 'storage-area'],
    ['await browser.storage.sync.get(null);', 'storage-area'],
    ["import { usePersisted } from '@exo/adapter-react/storage';", 'react-storage'],
    ['const walks = createDailyLimit({ adapter });', 'daily-limit'],
    ["const counter = persisted('walkCounts', {}, { adapter });", 'persisted'],
  ])('red: %s', (code, rule) => {
    const { offenders } = judge(scan('scratch.ts', code, G1), ALLOWED);
    expect(offenders.join('\n')).toContain(`[${rule}]`);
  });

  it('a stale entry fails', () => {
    const { stale } = judge([], [{ file: 'x.ts', snippet: 'gone', covers: ['persisted'] }]);
    expect(stale).toHaveLength(1);
  });

  it('a comment is not a hit', () => {
    expect(scan('x.ts', '// chrome.storage.local.set(x)\n/* persisted("a") */', G1)).toEqual([]);
  });
});

/** G2: registering or injecting the content script. */
const G2: Rule[] = [
  { name: 'register-import', re: /\bimport\s*\{[^}]*\bregisterContentScript\b[^}]*\}\s*from/g },
  { name: 'granted-origins', re: /\bregisterForGrantedOrigins\b/g },
  { name: 'execute-script', re: /\bexecuteScript\b/g },
  { name: 'register-scripts', re: /\bregisterContentScripts\b/g },
  { name: 'content-scripts-register', re: /\bcontentScripts\s*(\?\.|\.)\s*register\b/g },
];

const G2_EXEMPT: Record<string, string[]> = {
  // The registrar names Exo's function in its own type, and is the one place
  // that will call it.
  'permissions/register.ts': ['granted-origins'],
};

function g2Offenders(hits: Hit[]): string[] {
  return hits
    .filter((h) => !(G2_EXEMPT[h.file] ?? []).includes(h.rule))
    .map((h) => `${h.file}:${h.line} [${h.rule}] ${h.text}`);
}

const dayCounterInLocal = () => judge(scanAll(G1), ALLOWED).offenders.length === 0 && ALLOWED.includes(DAY_COUNTER_ENTRY);

describe('G2: the content script is not registered while the day counter is in storage.local', () => {
  it('the day counter entry is listed (G2 in force)', () => {
    expect(dayCounterInLocal()).toBe(true);
  });

  it('nothing registers or injects the content script', () => {
    expect(g2Offenders(scanAll(G2))).toEqual([]);
  });

  it.each([
    ["import { registerContentScript } from '../permissions/register';", 'register-import'],
    ["import { registerForGrantedOrigins } from '@exo/cli/scripting';", 'granted-origins'],
    ['await chrome.scripting.executeScript({ target: { tabId }, files });', 'execute-script'],
    ['await browser.contentScripts.register({ js, matches });', 'content-scripts-register'],
    ['await chrome.scripting.registerContentScripts([spec]);', 'register-scripts'],
  ])('red: %s', (code, rule) => {
    expect(g2Offenders(scan('worker/scratch.ts', code, G2)).join('\n')).toContain(`[${rule}]`);
  });

  it('green: a comment naming registerContentScripts', () => {
    expect(g2Offenders(scan('worker/scratch.ts', '// a later move to chrome.scripting.registerContentScripts', G2))).toEqual([]);
  });

  it("red: the worker's tabs.ensure stub calling executeScript", () => {
    const real = read('entrypoints/background.ts');
    const stub = /const tabs: TabAccess = \{ ensure: \(\) => Promise\.reject\(new NotImplemented\([^)]*\)\) \};/;
    expect(real).toMatch(stub);
    const scratch = real.replace(
      stub,
      'const tabs: TabAccess = { ensure: async (tabId) => void (await chrome.scripting.executeScript({ target: { tabId }, files: CONTENT_SCRIPT.js })) };',
    );
    expect(scratch).not.toBe(real);
    expect(g2Offenders(scan('entrypoints/background.ts', scratch, G2)).join('\n')).toContain('[execute-script]');
  });

  it('the built manifest declares no static content script (manifest.build.test.ts is one of its cases)', () => {
    const test = read('manifest.build.test.ts');
    expect(test).toMatch(/it\('declares no static content script', \(\) => \{\s*expect\(manifest\.content_scripts \?\? \[\]\)\.toEqual\(\[\]\);/);
  });

  it('red: a manifest fixture with a content_scripts entry', () => {
    const declares = (m: { content_scripts?: unknown[] }) => (m.content_scripts ?? []).length > 0;
    expect(declares({ content_scripts: [{ matches: ['<all_urls>'], js: ['c.js'] }] })).toBe(true);
    expect(declares({})).toBe(false);
  });
});

/** Value imports of relative modules; `import type` skipped. */
function valueImports(code: string): string[] {
  const out: string[] = [];
  const re = /^\s*(?:import|export)\s+(type\s+)?(?:[^'"`;]*?\sfrom\s+)?['"](\.{1,2}\/[^'"]+)['"]/gm;
  for (let m = re.exec(code); m; m = re.exec(code)) if (!m[1]) out.push(m[2]);
  for (const m of code.matchAll(/\bimport\(\s*['"](\.{1,2}\/[^'"]+)['"]\s*\)/g)) out.push(m[1]);
  return out;
}

function resolveImport(from: string, spec: string): string | undefined {
  const base = join(src, dirname(from), spec);
  const tries = [base, `${base}.ts`, `${base}.tsx`, join(base, 'index.ts'), join(base, 'index.tsx')];
  const hit = tries.find((p) => /\.(ts|tsx)$/.test(p) && existsSync(p) && !statSync(p).isDirectory());
  return hit && rel(hit);
}

function reach(entry: string): Set<string> {
  const seen = new Set<string>();
  const stack = [entry];
  while (stack.length) {
    const f = stack.pop() as string;
    if (seen.has(f)) continue;
    seen.add(f);
    for (const spec of valueImports(read(f))) {
      const r = resolveImport(f, spec);
      if (r) stack.push(r);
    }
  }
  return seen;
}

const SETTINGS_STORE = 'worker/settings-store.ts';
const DAY_COUNTER = 'models/day-counter.ts';
const SETTING_KEYS = [
  'instanceName',
  'serverUrl',
  'defaultProfile',
  'defaultPipeline',
  'domainAllow',
  'domainDeny',
  'lookupsEnabled',
  'redactEnabled',
  'redactCustom',
  'defaultHighlightStance',
  'defaultStance',
];
const SETTINGS_CONTAINER = new RegExp(`\\bpersisted\\s*(<.*?>)?\\s*\\(\\s*['"\`](${SETTING_KEYS.join('|')})['"\`]`);

describe('G4: no extension page or content script loads the settings store', () => {
  it('the worker loads it', () => {
    expect(appFiles).toContain(SETTINGS_STORE);
    expect([...reach('entrypoints/background.ts')]).toContain(SETTINGS_STORE);
  });

  it.each(['entrypoints/content.ts', 'entrypoints/sidepanel/main.tsx', 'entrypoints/options/main.tsx'])(
    '%s loads neither the settings store, the day counter nor a settings container',
    (entry) => {
      const reached = [...reach(entry)];
      expect(reached.filter((f) => f === SETTINGS_STORE || f === DAY_COUNTER)).toEqual([]);
      expect(reached.filter((f) => SETTINGS_CONTAINER.test(stripComments(read(f))))).toEqual([]);
    },
  );

  it('no module but the store keeps a settings container', () => {
    expect(appFiles.filter((f) => SETTINGS_CONTAINER.test(stripComments(read(f))))).toEqual([]);
  });
});
