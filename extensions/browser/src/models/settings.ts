import { checkServerUrl, isLoopbackHost } from '../env/server-url';
import { utf8Bytes } from './selection-draft';
import { isStanceValue, type Stance } from './captures';
import { isOpenIn, type OpenIn } from '../open-in';
import { isStanceStyle, type StanceStyle } from '../ui/stance';
import { isRedactPreset, type RedactPreset } from '@ideacrafters/redact';

/**
 * The options-page settings besides the server and instance name. The worker keeps
 * them, with those two, in its own database, out of reach of pages and
 * content scripts (src/worker/settings-store.ts). The API token is not a
 * setting: the worker keeps it in its own database, bound to the server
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
  /** How much is redacted before sending (presets.ts in @ideacrafters/redact); `off` sends text as it is. */
  redactPreset: RedactPreset;
  /** Exact text to redact, matched literally (userRules in @ideacrafters/redact); applied unless the preset is `off`. */
  redactCustom: string[];
  /** Stance a new highlight starts with; null = none. */
  defaultHighlightStance: Stance | null;
  /** Stance page, element and note captures start with; null = none. */
  defaultStance: Stance | null;
  /** Where ctxt opens: the side panel, or a window. */
  openIn: OpenIn;
  /**
   * After a server change, captures queued for the old server wait in
   * Recent until confirmed (on), or are sent to the new server (off).
   */
  reviewQueued: boolean;
}

