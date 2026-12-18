/**
 * @jest-environment node
 */
// scripts/third-party-notices.mjs against fixture install trees in a temp
// dir: which packages it lists, which licence text it uses, when it fails.

declare const require: (id: string) => unknown;
declare const __dirname: string;
declare const process: { execPath: string };
const { spawnSync } = require('node:child_process') as {
  spawnSync(
    file: string,
    args: string[],
    opts: { encoding: 'utf8' },
  ): { status: number | null; stdout: string; stderr: string };
};
const fs = require('node:fs') as {
  mkdtempSync(prefix: string): string;
  mkdirSync(p: string, opts: { recursive: boolean }): void;
  writeFileSync(p: string, data: string): void;
  readFileSync(p: string, enc: 'utf8'): string;
  rmSync(p: string, opts: { recursive: boolean; force: boolean }): void;
};
const { tmpdir } = require('node:os') as { tmpdir(): string };
const { join, resolve } = require('node:path') as {
  join(...parts: string[]): string;
  resolve(...parts: string[]): string;
};

const SCRIPT = resolve(__dirname, '..', 'scripts', 'third-party-notices.mjs');

type Pkg = {
  name: string;
  version?: string;
  license?: string;
  author?: string | { name: string; email?: string };
  dependencies?: Record<string, string>;
  optionalDependencies?: Record<string, string>;
};

let root: string;

beforeEach(() => {
  root = fs.mkdtempSync(join(tmpdir(), 'notices-'));
  fs.writeFileSync(join(root, 'LICENSE'), 'OWN AGPL TEXT\n');
});

afterEach(() => {
  fs.rmSync(root, { recursive: true, force: true });
});

/** Install `pkg` under `<dir>/node_modules`, with a licence file unless null. */
function install(dir: string, pkg: Pkg, licenseText: string | null = `${pkg.name} LICENSE TEXT`): string {
  const pkgDir = join(dir, 'node_modules', ...pkg.name.split('/'));
  fs.mkdirSync(pkgDir, { recursive: true });
  fs.writeFileSync(join(pkgDir, 'package.json'), JSON.stringify({ version: '1.0.0', license: 'MIT', ...pkg }));
  if (licenseText !== null) fs.writeFileSync(join(pkgDir, 'LICENSE'), licenseText);
  return pkgDir;
}

function project(dependencies: Record<string, string>): void {
  fs.writeFileSync(join(root, 'package.json'), JSON.stringify({ name: 'fixture-ext', dependencies }));
}

function run() {
  return spawnSync(process.execPath, [SCRIPT, root], { encoding: 'utf8' });
}

function notices(): string {
  return fs.readFileSync(join(root, 'public', 'THIRD_PARTY_NOTICES.txt'), 'utf8');
}

