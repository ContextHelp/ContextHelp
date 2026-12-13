import { checkServerUrl, isLoopbackHost } from '../env/server-url';
import { isStanceValue, type Stance } from './captures';

/**
 * The FR-13 settings besides the server and instance name. Kept per key in
 * the local storage area (src/settings.ts). The API token is not a
 * setting: the worker keeps it in its session store, bound to the server
 * origin (src/worker/token.ts).
 */
export interface Settings {
  defaultProfile: string;
  defaultPipeline: string;
  /** Domains captures may come from; empty = every domain. */
  domainAllow: string[];
  /** Domains captures never come from; wins over `domainAllow`. `*.x` covers x too. */
  domainDeny: string[];
  /** Saved choice; in effect only for a local server (`lookupsAllowed`). */
  lookupsEnabled: boolean;
  redactEnabled: boolean;
  /** Exact text to redact, matched literally (src/redact userRules). */
  redactCustom: string[];
  /** Stance a new highlight starts with (FR-16); null = none. */
  defaultHighlightStance: Stance | null;
  /** Stance page, element and note captures start with; null = none. */
  defaultStance: Stance | null;
}

/** Storage key of `defaultHighlightStance`; the in-page card reads it too. */
export const HIGHLIGHT_STANCE_KEY = 'defaultHighlightStance';

export const SETTINGS_DEFAULTS: Readonly<Settings> = Object.freeze({
  defaultProfile: '',
  defaultPipeline: '',
  domainAllow: [],
  domainDeny: [],
  lookupsEnabled: false,
  redactEnabled: true,
  redactCustom: [],
  defaultHighlightStance: 'neutral',
  defaultStance: null,
});

/** Whether `serverUrl` points at this computer (loopback host); false if it does not parse. */
export function isLocalhost(serverUrl: string): boolean {
  try {
    return isLoopbackHost(new URL(serverUrl.trim()).hostname);
  } catch {
    return false;
  }
}

/** Lookups send the visited page's URL to the server: only to a local one. */
export function lookupsAllowed({ lookupsEnabled, serverUrl }: { lookupsEnabled: boolean; serverUrl: string }): boolean {
  return lookupsEnabled && isLocalhost(serverUrl);
}

function normalizeHost(host: string): string {
  return host.trim().toLowerCase().replace(/\.$/, '');
}

/**
 * `example.com` matches that host only. `*.example.com` matches any
 * subdomain; with `apex` (deny lists, which fail closed) the bare domain too.
 */
function matches(host: string, entry: string, apex: boolean): boolean {
  if (!entry.startsWith('*.')) return host === entry;
  return host.endsWith(entry.slice(1)) || (apex && host === entry.slice(2));
}

/**
 * Whether captures may come from `host`: deny wins, an empty allow list
 * allows every domain. Deny `*.example.com` covers example.com as well;
 * allow `*.example.com` covers its subdomains only.
 */
export function domainAllowed(host: string, allow: readonly string[], deny: readonly string[]): boolean {
  const h = normalizeHost(host);
  if (h === '') return false;
  if (deny.some((e) => matches(h, normalizeHost(e), true))) return false;
  return allow.length === 0 || allow.some((e) => matches(h, normalizeHost(e), false));
}

/** One entry per line: trimmed, blanks and repeats dropped. */
export function parseList(text: string): string[] {
  return dedupe(text.split(/\r?\n/));
}

function dedupe(items: readonly string[]): string[] {
  return [...new Set(items.map((s) => s.trim()).filter((s) => s !== ''))];
}

const DOMAIN_ENTRY = /^(\*\.)?[a-z0-9-]+(\.[a-z0-9-]+)*$/;

/** A settings change from a page; every field optional. */
export interface SettingsFieldsPatch extends Partial<Settings> {
  instanceName?: string;
  serverUrl?: string;
  /** Write-only; checked for type, never repeated in a reason. */
  token?: string;
}

export type SettingsPatchCheck =
  | { ok: true; patch: SettingsFieldsPatch }
  | { ok: false; field: keyof SettingsFieldsPatch; reason: string };

/**
 * Validate and normalize a patch. Used by the options page (to show the
 * reason) and by the worker (which refuses an invalid patch whole).
 */
export function checkSettingsPatch(patch: SettingsFieldsPatch): SettingsPatchCheck {
  const out: SettingsFieldsPatch = {};
  const bad = (field: keyof SettingsFieldsPatch, reason: string): SettingsPatchCheck => ({ ok: false, field, reason });

  if (patch.serverUrl !== undefined) {
    if (typeof patch.serverUrl !== 'string') return bad('serverUrl', 'not text');
    const checked = checkServerUrl(patch.serverUrl);
    if (!checked.ok) return bad('serverUrl', checked.reason);
    out.serverUrl = checked.url;
  }
  for (const field of ['instanceName', 'token'] as const) {
    const v = patch[field];
    if (v === undefined) continue;
    if (typeof v !== 'string') return bad(field, 'not text');
    out[field] = v;
  }
  for (const field of ['defaultProfile', 'defaultPipeline'] as const) {
    const v = patch[field];
    if (v === undefined) continue;
    if (typeof v !== 'string') return bad(field, 'not text');
    out[field] = v.trim();
  }
  for (const field of ['lookupsEnabled', 'redactEnabled'] as const) {
    const v = patch[field];
    if (v === undefined) continue;
    if (typeof v !== 'boolean') return bad(field, 'not on or off');
    out[field] = v;
  }
  for (const field of ['domainAllow', 'domainDeny'] as const) {
    const v = patch[field];
    if (v === undefined) continue;
    if (!Array.isArray(v) || v.some((e) => typeof e !== 'string')) return bad(field, 'not a list of domains');
    const wrong = v.find((e) => e.trim() !== '' && !DOMAIN_ENTRY.test(normalizeHost(e)));
    if (wrong !== undefined) {
      return bad(field, `"${wrong.trim()}" is not a domain: use example.com or *.example.com`);
    }
    out[field] = dedupe(v.map(normalizeHost));
  }
  if (patch.redactCustom !== undefined) {
    const v = patch.redactCustom;
    if (!Array.isArray(v) || v.some((e) => typeof e !== 'string')) return bad('redactCustom', 'not a list of text');
    out.redactCustom = dedupe(v);
  }
  for (const field of ['defaultHighlightStance', 'defaultStance'] as const) {
    const v = patch[field];
    if (v === undefined) continue;
    if (v !== null && !isStanceValue(v)) return bad(field, 'not a stance');
    out[field] = v;
  }
  return { ok: true, patch: out };
}
