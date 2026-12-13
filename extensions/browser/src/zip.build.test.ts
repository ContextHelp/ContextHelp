/**
 * @jest-environment node
 */
// Runs the `zip:prod` script on a copy of the project in a temp dir and
// reads every archive it leaves in .exo/: each must carry the extension
// LICENSE and THIRD_PARTY_NOTICES.txt naming every bundled package, and no
// development JSX runtime, though the shell exports NODE_ENV=development.
// The script runs twice; every archive must come out byte-identical.
// Hermetic: fixture server URL, a throwaway HOME, no network; the copy keeps
// the build away from this tree's .exo/ and public/.

// Jest runs this on Node; the project types target the extension runtime
// (no Node typings), so the Node calls used here are typed locally.
declare const require: (id: string) => unknown;
declare const __dirname: string;
declare const process: { env: Record<string, string | undefined> };
type Bytes = {
  length: number;
  readUInt16LE(offset: number): number;
  readUInt32LE(offset: number): number;
  subarray(start: number, end?: number): Bytes;
  toString(enc: 'utf8', start?: number, end?: number): string;
};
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
  readdirSync(p: string): string[];
  readFileSync(p: string): Bytes;
  readFileSync(p: string, enc: 'utf8'): string;
  rmSync(p: string, opts: { recursive: boolean; force: boolean }): void;
  symlinkSync(target: string, p: string): void;
};
const { createHash } = require('node:crypto') as {
  createHash(alg: 'sha256'): { update(b: Bytes): { digest(enc: 'hex'): string } };
};
const { inflateRawSync } = require('node:zlib') as { inflateRawSync(b: Bytes): Bytes };
const { tmpdir } = require('node:os') as { tmpdir(): string };
const { basename, join, resolve } = require('node:path') as {
  basename(p: string): string;
  join(...parts: string[]): string;
  resolve(...parts: string[]): string;
};

const ROOT = resolve(__dirname, '..');
const SKIP = new Set(['node_modules', '.exo', 'test-results', 'playwright-report']);
// Generated into public/ by the build; a stale copy must not mask a miss.
const GENERATED = new Set(['LICENSE', 'THIRD_PARTY_NOTICES.txt']);
// React's development JSX runtime; the Release check in the README greps the same.
const DEV_JSX = /jsxDEV|jsx-dev-runtime/;

/** Entries of a zip archive in order, duplicates kept (stored or deflated). */
function readZip(file: string): [string, string][] {
  const buf = fs.readFileSync(file);
  let eocd = buf.length - 22;
  while (eocd >= 0 && buf.readUInt32LE(eocd) !== 0x06054b50) eocd--;
  if (eocd < 0) throw new Error(`${file}: not a zip archive`);
  const count = buf.readUInt16LE(eocd + 10);
  let at = buf.readUInt32LE(eocd + 16);
  const entries: [string, string][] = [];
  for (let i = 0; i < count; i++) {
    const method = buf.readUInt16LE(at + 10);
    const size = buf.readUInt32LE(at + 20);
    const nameLen = buf.readUInt16LE(at + 28);
    const extraLen = buf.readUInt16LE(at + 30);
    const commentLen = buf.readUInt16LE(at + 32);
    const local = buf.readUInt32LE(at + 42);
    const name = buf.toString('utf8', at + 46, at + 46 + nameLen);
    const start = local + 30 + buf.readUInt16LE(local + 26) + buf.readUInt16LE(local + 28);
    const raw = buf.subarray(start, start + size);
    entries.push([name, (method === 8 ? inflateRawSync(raw) : raw).toString('utf8')]);
    at += 46 + nameLen + extraLen + commentLen;
  }
  return entries;
}

let work: string;
let zips: Map<string, Map<string, string>>;
let names: Map<string, string[]>;
// sha256 of every archive in .exo/ (sources included) after each run.
let digests: [Map<string, string>, Map<string, string>];

beforeAll(() => {
  work = fs.mkdtempSync(join(tmpdir(), 'exo-zip-'));
  const home = fs.mkdtempSync(join(tmpdir(), 'exo-home-'));
  try {
    fs.cpSync(ROOT, work, {
      recursive: true,
      filter: (src) => {
        const rel = src.slice(ROOT.length + 1);
        if (rel === '') return true;
        if (SKIP.has(rel.split('/')[0])) return false;
        return !(rel.startsWith('public/') && GENERATED.has(basename(rel)));
      },
    });
    fs.symlinkSync(join(ROOT, 'node_modules'), join(work, 'node_modules'));
    const pkg = JSON.parse(fs.readFileSync(join(work, 'package.json'), 'utf8')) as { scripts: Record<string, string> };
    const zipProd = () => {
      execFileSync('/bin/sh', ['-c', pkg.scripts['zip:prod']], {
        cwd: work,
        stdio: 'pipe',
        env: {
          PATH: `${join(work, 'node_modules', '.bin')}:${process.env.PATH ?? ''}`,
          HOME: home,
          CI: '1',
          // A shell's NODE_ENV must not reach the bundle (README, Release).
          NODE_ENV: 'development',
          EXO_PUBLIC_CTXT_SERVER_URL: 'https://ctxt.example.test',
        },
      });
      const out = join(work, '.exo');
      return new Map(
        fs
          .readdirSync(out)
          .filter((f) => f.endsWith('.zip'))
          .map((f) => [f, createHash('sha256').update(fs.readFileSync(join(out, f))).digest('hex')] as const),
      );
    };
    digests = [zipProd(), zipProd()];
  } finally {
    fs.rmSync(home, { recursive: true, force: true });
  }
  const out = join(work, '.exo');
  const raw = fs
    .readdirSync(out)
    // The Firefox sources archive is checked separately (todo below): it is
    // not published in v1 and exo zip cannot add files to it yet.
    .filter((f) => f.endsWith('.zip') && !f.endsWith('-sources.zip'))
    .map((f) => [f, readZip(join(out, f))] as const);
  zips = new Map(raw.map(([f, entries]) => [f, new Map(entries)]));
  names = new Map(raw.map(([f, entries]) => [f, entries.map(([n]) => n)]));
}, 300_000);