describe('third-party notices', () => {
  it('copies the extension licence into public/', () => {
    project({});
    expect(run().status).toBe(0);
    expect(fs.readFileSync(join(root, 'public', 'LICENSE'), 'utf8')).toBe('OWN AGPL TEXT\n');
  });

  it('lists runtime deps and their dependencies with licence texts, skipping types and absent optionals', () => {
    project({ a: '1.0.0' });
    install(root, {
      name: 'a',
      dependencies: { b: '1', '@types/b': '1' },
      optionalDependencies: { 'not-installed': '1' },
    });
    const bDir = install(root, { name: 'b', version: '2.3.4', license: 'ISC', dependencies: { c: '1' } });
    install(bDir, { name: 'c', license: 'BSD-2-Clause' });
    install(root, { name: '@types/b' });

    const res = run();
    expect(res.stderr).toBe('third-party notices: 3 packages -> public/THIRD_PARTY_NOTICES.txt\n');
    expect(res.status).toBe(0);
    const text = notices();
    expect(text).toContain('- a 1.0.0 (MIT)');
    expect(text).toContain('- b 2.3.4 (ISC)');
    expect(text).toContain('- c 1.0.0 (BSD-2-Clause)');
    expect(text).toContain('b LICENSE TEXT');
    expect(text).toContain('c LICENSE TEXT');
    expect(text).not.toContain('@types/b');
    expect(text).not.toContain('not-installed');
  });

  it("carries the notices a package ships beside its licence (code it vendors from others)", () => {
    project({ a: '1.0.0', b: '1.0.0' });
    const aDir = install(root, { name: 'a' });
    fs.writeFileSync(join(aDir, 'THIRD_PARTY_NOTICES.md'), 'ICONS VENDORED FROM X, ISC TEXT');
    const bDir = install(root, { name: 'b', license: 'Apache-2.0' });
    fs.writeFileSync(join(bDir, 'NOTICE'), 'B NOTICE TEXT');
    fs.writeFileSync(join(bDir, 'README.md'), 'NOT A NOTICE');

    expect(run().status).toBe(0);
    const text = notices();
    const entry = (name: string) => text.slice(text.indexOf(`\n${name} 1.0.0\nLicense:`)).split('='.repeat(78))[1];
    expect(entry('a')).toContain('a LICENSE TEXT\n\nICONS VENDORED FROM X, ISC TEXT');
    expect(entry('b')).toContain('b LICENSE TEXT\n\nB NOTICE TEXT');
    expect(text).not.toContain('NOT A NOTICE');
  });

  it('lists each name@version once', () => {
    project({ a: '1', b: '1' });
    const aDir = install(root, { name: 'a', dependencies: { shared: '1' } });
    const bDir = install(root, { name: 'b', dependencies: { shared: '1' } });
    install(aDir, { name: 'shared' });
    install(bDir, { name: 'shared' });
    expect(run().status).toBe(0);
    expect(notices().match(/^- shared 1\.0\.0/gm)).toHaveLength(1);
  });

  it('lists @exo/cli and the substrate runtime it bundles, not its build tooling', () => {
    project({ '@exo/cli': '0.1.0' });
    const cliDir = install(root, { name: '@exo/cli', version: '0.1.0', dependencies: { wxt: '1', commander: '1' } });
    install(cliDir, { name: 'commander' });
    const wxtDir = install(cliDir, {
      name: 'wxt',
      dependencies: { vite: '1', '@wxt-dev/browser': '1', '@webext-core/match-patterns': '1' },
    });
    install(wxtDir, { name: 'vite' });
    install(wxtDir, { name: '@wxt-dev/browser' });
    install(wxtDir, { name: '@webext-core/match-patterns' });

    const res = run();
    expect(res.stderr).toBe('third-party notices: 4 packages -> public/THIRD_PARTY_NOTICES.txt\n');
    const text = notices();
    for (const name of ['@exo/cli', 'wxt', '@wxt-dev/browser', '@webext-core/match-patterns']) {
      expect(text).toContain(`- ${name} `);
    }
    expect(text).not.toContain('commander');
    expect(text).not.toContain('vite');
  });

  it('lists a dev dependency whose stylesheet a page imports, only when declared', () => {
    fs.writeFileSync(
      join(root, 'package.json'),
      JSON.stringify({ name: 'fixture-ext', dependencies: {}, devDependencies: { tailwindcss: '4', jest: '1' } }),
    );
    install(root, { name: 'tailwindcss', version: '4.3.5' });
    install(root, { name: 'jest' });

    expect(run().status).toBe(0);
    const text = notices();
    expect(text).toContain('- tailwindcss 4.3.5 (MIT)');
    expect(text).not.toContain('jest');
  });

  it('states the MIT text for an MIT package that ships no licence file, without contact details', () => {
    project({ bare: '1' });
    install(root, { name: 'bare', author: 'Jane Doe <jane@example.test> (https://example.test)' }, null);
    expect(run().status).toBe(0);
    const text = notices();
    expect(text).toContain('Copyright (c) Jane Doe\n');
    expect(text).toContain('Permission is hereby granted, free of charge');
    expect(text).not.toContain('jane@example.test');
  });

  it('marks reconstructed MIT text in the list and in the entry, and only there', () => {
    const MARK = 'licence text reconstructed from package.json (no LICENSE file shipped)';
    project({ bare: '1', shipped: '1' });
    install(root, { name: 'bare', author: 'Jane Doe' }, null);
    install(root, { name: 'shipped' });
    expect(run().status).toBe(0);
    const text = notices();
    expect(text).toContain(`- bare 1.0.0 (MIT): ${MARK}\n`);
    expect(text).toContain('- shipped 1.0.0 (MIT)\n');
    expect(text).toContain(`\nbare 1.0.0\nLicense: MIT\nNote: bare 1.0.0: ${MARK}\n`);
    expect(text.split(MARK)).toHaveLength(3);
  });

  it('names the package on every reconstructed-text marker line', () => {
    const MARK = 'licence text reconstructed from package.json';
    project({ bare: '1', '@scope/bare': '1' });
    install(root, { name: 'bare' }, null);
    install(root, { name: '@scope/bare', version: '2.0.0' }, null);
    expect(run().status).toBe(0);
    const marked = notices()
      .split('\n')
      .filter((line) => line.includes(MARK));
    expect(marked).toHaveLength(4);
    for (const line of marked) expect(line).toMatch(/(^| )(bare 1\.0\.0|@scope\/bare 2\.0\.0)\b/);
    expect(marked.filter((line) => line.includes('@scope/bare 2.0.0'))).toHaveLength(2);
  });

  it('keeps stdout empty so `zip --json` output stays JSON', () => {
    project({ a: '1' });
    install(root, { name: 'a' });
    const res = run();
    expect(res.status).toBe(0);
    expect(res.stdout).toBe('');
    expect(res.stderr).toContain('third-party notices: 1 packages');
  });

  it('fails on a non-MIT package that ships no licence file', () => {
    project({ bare: '1' });
    install(root, { name: 'bare', license: 'Apache-2.0' }, null);
    const res = run();
    expect(res.status).toBe(1);
    expect(res.stderr).toContain('bare@1.0.0 (Apache-2.0)');
  });

  it('fails when a runtime dependency is not installed', () => {
    project({ ghost: '1' });
    const res = run();
    expect(res.status).toBe(1);
    expect(res.stderr).toContain('ghost is not installed');
  });
});

