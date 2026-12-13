// Build environments. Pure and dependency-light: loaded by Node (native
// type stripping) from exo.config.ts, and by the unit tests. Keep this file
// to erasable TypeScript and explicit `.ts` import specifiers.
import { originMatchPattern, type OriginTarget } from '@exo/permissions';
import { checkServerUrl } from './server-url.ts';

export type ModeName = 'development' | 'staging' | 'production';

/** Everything the running extension needs to know about its build. */
export interface BuildInfo {
  mode: ModeName;
  /** Short label for in-UI badges; empty for production. */
  badge: string;
  /** Default server for this mode; the user may change it in options. */
  serverUrl: string;
}

/** `BuildInfo` plus what only the manifest needs. */
export interface ResolvedMode extends BuildInfo {
  /** Name shown in the browser, e.g. `ctxt (dev)`. */
  displayName: string;
}

interface ModeSpec {
  displayName: string;
  badge: string;
}

// Modes change names and the default server only. Display names stay
// distinct per mode so builds install side by side.
export const MODES: Record<ModeName, ModeSpec> = {
  development: { displayName: 'ctxt (dev)', badge: 'dev' },
  staging: { displayName: 'ctxt (staging)', badge: 'staging' },
  production: { displayName: 'ctxt', badge: '' },
};

/** The default server URL, read by the bundle too (`EXO_PUBLIC_*` reaches it). */
export const SERVER_URL_VAR = 'EXO_PUBLIC_CTXT_SERVER_URL';

type Vars = Record<string, string | undefined>;

/** `--mode` value to a known mode; this project ships exactly three. */
export function parseMode(raw: string): ModeName {
  if (raw === 'development' || raw === 'staging' || raw === 'production') return raw;
  throw new Error(`--mode ${JSON.stringify(raw)}: want development, staging or production`);
}

/**
 * Resolve a mode from build-time variables. No mode has a built-in default
 * server: an unset variable fails the build rather than shipping a guess
 * (the development default lives in the committed `.env.development`).
 */
export function resolveMode(mode: ModeName, vars: Vars): ResolvedMode {
  const spec = MODES[mode];
  const raw = vars[SERVER_URL_VAR]?.trim();
  if (!raw) {
    throw new Error(`${SERVER_URL_VAR} is required for a ${mode} build (the default server URL)`);
  }
  const r = checkServerUrl(raw);
  if (!r.ok) throw new Error(`${SERVER_URL_VAR}=${JSON.stringify(raw)}: ${r.reason}`);
  return { mode, displayName: spec.displayName, badge: spec.badge, serverUrl: r.url };
}

/**
 * Host match pattern for a server URL on a build target. Chrome keeps a
 * non-default port; Firefox match patterns carry none, so its pattern
 * covers every port on the host.
 */
export function hostPattern(url: string, target: OriginTarget): string {
  return originMatchPattern(url, { target });
}
