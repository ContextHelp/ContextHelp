/**
 * Storage the content scripts can reach stays out of use (ADR-092 rules 10
 * and 27). Static checks over the non-test sources:
 *
 * - Nothing reads or writes `storage.local` or `storage.sync`: no call
 *   site is allowed. No new `persisted` store or day counter appears except
 *   the exact call sites listed here (each must match exactly once, so a
 *   stale entry fails too), and no counter-like store is kept outside the
 *   day counter module. The Exo helpers that bind `storage.local` are not
 *   used at all.
 * - No module an extension page or the content script loads opens the
 *   settings store or the day counters.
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

const shared = ['page-tools', 'redact'].map((name) => join(src, '..', '..', 'packages', name, 'src'));
const appFiles = [src, ...shared].flatMap(walk)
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

/** What touches the areas content scripts can reach, or adds a store outside review. */
const STORAGE_AREA_RULES: Rule[] = [
  { name: 'chrome-adapter', re: /\bcreateChromeStorageAdapter\s*\(\s*['"`](local|sync)['"`]\s*\)/g },
  { name: 'storage-area', re: /\bstorage\s*(\?\.|\.)\s*(local|sync)\b/g },
  { name: 'area-call', re: /\b(local|sync)\s*(\?\.|\.)\s*(get|set|remove|clear|getBytesInUse)\s*\(/g },
  { name: 'react-storage', re: /['"`]@exo\/adapter-react\/storage['"`]/g },
  { name: 'exo-resilience', re: /['"`]@exo\/storage\/resilience['"`]/g },
  { name: 'exo-local-binding', re: /\b(createSyncStorageAdapter|createSnapshotManager|createStorageDriversProvider)\b/g },
  // A call, not the function's own declaration.
  { name: 'day-counter', re: /(?<!\bfunction\s+)\bcreateDayCounter\s*\(/g },
  { name: 'persisted', re: /\bpersisted\s*(<.*?>)?\s*\(/g },
  // A rating preference keeps its choice in storage.sync unless given an adapter.
  { name: 'rating-preference', re: /\bratingPreference\s*\(/g },
  // A per-day spend counter kept anywhere but the day counter module.
  { name: 'counter-key', re: /\bpersisted\s*(<.*?>)?\s*\(\s*['"`][^'"`]*(count|limit)[^'"`]*['"`]/gi },
];

/** The rules that name `storage.local` or `storage.sync`: no entry may cover them. */
const AREA_RULES = ['chrome-adapter', 'storage-area', 'area-call'];

interface Allowed {
  file: string;
  /** Text the matching line must contain. */
  snippet: string;
  /** The storage-area rules this line is allowed to match, each exactly once. */
  covers: string[];
}

/** No `storage.local` or `storage.sync` call site; the reviewed stores. */
const ALLOWED: Allowed[] = [
  { file: 'worker/settings-store.ts', snippet: 'persisted<StoredSettings[K]>(', covers: ['persisted'] },
  { file: 'worker/settings-store.ts', snippet: 'persisted<SettingsMeta>(', covers: ['persisted'] },
  { file: 'worker/settings-store.ts', snippet: 'persisted<ReviewRecord>(', covers: ['persisted'] },
  { file: 'worker/settings-store.ts', snippet: 'ratingPreference({', covers: ['rating-preference'] },
  { file: 'models/day-counter.ts', snippet: 'persisted<DayRecord>(', covers: ['persisted'] },
  { file: 'models/day-counter.ts', snippet: 'persisted<DayLimitsMeta>(', covers: ['persisted'] },
  { file: 'models/day-counter.ts', snippet: 'createDayCounter({', covers: ['day-counter'] },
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

describe('no storage.local or storage.sync outside the listed call sites', () => {
  it('every hit is listed, and every listed site matches exactly once', () => {
    expect(judge(scanAll(STORAGE_AREA_RULES), ALLOWED)).toEqual({ offenders: [], stale: [] });
  });

  it('no entry allows storage.local or storage.sync', () => {
    expect(ALLOWED.filter((a) => a.covers.some((r) => AREA_RULES.includes(r)))).toEqual([]);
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
    ["await chrome.storage.local.get('state:captureDailyCounts');", 'storage-area'],
    ["await local.remove(['state:serverUrl']);", 'area-call'],
    ["const walks = createDayCounter({ key: 'walks', adapter });", 'day-counter'],
    ["const counter = persisted('walkCounts', {}, { adapter });", 'persisted'],
    ["const hosted = persisted<Spend>('hostedDailyLimit', {}, { adapter });", 'counter-key'],
    ["const style = ratingPreference({ id: 'stance', appearances, default: 'swatch' });", 'rating-preference'],
  ])('red: %s', (code, rule) => {
    const { offenders } = judge(scan('scratch.ts', code, STORAGE_AREA_RULES), ALLOWED);
    expect(offenders.join('\n')).toContain(`[${rule}]`);
  });

  it('a stale entry fails', () => {
    const { stale } = judge([], [{ file: 'x.ts', snippet: 'gone', covers: ['persisted'] }]);
    expect(stale).toHaveLength(1);
  });

  it('a comment is not a hit', () => {
    expect(scan('x.ts', '// chrome.storage.local.set(x)\n/* persisted("a") */', STORAGE_AREA_RULES)).toEqual([]);
  });
});

/** Value imports of relative modules; `import type` skipped. */
function valueImports(code: string): string[] {
  const out: string[] = [];
  const re = /^\s*(?:import|export)\s+(type\s+)?(?:[^'"`;]*?\sfrom\s+)?['"]((?:\.{1,2}|@ideacrafters)\/[^'"]+)['"]/gm;
  for (let m = re.exec(code); m; m = re.exec(code)) if (!m[1]) out.push(m[2]);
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
  'redactPreset',
  'redactCustom',
  'defaultHighlightStance',
  'defaultStance',
  'openIn',
  'reviewQueued',
];
const SETTINGS_CONTAINER = new RegExp(`\\bpersisted\\s*(<.*?>)?\\s*\\(\\s*['"\`](${SETTING_KEYS.join('|')})['"\`]`);

describe('no extension page or content script loads the settings store or the day counters', () => {
  it.each([SETTINGS_STORE, DAY_COUNTER])('the worker loads %s', (f) => {
    expect(appFiles).toContain(f);
    expect([...reach('entrypoints/background.ts')]).toContain(f);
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