export {};

describe('stylesheet packages', () => {
  /**
   * Bare package names a stylesheet pulls in through `@import`, `@plugin`
   * or a `url()` (a font file); relative paths and URLs skipped.
   */
  function stylesheetPackages(css: string): string[] {
    const out = new Set<string>();
    const src = css.replace(/\/\*[\s\S]*?\*\//g, '');
    for (const m of src.matchAll(/(?:@(?:import|plugin)\s+(?:url\(\s*)?|\burl\(\s*)['"]([^'"]+)['"]/g)) {
      const spec = m[1];
      if (/^(\.|\/|[a-z][a-z0-9+.-]*:)/i.test(spec)) continue;
      const parts = spec.split('/');
      out.add(spec.startsWith('@') ? parts.slice(0, 2).join('/') : parts[0]);
    }
    return [...out].sort();
  }

  it('reads bare packages from @import and @plugin lines, not local files', () => {
    const css = `/* @import 'commented-out'; */
@import 'tailwindcss' source(none);
@import "./tokens.css";
@import 'tw-animate-css/dist/x.css';
@plugin '@tailwindcss/typography';
@import url('https://example.test/x.css');
@font-face { src: url('@fontsource-variable/inter/files/a.woff2') format('woff2'); }
@font-face { src: url('./files/b.woff2'); }`;
    expect(stylesheetPackages(css)).toEqual(['@fontsource-variable/inter', '@tailwindcss/typography', 'tailwindcss', 'tw-animate-css']);
  });

  it.each([['ui/styles.css'], ['ui/theme.css'], ['ui/fonts.css'], ['content/card/card.css']])(
    'every package src/%s inlines is listed for the notices',
    (sheet) => {
      const { INLINED_STYLESHEETS } = require(SCRIPT) as { INLINED_STYLESHEETS: string[] };
      const used = stylesheetPackages(fs.readFileSync(resolve(__dirname, sheet), 'utf8'));
      if (sheet === 'ui/styles.css' || sheet === 'content/card/card.css') expect(used).toContain('tailwindcss');
      expect(used.filter((p) => !INLINED_STYLESHEETS.includes(p))).toEqual([]);
    },
  );
});
