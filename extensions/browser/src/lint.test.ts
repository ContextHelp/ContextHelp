/**
 * The import boundary of the shared layers, enforced in the test suite so CI
 * fails on it: src/ui and src/data never import from src/entrypoints.
 */
export {};

declare const require: (id: string) => unknown;
declare const __dirname: string;
declare const process: { execPath: string };

const { spawnSync } = require('node:child_process') as {
  spawnSync(
    cmd: string,
    args: string[],
    opts: { cwd: string; input?: string; encoding: 'utf8' },
  ): { status: number | null; stdout: string; stderr: string };
};
const { join } = require('node:path') as { join(...p: string[]): string };

const root = join(__dirname, '..');
const eslint = join(root, 'node_modules', 'eslint', 'bin', 'eslint.js');

function lint(args: string[], input?: string) {
  return spawnSync(process.execPath, [eslint, ...args], { cwd: root, input, encoding: 'utf8' });
}

function lintAs(filename: string, code: string) {
  return lint(['--stdin', '--stdin-filename', filename], code);
}

const IMPORTS = [
  "import { App } from '../../entrypoints/sidepanel/App';",
  "import '../entrypoints/options/main';",
  "export { App } from '../../entrypoints/sidepanel/App';",
  "import type { X } from '../../entrypoints';",
];

describe('shared layer import boundary', () => {
  it.each(['src/ui/composites/Bad.tsx', 'src/data/bad.ts'])('rejects entrypoint imports in %s', (file) => {
    for (const code of IMPORTS) {
      const r = lintAs(file, code);
      expect({ code, status: r.status }).toEqual({ code, status: 1 });
      expect(r.stdout).toContain('no-restricted-imports');
    }
  });

  it('allows the same import from a page', () => {
    expect(lintAs('src/entrypoints/sidepanel/Other.tsx', IMPORTS[0]).status).toBe(0);
  });

  it('allows shared imports that only look alike', () => {
    expect(lintAs('src/ui/x.ts', "import { entrypointsOf } from '../routes/entrypoints-map';").status).toBe(0);
  });

  it.each([
    "import { knowledgeService } from '../services/knowledge';",
    "import { createApiClient } from '../../api/client';",
    "import { Navigator } from '../worker/navigate';",
    "import { App } from '../entrypoints/sidepanel/App';",
    'void fetch("/api/v1/objects");',
  ])('route components read data through hooks only: rejects %s', (code) => {
    const r = lintAs('src/routes/views/Bad.tsx', code);
    expect({ code, status: r.status }).toEqual({ code, status: 1 });
  });

  it('route components may use hooks, shared UI and route modules', () => {
    const code = "import { useObject } from '../../data/hooks';\nimport { Button } from '../../ui/primitives/button';";
    expect(lintAs('src/routes/views/Good.tsx', code).status).toBe(0);
  });

  it('src/ui, src/data and src/routes are clean', () => {
    const r = lint(['src/ui', 'src/data', 'src/routes']);
    expect(r.stdout + r.stderr).toBe('');
    expect(r.status).toBe(0);
  });
});
