/**
 * @jest-environment node
 */
// Runs the `zip:prod` script on a copy of the project in a temp dir and
// reads every archive it leaves in .exo/: each must carry the extension
// LICENSE and one notices file, THIRD_PARTY_NOTICES.txt, naming every
// bundled package with its licence text, and no development JSX runtime,
// though the shell exports NODE_ENV=development. The script runs twice;
// every archive must come out byte-identical. A third run builds the copy
// with exo's own notices back on, for the packages exo measured.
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
  mkdirSync(p: string, opts: { recursive: boolean }): void;
  rmSync(p: string, opts: { recursive: boolean; force: boolean }): void;
  symlinkSync(target: string, p: string): void;
  writeFileSync(p: string, data: string): void;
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
// Make target reports written into .exo/ (see the repo Makefile).
const STALE_REPORTS = ['zip.json', 'check.json'];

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
// Entries of the Firefox sources archive, in order.
let sources: [string, string][];
// exo's THIRD_PARTY_NOTICES per browser, from the measuring build.
let measured: Map<string, string>;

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
    // Reports `make check-browser-ext` and `make zip-browser-ext` leave in
    // .exo/, exo's scratch root, before a later zip runs.
    fs.mkdirSync(join(work, '.exo'), { recursive: true });
    for (const report of STALE_REPORTS) fs.writeFileSync(join(work, '.exo', report), '[]\n');
    const pkg = JSON.parse(fs.readFileSync(join(work, 'package.json'), 'utf8')) as { scripts: Record<string, string> };
    const run = (script: string) => {
      execFileSync('/bin/sh', ['-c', pkg.scripts[script]], {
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
    };
    const zipProd = () => {
      run('zip:prod');
      const out = join(work, '.exo');
      return new Map(
        fs
          .readdirSync(out)
          .filter((f) => f.endsWith('.zip'))
          .map((f) => [f, createHash('sha256').update(fs.readFileSync(join(out, f))).digest('hex')] as const),
      );
    };
    digests = [zipProd(), zipProd()];
    const out = join(work, '.exo');
    const raw = fs
      .readdirSync(out)
      // The Firefox sources archive is checked on its own: it is not
      // published in v1.
      .filter((f) => f.endsWith('.zip') && !f.endsWith('-sources.zip'))
      .map((f) => [f, readZip(join(out, f))] as const);
    zips = new Map(raw.map(([f, entries]) => [f, new Map(entries)]));
    names = new Map(raw.map(([f, entries]) => [f, entries.map(([n]) => n)]));
    sources = readZip(join(out, 'ctxt-browser-0.1.0-sources.zip'));

    // The shipped config turns exo's notices off; this copy turns them back
    // on and builds, so each dist gets exo's THIRD_PARTY_NOTICES: the
    // packages that reached that bundle. The archives above are not touched.
    const config = join(work, 'exo.config.ts');
    fs.writeFileSync(config, fs.readFileSync(config, 'utf8').replace(/^ *notices: false,\n/m, ''));
    run('build:prod');
    measured = new Map(
      ['chrome', 'firefox'].map((b) => [b, fs.readFileSync(join(out, `dist-${b}-mv3`, 'THIRD_PARTY_NOTICES'), 'utf8')]),
    );
  } finally {
    fs.rmSync(home, { recursive: true, force: true });
  }
}, 400_000);

