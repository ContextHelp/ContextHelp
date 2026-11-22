// Node-only: the variables for a mode, for exo.config.ts. exo hands a config
// function only the mode, not the `.env*` files it loads for the bundle, so
// read them here with the same precedence (lowest to highest): `.env`,
// `.env.local`, `.env.<mode>`, `.env.<mode>.local`, then the process env.
// Keeps the manifest and the bundle agreeing on one server URL.
import fs from 'node:fs';
import path from 'node:path';
import { parseEnv } from 'node:util';

export function loadVars(root: string, mode: string): Record<string, string | undefined> {
  const vars: Record<string, string | undefined> = {};
  for (const name of ['.env', '.env.local', `.env.${mode}`, `.env.${mode}.local`]) {
    try {
      Object.assign(vars, parseEnv(fs.readFileSync(path.join(root, name), 'utf8')));
    } catch {
      // absent file
    }
  }
  return Object.assign(vars, process.env);
}
