/**
 * Every module an in-page surface reaches through relative value imports,
 * from the non-test files of its own folder: what its stylesheet must scan.
 * Test-only.
 */
declare const require: (id: string) => unknown;

const fs = require('node:fs') as {
  readFileSync(p: string, e: 'utf8'): string;
  readdirSync(p: string): string[];
  existsSync(p: string): boolean;
};
const { dirname, join, resolve } = require('node:path') as {
  dirname(p: string): string;
  join(...p: string[]): string;
  resolve(...p: string[]): string;
};

/** A relative import resolved to its file. */
function fileOf(from: string, spec: string): string | null {
  const base = resolve(dirname(from), spec);
  for (const f of [base, `${base}.ts`, `${base}.tsx`, join(base, 'index.ts')]) {
    if (fs.existsSync(f) && /\.tsx?$/.test(f)) return f;
  }
  return null;
}

export function reachedModules(dir: string): string[] {
  const start = fs
    .readdirSync(dir)
    .filter((f) => /\.tsx?$/.test(f) && !/\.test\./.test(f))
    .map((f) => join(dir, f));
  const seen = new Set<string>();
  const todo = [...start];
  while (todo.length) {
    const f = todo.pop()!;
    if (seen.has(f)) continue;
    seen.add(f);
    const src = fs.readFileSync(f, 'utf8');
    for (const m of src.matchAll(/^import (?!type )[^;]*?from '(\.[^']+)'/gm)) {
      const next = fileOf(f, m[1]);
      if (next) todo.push(next);
    }
  }
  return [...seen];
}
