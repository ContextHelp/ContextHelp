#!/usr/bin/env node
// Usage: node scripts/third-party-notices.mjs [root]
//
// Writes <root>/public/LICENSE (the extension's own licence) and
// <root>/public/THIRD_PARTY_NOTICES.txt (every package in the declared runtime
// tree plus the Exo substrate list and the CSS packages a page stylesheet
// inlines, with its licence text; not measured from
// the bundle). exo copies public/ into each target's
// output, so both files land at the root of every browser zip. root defaults
// to the extension directory.
//
// The bundled set is read from the installed tree: the runtime
// `dependencies` of package.json and everything they depend on, plus the
// substrate runtime that @exo/cli bundles into the entrypoints. @exo/cli's
// own dependencies are build tooling and are not followed, nor are @types/*.

import fs from 'node:fs';
import path from 'node:path';

// What @exo/cli bundles on top of itself: the substrate runtime its virtual
// entrypoint wrappers import, resolved from @exo/cli's scope, and the
// packages those modules import, resolved from the substrate's scope.
// Hand-kept mirror of SUBSTRATE_RUNTIME_SPECIFIERS in @exo/cli
// src/toolchain/aliases.ts (lines 18-23 at Exo commit e0f8bdd: wxt/browser,
// wxt/utils/content-script-context, wxt/utils/match-patterns, wxt/testing).
// wxt/browser imports @wxt-dev/browser; wxt/utils/match-patterns re-exports
// @webext-core/match-patterns; content-script-context imports only
// wxt/browser; wxt/testing is a test-time fake, never bundled. Recheck on every Exo or wxt bump (README,
// "Licence and notices"); exo exposes no module graph to measure it against.
const EXO_CLI = '@exo/cli';
const EXO_SUBSTRATE = 'wxt';
const EXO_SUBSTRATE_RUNTIME_DEPS = ['@wxt-dev/browser', '@webext-core/match-patterns'];

// Build-time packages whose CSS ships inside a page stylesheet:
// src/ui/styles.css imports 'tailwindcss', so its preflight and utilities land
// in every page that loads it, and src/ui/fonts.css names the two font
// packages' files, which ship with every page. Listed when declared in
// devDependencies. A test fails for any package those stylesheets @import,
// @plugin or url() that is missing here.
export const INLINED_STYLESHEETS = ['tailwindcss', '@fontsource-variable/inter', '@fontsource-variable/jetbrains-mono'];

const LICENSE_FILE = /^(licen[cs]e|copying)([.-].*)?$/i;
// Notices a package ships beside its licence: attributions for code it
// vendors from others (an Apache NOTICE, a third-party notices file).
const NOTICE_FILE = /^(notice|third[-_]party[-_]notices)([.-].*)?$/i;

// Marks an entry whose licence text is the MIT template filled from
// package.json, so a reviewer can tell it from text the package ships. Every
// line carrying it names the package, so a grep for it lists them all.
const RECONSTRUCTED = 'licence text reconstructed from package.json (no LICENSE file shipped)';

const MIT_TEXT = `Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.`;

/** Locate `name` from `fromDir` the way Node does: walk up node_modules. */
function findPackageDir(name, fromDir) {
  let dir = fs.realpathSync(fromDir);
  for (;;) {
    const candidate = path.join(dir, 'node_modules', name, 'package.json');
    if (fs.existsSync(candidate)) return fs.realpathSync(path.dirname(candidate));
    const parent = path.dirname(dir);
    if (parent === dir) return undefined;
    dir = parent;
  }
}

function readJson(file) {
  return JSON.parse(fs.readFileSync(file, 'utf8'));
}

function licenseOf(pkg) {
  if (typeof pkg.license === 'string') return pkg.license;
  if (pkg.license && typeof pkg.license.type === 'string') return pkg.license.type;
  if (Array.isArray(pkg.licenses)) return pkg.licenses.map((l) => l.type).join(' OR ');
  return 'UNKNOWN';
}

