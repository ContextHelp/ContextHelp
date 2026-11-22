// Build environments. Pure and dependency-light: loaded by Node (native
// type stripping) from exo.config.ts, and by the unit tests. Keep this file
// to erasable TypeScript and explicit `.ts` import specifiers.
import { originMatchPattern } from '@exo/permissions';

export type EnvName = 'development' | 'staging' | 'production';
export type BrowserName = 'chrome' | 'firefox';

/** Everything the running extension needs to know about its build. */
export interface BuildInfo {
  env: EnvName;
  /** Name shown in the browser, e.g. `ctxt (dev)`. */
  displayName: string;
  /** Short label for in-UI badges; empty for production. */
  badge: string;
  /** Default server for this environment. */
  serverUrl: string;
  /** Whether the user may point the extension at any other origin. */
  customServer: boolean;
}

/** `BuildInfo` plus what only the manifest needs. */
export interface ResolvedEnv extends BuildInfo {
  /** Firefox `browser_specific_settings.gecko.id`. */
  geckoId: string;
}

interface EnvSpec {
  displayName: string;
  badge: string;
  /** Env var holding the server origin; `defaultServerUrl` applies when unset. */
  serverVar: string;
  defaultServerUrl?: string;
  /** Required http(s) scheme; development also allows plain http. */
  httpsOnly: boolean;
  customServer: boolean;
  geckoVar: string;
  defaultGeckoId?: string;
}

// Gecko ids must stay distinct per environment so builds install side by
// side. `.invalid` marks the development/staging defaults as placeholders;
// the production id is never guessed (CTXT_PROD_GECKO_ID is required).
export const ENVIRONMENTS: Record<EnvName, EnvSpec> = {
  development: {
    displayName: 'ctxt (dev)',
    badge: 'dev',
    serverVar: 'CTXT_DEV_URL',
    defaultServerUrl: 'http://127.0.0.1:8080',
    httpsOnly: false,
    customServer: true,
    geckoVar: 'CTXT_DEV_GECKO_ID',
    defaultGeckoId: 'ctxt-browser-dev@ctxt.invalid',
  },
  staging: {
    displayName: 'ctxt (staging)',
    badge: 'staging',
    serverVar: 'CTXT_STAGING_URL',
    httpsOnly: true,
    customServer: true,
    geckoVar: 'CTXT_STAGING_GECKO_ID',
    defaultGeckoId: 'ctxt-browser-staging@ctxt.invalid',
  },
  production: {
    displayName: 'ctxt',
    badge: '',
    serverVar: 'CTXT_PROD_URL',
    httpsOnly: true,
    customServer: false,
    geckoVar: 'CTXT_PROD_GECKO_ID',
  },
};

/** Broad optional hosts that back the "custom server" override. */
export const CUSTOM_SERVER_HOSTS: readonly string[] = ['https://*/*', 'http://*/*'];

type Vars = Record<string, string | undefined>;

const ALIASES: Record<string, EnvName> = {
  development: 'development',
  dev: 'development',
  staging: 'staging',
  stage: 'staging',
  production: 'production',
  prod: 'production',
};

/** `CTXT_ENV` to an environment name; unset or empty means development. */
export function parseEnvName(raw: string | undefined): EnvName {
  const v = (raw ?? '').trim().toLowerCase();
  if (v === '') return 'development';
  const name = ALIASES[v];
  if (!name) {
    throw new Error(`CTXT_ENV=${JSON.stringify(raw)}: want development, staging or production`);
  }
  return name;
}

function normalizeServerUrl(env: EnvName, spec: EnvSpec, raw: string): string {
  let u: URL;
  try {
    u = new URL(raw.trim());
  } catch {
    throw new Error(`${spec.serverVar}=${JSON.stringify(raw)}: not an absolute URL`);
  }
  if (u.protocol !== 'https:' && !(u.protocol === 'http:' && !spec.httpsOnly)) {
    throw new Error(
      `${spec.serverVar}: ${env} builds require ${spec.httpsOnly ? 'https' : 'http or https'}, got ${u.protocol.replace(':', '')}`,
    );
  }
  return raw.trim().replace(/\/+$/, '');
}

/**
 * Resolve an environment from build-time variables. Staging and production
 * have no default server: an unset variable fails the build rather than
 * shipping a guess.
 */
export function resolveEnv(env: EnvName, vars: Vars): ResolvedEnv {
  const spec = ENVIRONMENTS[env];
  const rawUrl = vars[spec.serverVar]?.trim() || spec.defaultServerUrl;
  if (!rawUrl) {
    throw new Error(`${spec.serverVar} is required for a ${env} build (the ${env} server URL)`);
  }
  const geckoId = vars[spec.geckoVar]?.trim() || spec.defaultGeckoId;
  if (!geckoId) {
    throw new Error(`${spec.geckoVar} is required for a ${env} build (the Firefox add-on id)`);
  }
  return {
    env,
    displayName: spec.displayName,
    badge: spec.badge,
    serverUrl: normalizeServerUrl(env, spec, rawUrl),
    customServer: spec.customServer,
    geckoId,
  };
}

/** Host match pattern for a server URL; Firefox match patterns carry no port. */
export function hostPattern(url: string, engine: BrowserName): string {
  return originMatchPattern(url, engine === 'firefox' ? { port: 'drop' } : undefined);
}

/**
 * Host access this environment declares. Required: only its own server.
 * Optional: the broad http(s) grant that backs "custom server", only where
 * the environment allows one (match patterns cannot name an origin that is
 * unknown at build time, so a scoped override is not possible).
 */
export function hostAccess(
  env: Pick<BuildInfo, 'serverUrl' | 'customServer'>,
  engine: BrowserName,
): { required: string[]; optional: string[] } {
  return {
    required: [hostPattern(env.serverUrl, engine)],
    optional: env.customServer ? [...CUSTOM_SERVER_HOSTS] : [],
  };
}

function originOf(url: string): string | null {
  try {
    const u = new URL(url.trim());
    return u.protocol === 'http:' || u.protocol === 'https:' ? u.origin : null;
  } catch {
    return null;
  }
}

/**
 * Whether the options page may save `url` in this build: any http(s) URL
 * where custom servers are allowed, otherwise the build's own origin only
 * (a different path on that origin is fine).
 */
export function isAllowedServer(
  url: string,
  env: Pick<BuildInfo, 'serverUrl' | 'customServer'>,
): boolean {
  const o = originOf(url);
  if (o === null) return false;
  return env.customServer || o === originOf(env.serverUrl);
}

/** The server to use: the saved one if this build allows it, else the default. */
export function effectiveServer(
  saved: string | undefined,
  env: Pick<BuildInfo, 'serverUrl' | 'customServer'>,
): string {
  const s = saved?.trim();
  return s && isAllowedServer(s, env) ? s : env.serverUrl;
}