/** Package sections of a THIRD_PARTY_NOTICES.txt: `name version` -> head and licence text. */
function sectionsOf(notices: string): Map<string, { head: string; text: string }> {
  // Preamble and list, then a head and a licence text per package, each head
  // between two 78-character rules.
  const parts = notices.split(/^={78}$/m);
  const out = new Map<string, { head: string; text: string }>();
  for (let i = 1; i + 1 < parts.length; i += 2) {
    const head = parts[i].trim();
    out.set(head.split('\n')[0], { head, text: parts[i + 1].trim() });
  }
  return out;
}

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

  // Ours, from public/, is the one notices file: `notices: false` in
  // exo.config.ts keeps exo's THIRD_PARTY_NOTICES (and its own LICENSE copy)
  // out, so a reader finds one list, the complete one.
  it('carry exactly one LICENSE and one notices file, THIRD_PARTY_NOTICES.txt, at the root', () => {
    for (const [name, list] of names) {
      const root = list.filter((n) => !n.includes('/'));
      const notices = root.filter((n) => /notice/i.test(n));
      const licenses = root.filter((n) => /^(licen[cs]e|copying)/i.test(n));
      expect([name, licenses, notices]).toEqual([name, ['LICENSE'], ['THIRD_PARTY_NOTICES.txt']]);
      expect([name, list.includes('THIRD_PARTY_NOTICES')]).toEqual([name, false]);
    }
  });

  // exo's notices list the modules that reached each bundle (measured by
  // the build above). THIRD_PARTY_NOTICES.txt lists the declared tree, so it
  // must name every package exo measured, with its licence text; a miss
  // means the declared walk lost one.
  it('name in THIRD_PARTY_NOTICES.txt, with licence text, every package exo measured in the bundle', () => {
    for (const [name, entries] of zips) {
      const browser = /-(chrome|firefox)\.zip$/.exec(name)?.[1] ?? '';
      const exo = [...(measured.get(browser) ?? '').matchAll(/^={72}\n(\S+)@(\S+)\n/gm)].map((m) => `${m[1]} ${m[2]}`);
      expect([name, exo.length > 0]).toEqual([name, true]);
      const ours = sectionsOf(entries.get('THIRD_PARTY_NOTICES.txt') ?? '');
      expect([name, exo.filter((p) => !ours.has(p))]).toEqual([name, []]);
      expect([name, exo.filter((p) => ours.get(p)?.text === '')]).toEqual([name, []]);
    }
  });

  // A package that ships no licence file gets the MIT text from its
  // package.json, and both its list line and its head name that reason.
  it('give every package in THIRD_PARTY_NOTICES.txt its licence text, reconstructed ones with the reason', () => {
    const reason = 'licence text reconstructed from package.json (no LICENSE file shipped)';
    for (const [name, entries] of zips) {
      const notices = entries.get('THIRD_PARTY_NOTICES.txt') ?? '';
      const listed = [...notices.matchAll(/^- (\S+) (\S+) \(.*?\)(: .*)?$/gm)];
      const ours = sectionsOf(notices);
      expect([name, listed.length > 0, ours.size]).toEqual([name, true, listed.length]);
      for (const [, pkg, version, why] of listed) {
        const section = ours.get(`${pkg} ${version}`);
        expect([name, pkg, (section?.text ?? '') !== '']).toEqual([name, pkg, true]);
        if (why === undefined) continue;
        expect([name, pkg, why]).toEqual([name, pkg, `: ${reason}`]);
        expect([name, pkg, section?.head.includes(`Note: ${pkg} ${version}: ${reason}`)]).toEqual([name, pkg, true]);
      }
    }
  });

  // The Firefox sources archive (not published in v1): what exo archives
  // for a store reviewer to rebuild from (src/ minus tests, public/,
  // package.json, exo.config.ts, pnpm-workspace.yaml, tsconfig.json, the
  // README) plus the project LICENSE; nothing built and none of the make
  // reports left in .exo/.
  it('carry only the rebuild set and non-test src/ files in the sources archive', () => {
    const files = sources.map(([n]) => n);
    expect([...new Set(files.map((n) => n.split('/')[0]))].sort()).toEqual([
      'LICENSE',
      'README.md',
      'exo.config.ts',
      'package.json',
      'pnpm-workspace.yaml',
      'public',
      'src',
      'tsconfig.json',
    ]);
    expect(files.filter((n) => /\.(test|spec)\.[cm]?[jt]sx?$/.test(n))).toEqual([]);
    expect(files.filter((n) => STALE_REPORTS.includes(basename(n)))).toEqual([]);
    expect(files).toContain('src/entrypoints/background.ts');
  });

  // exo archives the project license whatever the notices setting; with
  // `notices: false` it stages no notices file, and ours lives in public/,
  // which is not source, so the archive has no notices file to duplicate.
  it('carry the AGPL extension LICENSE once and no notices file in the sources archive', () => {
    const license = fs.readFileSync(join(ROOT, 'LICENSE'), 'utf8');
    expect(license).toContain('GNU AFFERO GENERAL PUBLIC LICENSE');
    const root = sources.filter(([n]) => !n.includes('/'));
    expect(root.filter(([n]) => /^(licen[cs]e|copying)/i.test(n))).toEqual([['LICENSE', license]]);
    expect(root.filter(([n]) => /notice/i.test(n)).map(([n]) => n)).toEqual([]);
  });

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