/** Author name without contact details, or the package's authors. */
function holderOf(pkg) {
  const author = typeof pkg.author === 'string' ? pkg.author : pkg.author?.name;
  const name = author?.replace(/\s*[<(].*$/, '').trim();
  return name || `the ${pkg.name} authors`;
}

/** The notices files the package in `dir` ships, sorted by name. */
function noticeTexts(dir) {
  return fs
    .readdirSync(dir)
    .filter((f) => NOTICE_FILE.test(f) && fs.statSync(path.join(dir, f)).isFile())
    .sort()
    .map((f) => fs.readFileSync(path.join(dir, f), 'utf8').trim());
}

/** Licence texts of the package in `dir`, and whether they were reconstructed. */
function licenseTexts(dir, pkg, license) {
  const files = fs
    .readdirSync(dir)
    .filter((f) => LICENSE_FILE.test(f) && fs.statSync(path.join(dir, f)).isFile())
    .sort();
  if (files.length > 0) {
    return { texts: files.map((f) => fs.readFileSync(path.join(dir, f), 'utf8').trim()), reconstructed: false };
  }
  // Some packages declare MIT but publish no licence file; MIT has no
  // variable text beyond the copyright line, so state it from package.json.
  if (license === 'MIT') {
    return { texts: [`MIT License\n\nCopyright (c) ${holderOf(pkg)}\n\n${MIT_TEXT}`], reconstructed: true };
  }
  return { texts: [], reconstructed: false };
}

/**
 * The packages bundled into the extension at `root`, sorted by name then
 * version. Throws when a dependency is not installed or ships no licence text.
 */
export function collectBundledPackages(root) {
  const rootPkg = readJson(path.join(root, 'package.json'));
  const seen = new Map();
  const queue = [];

  const visit = (name, fromDir, { follow = true, optional = false } = {}) => {
    // Type declarations never reach a bundle.
    if (name.startsWith('@types/')) return undefined;
    const dir = findPackageDir(name, fromDir);
    if (dir === undefined) {
      if (optional) return undefined;
      throw new Error(`third-party notices: ${name} is not installed (needed from ${fromDir})`);
    }
    if (!seen.has(dir)) {
      const pkg = readJson(path.join(dir, 'package.json'));
      const license = licenseOf(pkg);
      seen.set(dir, {
        name: pkg.name ?? name,
        version: pkg.version ?? '0.0.0',
        license,
        ...licenseTexts(dir, pkg, license),
        notices: noticeTexts(dir),
      });
      if (follow) queue.push({ dir, pkg });
    }
    return dir;
  };

  for (const name of Object.keys(rootPkg.dependencies ?? {})) {
    if (name !== EXO_CLI) {
      visit(name, root);
      continue;
    }
    const cliDir = visit(name, root, { follow: false });
    const substrateDir = visit(EXO_SUBSTRATE, cliDir, { follow: false });
    for (const dep of EXO_SUBSTRATE_RUNTIME_DEPS) visit(dep, substrateDir);
  }

  for (const name of INLINED_STYLESHEETS) {
    if (rootPkg.devDependencies?.[name] !== undefined) visit(name, root);
  }

  while (queue.length > 0) {
    const { dir, pkg } = queue.shift();
    for (const name of Object.keys(pkg.dependencies ?? {})) visit(name, dir);
    for (const name of Object.keys(pkg.optionalDependencies ?? {})) visit(name, dir, { optional: true });
  }

  // One entry per name@version, however many copies are installed.
  const packages = [...new Map([...seen.values()].map((p) => [`${p.name}@${p.version}`, p])).values()];
  const missing = packages.filter((p) => p.texts.length === 0).map((p) => `${p.name}@${p.version} (${p.license})`);
  if (missing.length > 0) {
    throw new Error(`third-party notices: no licence text for ${missing.join(', ')}`);
  }
  return packages.sort((a, b) => a.name.localeCompare(b.name) || a.version.localeCompare(b.version));
}

/** Render the notices file for `packages`. */
export function renderNotices(productName, packages) {
  const rule = '='.repeat(78);
  const lines = [
    `${productName} bundles the following third-party packages.`,
    'Each is listed with its version and declared licence, followed by its licence text and any notices it ships.',
    '',
  ];
  for (const p of packages) {
    lines.push(`- ${p.name} ${p.version} (${p.license})${p.reconstructed ? `: ${RECONSTRUCTED}` : ''}`);
  }
  for (const p of packages) {
    const head = [`${p.name} ${p.version}`, `License: ${p.license}`];
    if (p.reconstructed) head.push(`Note: ${p.name} ${p.version}: ${RECONSTRUCTED}`);
    lines.push('', rule, ...head, rule, '', [...p.texts, ...p.notices].join('\n\n'));
  }
  return `${lines.join('\n')}\n`;
}

/** Write LICENSE and THIRD_PARTY_NOTICES.txt into `<root>/public`. */
export function writeNotices(root) {
  const rootPkg = readJson(path.join(root, 'package.json'));
  const packages = collectBundledPackages(root);
  const out = path.join(root, 'public');
  fs.mkdirSync(out, { recursive: true });
  fs.copyFileSync(path.join(root, 'LICENSE'), path.join(out, 'LICENSE'));
  fs.writeFileSync(path.join(out, 'THIRD_PARTY_NOTICES.txt'), renderNotices(rootPkg.name, packages));
  return packages;
}

const self = process.argv[1] ? fs.realpathSync(process.argv[1]) : '';
if (path.basename(self) === 'third-party-notices.mjs') {
  const root = path.resolve(process.argv[2] ?? path.join(path.dirname(self), '..'));
  try {
    const packages = writeNotices(root);
    // stderr: `pnpm run zip --json` output must stay JSON.
    console.error(`third-party notices: ${packages.length} packages -> public/THIRD_PARTY_NOTICES.txt`);
  } catch (err) {
    console.error(err instanceof Error ? err.message : err);
    process.exit(1);
  }
}
