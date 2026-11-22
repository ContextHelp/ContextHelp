// Build environments. Pure and dependency-light: loaded by Node (native
// type stripping) from exo.config.ts, and by the unit tests. Keep this file
// to erasable TypeScript and explicit `.ts` import specifiers.
import { originMatchPattern } from '@exo/permissions';

export type ModeName = 'development' | 'staging' | 'production';
export type BrowserName = 'chrome' | 'firefox';

/** Everything the running extension needs to know about its build. */
export interface BuildInfo {
  mode: ModeName;
  /** Short label for in-UI badges; empty for production. */
  badge: string;
  /** Default server for this mode. */
  serverUrl: string;
  /** Whether the user may point the extension at any other origin. */
  customServer: boolean;
}

/** `BuildInfo` plus what only the manifest needs. */
export interface ResolvedMode extends BuildInfo {
  /** Name shown in the browser, e.g. `ctxt (dev)`. */
  displayName: string;
  /** Firefox `browser_specific_settings.gecko.id`. */
  geckoId: string;
}

interface ModeSpec {
  displayName: string;
  badge: string;
  /** Required http(s) scheme; development also allows plain http. */
  httpsOnly: boolean;
  customServer: boolean;
  defaultGeckoId?: string;
}

// Gecko ids must stay distinct per mode so builds install side by side.
// `.invalid` marks the development/staging defaults as placeholders; the
// production id is never guessed (CTXT_GECKO_ID is required).
export const MODES: Record<ModeName, ModeSpec> = {
  development: {
    displayName: 'ctxt (dev)',
    badge: 'dev',
    httpsOnly: false,
    customServer: true,
    defaultGeckoId: 'ctxt-browser-dev@ctxt.invalid',
  },
  staging: {
    displayName: 'ctxt (staging)',
    badge: 'staging',
    httpsOnly: true,
    customServer: true,
    defaultGeckoId: 'ctxt-browser-staging@ctxt.invalid',
  },
  production: {
    displayName: 'ctxt',
    badge: '',
    httpsOnly: true,
    customServer: false,
  },
};

/** The server origin, read by the bundle too (`EXO_PUBLIC_*` reaches it). */
export const SERVER_URL_VAR = 'EXO_PUBLIC_CTXT_SERVER_URL';
/** Firefox add-on id; manifest-only, so a plain (non-public) variable. */
export const GECKO_ID_VAR = 'CTXT_GECKO_ID';

/** Broad optional hosts that back the "custom server" override. */
export const CUSTOM_SERVER_HOSTS: readonly string[] = ['https://*/*', 'http://*/*'];

type Vars = Record<string, string | undefined>;

/** `--mode` value to a known mode; this project ships exactly three. */
export function parseMode(raw: string): ModeName {
  if (raw === 'development' || raw === 'staging' || raw === 'production') return raw;
  throw new Error(`--mode ${JSON.stringify(raw)}: want development, staging or production`);
}

function normalizeServerUrl(mode: ModeName, spec: ModeSpec, raw: string): string {
  let u: URL;
  try {
    u = new URL(raw.trim());
  } catch {
    throw new Error(`${SERVER_URL_VAR}=${JSON.stringify(raw)}: not an absolute URL`);
  }
  if (u.protocol !== 'https:' && !(u.protocol === 'http:' && !spec.httpsOnly)) {
    throw new Error(
      `${SERVER_URL_VAR}: ${mode} builds require ${spec.httpsOnly ? 'https' : 'http or https'}, got ${u.protocol.replace(':', '')}`,
    );
  }
  return raw.trim().replace(/\/+$/, '');
}

/**
 * Resolve a mode from build-time variables. No mode has a built-in server:
 * an unset variable fails the build rather than shipping a guess (the
 * development default lives in the committed `.env.development`).
 */
export function resolveMode(mode: ModeName, vars: Vars): ResolvedMode {
  const spec = MODES[mode];
  const rawUrl = vars[SERVER_URL_VAR]?.trim();
  if (!rawUrl) {
    throw new Error(`${SERVER_URL_VAR} is required for a ${mode} build (the ${mode} server URL)`);
  }
  const geckoId = vars[GECKO_ID_VAR]?.trim() || spec.defaultGeckoId;
  if (!geckoId) {
    throw new Error(`${GECKO_ID_VAR} is required for a ${mode} build (the Firefox add-on id)`);
  }
  return {
    mode,
    displayName: spec.displayName,
    badge: spec.badge,
    serverUrl: normalizeServerUrl(mode, spec, rawUrl),
    customServer: spec.customServer,
    geckoId,
  };
}

/** Host match pattern for a server URL; Firefox match patterns carry no port. */
export function hostPattern(url: string, engine: BrowserName): string {
  return originMatchPattern(url, engine === 'firefox' ? { port: 'drop' } : undefined);
}

/**
 * Host access this mode declares. Required: only its own server.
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