export const SETTINGS_DEFAULTS: Readonly<Settings> = Object.freeze({
  defaultProfile: '',
  defaultPipeline: '',
  domainAllow: [],
  domainDeny: [],
  lookupsEnabled: false,
  redactPreset: 'default',
  redactCustom: [],
  defaultHighlightStance: 'neutral',
  defaultStance: null,
  openIn: 'panel',
  reviewQueued: true,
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

/** Every setting the worker stores, the server and instance name included. */
export interface StoredSettings extends Settings {
  instanceName: string;
  serverUrl: string;
}

/** The stored settings, in the order pages show them. */
export const SETTING_FIELDS = [
  'instanceName',
  'serverUrl',
  'defaultProfile',
  'defaultPipeline',
  'domainAllow',
  'domainDeny',
  'lookupsEnabled',
  'redactPreset',
  'redactCustom',
  'defaultHighlightStance',
  'defaultStance',
  'openIn',
  'reviewQueued',
] as const satisfies readonly (keyof StoredSettings)[];

/** Size and count limits, the same for a page's patch and for a stored value. */
export const SETTINGS_CAPS = Object.freeze({
  serverUrl: 2048,
  instanceName: 64,
  name: 128,
  domains: 500,
  domain: 255,
  redactEntries: 100,
  redactEntry: 256,
  redactBytes: 16 * 1024,
});

const CONTROL = /[\u0000-\u001f\u007f]/;

/**
 * Why the worker could not read a setting: `invalid` (stored value fails the
 * check), `unreadable` (the database did not answer), `lost` (absent: never
 * saved, or the browser dropped the database).
 */
export type FieldCause = 'invalid' | 'unreadable' | 'lost';

/** A setting as pages see it: the value only when the worker could read it; no default otherwise. */
export type FieldView<T> = { status: 'ok'; value: T } | { status: FieldCause };

/** The fixed text for a setting the worker cannot read, where a page says so. */
export const UNAVAILABLE_TEXT = {
  domainLists: 'Domain lists unreadable: captures and lookups are off. Save the domain lists again in options.',
  serverUrl: 'Server setting unreadable, re-save in options.',
  redaction: 'Redaction settings unreadable: Default redaction is on. Save redaction in options to restore your choice and list.',
  defaultProfile: 'Default profile setting unreadable, re-save in options.',
  defaultPipeline: 'Default pipeline setting unreadable, re-save in options.',
  /** The server changed twice while one request read the settings. */
  serverChanged: 'The server setting changed while this was being sent. Try again.',
} as const;

/** The settings whose failure refuses a request. */
export type RefusingField = 'domainAllow' | 'domainDeny' | 'serverUrl' | 'defaultProfile' | 'defaultPipeline';

function unavailableText(field: RefusingField, changed: boolean): string {
  if (changed) return UNAVAILABLE_TEXT.serverChanged;
  return field === 'domainAllow' || field === 'domainDeny' ? UNAVAILABLE_TEXT.domainLists : UNAVAILABLE_TEXT[field];
}

/**
 * Refused because a setting the request depends on could not be read (or,
 * with `changed`, the server changed twice during the read). Nothing was
 * sent. `kind` survives extension messaging; the message is fixed.
 */
export class SettingsUnavailable extends Error {
  readonly kind = 'settings-unavailable' as const;
  constructor(
    readonly field: RefusingField,
    changed = false,
  ) {
    super(unavailableText(field, changed));
    this.name = 'SettingsUnavailable';
  }
}

/** A settings change from a page; every field optional. */
export interface SettingsFieldsPatch extends Partial<Settings> {
  instanceName?: string;
  serverUrl?: string;
  /** Write-only; checked for type, never repeated in a reason. */
  token?: string;
  /**
   * How stance pickers draw each stance. Not one of the settings fields: the
   * worker keeps it as the rating control's preference, in the same database.
   */
  stanceStyle?: StanceStyle;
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
  const C = SETTINGS_CAPS;

  if (patch.serverUrl !== undefined) {
    if (typeof patch.serverUrl !== 'string') return bad('serverUrl', 'not text');
    if (patch.serverUrl.length > C.serverUrl) return bad('serverUrl', `longer than ${C.serverUrl} characters`);
    const checked = checkServerUrl(patch.serverUrl);
    if (!checked.ok) return bad('serverUrl', checked.reason);
    out.serverUrl = checked.url;
  }
  if (patch.instanceName !== undefined) {
    const v = patch.instanceName;
    if (typeof v !== 'string') return bad('instanceName', 'not text');
    const t = v.trim();
    if (t === '') return bad('instanceName', 'empty');
    if (t.length > C.instanceName) return bad('instanceName', `longer than ${C.instanceName} characters`);
    if (CONTROL.test(t)) return bad('instanceName', 'contains a control character');
    out.instanceName = t;
  }
  if (patch.token !== undefined) {
    if (typeof patch.token !== 'string') return bad('token', 'not text');
    out.token = patch.token;
  }
  for (const field of ['defaultProfile', 'defaultPipeline'] as const) {
    const v = patch[field];
    if (v === undefined) continue;
    if (typeof v !== 'string') return bad(field, 'not text');
    const t = v.trim();
    if (t.length > C.name) return bad(field, `longer than ${C.name} characters`);
    if (CONTROL.test(t)) return bad(field, 'contains a control character');
    out[field] = t;
  }
  for (const field of ['lookupsEnabled', 'reviewQueued'] as const) {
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
      return bad(field, `"${wrong.trim().slice(0, 80)}" is not a domain: use example.com or *.example.com`);
    }
    const list = dedupe(v.map(normalizeHost));
    if (list.length > C.domains) return bad(field, `more than ${C.domains} domains`);
    if (list.some((e) => e.length > C.domain)) return bad(field, `a domain longer than ${C.domain} characters`);
    out[field] = list;
  }
  if (patch.redactPreset !== undefined) {
    if (!isRedactPreset(patch.redactPreset)) return bad('redactPreset', 'not a redaction preset');
    out.redactPreset = patch.redactPreset;
  }
  if (patch.redactCustom !== undefined) {
    const v = patch.redactCustom;
    if (!Array.isArray(v) || v.some((e) => typeof e !== 'string')) return bad('redactCustom', 'not a list of text');
    const list = dedupe(v);
    if (list.length > C.redactEntries) return bad('redactCustom', `more than ${C.redactEntries} entries`);
    if (list.some((e) => e.length > C.redactEntry)) return bad('redactCustom', `an entry longer than ${C.redactEntry} characters`);
    if (utf8Bytes(list.join('')) > C.redactBytes) return bad('redactCustom', 'more than 16 KiB of text in all');
    out.redactCustom = list;
  }
  for (const field of ['defaultHighlightStance', 'defaultStance'] as const) {
    const v = patch[field];
    if (v === undefined) continue;
    if (v !== null && !isStanceValue(v)) return bad(field, 'not a stance');
    out[field] = v;
  }
  if (patch.openIn !== undefined) {
    if (!isOpenIn(patch.openIn)) return bad('openIn', 'not side panel or window');
    out.openIn = patch.openIn;
  }
  if (patch.stanceStyle !== undefined) {
    if (!isStanceStyle(patch.stanceStyle)) return bad('stanceStyle', 'not a stance style');
    out.stanceStyle = patch.stanceStyle;
  }
  return { ok: true, patch: out };
}

/**
 * Whether `value` is a valid stored value for `field`: it passes the patch
 * check and is already in the form the check gives (stored values are
 * always saved normalized). Used for the stored-value schemas.
 */
export function checkStoredSetting(field: keyof StoredSettings, value: unknown): boolean {
  const r = checkSettingsPatch({ [field]: value } as SettingsFieldsPatch);
  return r.ok && field in r.patch && JSON.stringify(r.patch[field]) === JSON.stringify(value);
}
