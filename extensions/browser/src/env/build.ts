// The mode this bundle was built for. `mode` and `env` are build-time
// literals (see exo.config.ts, which resolves the same values for the
// manifest).
import { env, mode, target } from '@exo/cli/env';
import type { OriginTarget } from '@exo/permissions';
import { MODES, type BuildInfo, type ModeName } from './definitions.ts';

declare module '@exo/cli/env' {
  interface ExoPublicEnv {
    EXO_PUBLIC_CTXT_SERVER_URL: string;
  }
}

const spec = MODES[mode as ModeName];

export const BUILD: BuildInfo = {
  mode: mode as ModeName,
  badge: spec.badge,
  serverUrl: env.EXO_PUBLIC_CTXT_SERVER_URL.replace(/\/+$/, ''),
};

/** The browser this bundle was built for; selects per-browser grant patterns. */
export const BROWSER: OriginTarget = target.browser;