afterAll(() => {
  fs.rmSync(work, { recursive: true, force: true });
});

describe('zip artifacts', () => {
  it('produces the chrome archive', () => {
    expect([...zips.keys()]).toContain('ctxt-browser-0.1.0-chrome.zip');
  });

  it('produces the firefox archive', () => {
    expect([...zips.keys()]).toContain('ctxt-browser-0.1.0-firefox.zip');
  });

  // No SOURCE_DATE_EPOCH in the env: same tree, same bytes, release after
  // release, so a published archive can be rebuilt and compared.
  it('are byte-identical across two zip runs of the same tree', () => {
    const [first, second] = digests;
    expect([...first.keys()].sort()).toEqual([...zips.keys(), 'ctxt-browser-0.1.0-sources.zip'].sort());
    expect([...second]).toEqual([...first]);
  });

  it('carry the extension LICENSE in every archive', () => {
    const license = fs.readFileSync(join(ROOT, 'LICENSE'), 'utf8');
    for (const [name, entries] of zips) {
      expect([name, entries.get('LICENSE')]).toEqual([name, license]);
    }
  });

  it('name every bundled package in THIRD_PARTY_NOTICES.txt of every archive', () => {
    const pkg = JSON.parse(fs.readFileSync(join(ROOT, 'package.json'), 'utf8')) as {
      dependencies: Record<string, string>;
    };
    // Runtime deps (all @exo/* included), the substrate runtime @exo/cli
    // bundles (every package the hand-kept substrate list names), transitive
    // deps such as react-dom's scheduler, and every package whose licence
    // text is reconstructed. Exo exposes no module graph, so this pins the
    // declared tree, not the measured bundle.
    const expected = [
      ...Object.keys(pkg.dependencies),
      'wxt',
      '@wxt-dev/browser',
      '@webext-core/match-patterns',
      'scheduler',
      'react-remove-scroll-bar',
    ];
    for (const [name, entries] of zips) {
      const notices = entries.get('THIRD_PARTY_NOTICES.txt');
      expect([name, typeof notices]).toEqual([name, 'string']);
      const listed = new Set([...(notices ?? '').matchAll(/^- (\S+) \S+ \(/gm)].map((m) => m[1]));
      expect(expected.filter((dep) => !listed.has(dep))).toEqual([]);
    }
  });

  // Our generator writes LICENSE into public/; exo then skips its own copy
  // of the same file, so one entry each, never a second notices .txt.
  it('carry exactly one LICENSE and one THIRD_PARTY_NOTICES.txt at the root', () => {
    for (const [name, list] of names) {
      const count = (f: string) => list.filter((n) => n === f).length;
      expect([name, count('LICENSE'), count('THIRD_PARTY_NOTICES.txt')]).toEqual([name, 1, 1]);
    }
  });

  // exo writes THIRD_PARTY_NOTICES from the modules that reached the
  // bundle. THIRD_PARTY_NOTICES.txt lists the declared tree, so it must name
  // every package exo measured; a miss means the declared walk lost one.
  it('name in THIRD_PARTY_NOTICES.txt every package exo measured in the bundle', () => {
    for (const [name, entries] of zips) {
      const measured = entries.get('THIRD_PARTY_NOTICES');
      expect([name, typeof measured]).toEqual([name, 'string']);
      const exo = [...(measured ?? '').matchAll(/^={72}\n(\S+)@(\S+)\n/gm)].map((m) => `${m[1]} ${m[2]}`);
      expect(exo.length).toBeGreaterThan(0);
      const listed = new Set(
        [...(entries.get('THIRD_PARTY_NOTICES.txt') ?? '').matchAll(/^- (\S+) (\S+) \(/gm)].map((m) => `${m[1]} ${m[2]}`),
      );
      expect([name, exo.filter((p) => !listed.has(p))]).toEqual([name, []]);
    }
  });

  // A Firefox build also gets a sources archive. Pending: exo zip offers no
  // way to add files to it, so LICENSE and THIRD_PARTY_NOTICES.txt cannot be
  // placed at its root yet.
  it.todo('carry LICENSE and THIRD_PARTY_NOTICES.txt in the sources archive (blocked: exo zip cannot add files to it)');

  it("bundle no development JSX runtime though the shell's NODE_ENV is development", () => {
    for (const [zip, entries] of zips) {
      const dev = [...entries]
        .filter(([n, body]) => n.endsWith('.js') && DEV_JSX.test(body))
        .map(([n]) => `${zip}:${n}`);
      expect(dev).toEqual([]);
    }
  });

  it('carry the Exo licence text for every @exo package', () => {
    for (const entries of zips.values()) {
      const notices = entries.get('THIRD_PARTY_NOTICES.txt') ?? '';
      const sections = notices.split(/^={78}$/m);
      const exo = sections.flatMap((s, i) => (/^\n@exo\/\S+ \S+\n/.test(s) ? [sections[i + 1]] : []));
      expect(exo.length).toBeGreaterThan(0);
      for (const text of exo) expect(text).toContain('Idea Crafters LLC');
    }
  });
});

export {};
