import { redact, userRules } from '@ideacrafters/redact';
import { PII_RULES, presetRules } from '@ideacrafters/redact';
import { mapIdentifiers } from './css';
import { domainAllowed, type Settings } from './settings';

/** The settings the worker applies to everything it sends about a page. */
export type OutboundRules = Pick<Settings, 'domainAllow' | 'domainDeny' | 'redactPreset' | 'redactCustom'>;

/** User-facing text of a capture refused by the domain lists. */
export const CAPTURE_OFF = 'Capture is off for this site in Options.';

/**
 * A page whose host the domain lists refuse; nothing was sent. `kind`
 * survives extension messaging, like the API client errors. The message
 * is fixed: it never carries the URL, the lists or redaction text.
 */
export class CaptureOff extends Error {
  readonly kind = 'capture-off' as const;
  constructor() {
    super(CAPTURE_OFF);
    this.name = 'CaptureOff';
  }
}

/**
 * Why a tab is never captured: an incognito tab, a page on the configured
 * server, a page that is not http(s) or whose URL the browser withholds, a
 * content answer from another origin than the tab's, a tab closed before
 * the worker read it, or typed text over the size cap.
 */
export type RefusedReason = 'incognito' | 'server' | 'scheme' | 'origin' | 'gone' | 'size';

export const REFUSED_TEXT: Record<RefusedReason, string> = {
  incognito: 'Private windows are not captured.',
  server: 'Pages of your ctxt server are not captured.',
  scheme: 'This page cannot be captured.',
  origin: 'The page changed while it was read, so nothing was captured. Clip again.',
  gone: 'The tab was closed, so nothing was sent.',
  size: 'Too long to send. Shorten the text, note or hints.',
};

/**
 * A tab refused before anything was stored or sent. Matched by name: it
 * crosses RPC as plain data. The message is fixed per reason and never
 * carries the URL.
 */
export class CaptureRefused extends Error {
  override readonly name = 'CaptureRefused';
  constructor(readonly reason: RefusedReason) {
    super(REFUSED_TEXT[reason]);
  }
}

/** Host of an http(s) URL; empty for anything else, which no rule allows. */
function hostOf(url: string): string {
  try {
    const u = new URL(url);
    return u.protocol === 'http:' || u.protocol === 'https:' ? u.hostname : '';
  } catch {
    return '';
  }
}

/** Throws `CaptureOff` unless the domain lists allow the page at `url`. */
export function checkDomain(url: string, rules: OutboundRules): void {
  if (!domainAllowed(hostOf(url), rules.domainAllow, rules.domainDeny)) throw new CaptureOff();
}

/**
 * Whether the domain lists allow a link a capture carries (an item's
 * link): an http(s) link by its host, as a page; any other link names no
 * host the lists cover, and is never sent as a link.
 */
export function linkAllowed(link: string, rules: OutboundRules): boolean {
  const host = hostOf(link);
  return host === '' || domainAllowed(host, rules.domainAllow, rules.domainDeny);
}

/**
 * Text redaction per the settings: the preset's rules plus the user's
 * exact text, the identity when the preset is `off`.
 */
export function redactor(rules: OutboundRules): (text: string) => string {
  if (rules.redactPreset === 'off') return (text) => text;
  const all = [...presetRules(rules.redactPreset), ...userRules(rules.redactCustom)];
  return (text) => redact(text, all).text;
}

/**
 * Selector redaction per the settings: under `strict`, the personal-data
 * rules run on each identifier of the selector, read with its CSS escapes
 * undone, and a value they find gives way to its label (escaped, so the
 * selector stays well-formed). Other presets leave selectors alone: a
 * selector names a place on the page, not page text.
 */
export function selectorRedactor(rules: OutboundRules): (selector: string) => string {
  if (rules.redactPreset !== 'strict') return (selector) => selector;
  return (selector) => mapIdentifiers(selector, (ident) => redact(ident, PII_RULES).text);
}

/**
 * Redacts the named text and list fields of `body`; other fields pass as
 * they are. A text field `a.b` names text field `b` of object field `a`,
 * or of each object in array field `a`; either is copied, never changed
 * in place.
 */
export function redactFields<T extends object>(
  body: T,
  text: readonly string[],
  lists: readonly string[],
  r: (text: string) => string,
): T {
  const out = { ...body } as Record<string, unknown>;
  for (const path of text) {
    const [k, sub] = path.split('.', 2);
    if (sub === undefined) {
      if (typeof out[k] === 'string') out[k] = r(out[k] as string);
      continue;
    }
    const inner = out[k];
    const one = (v: unknown): unknown => {
      if (typeof v !== 'object' || v === null) return v;
      const copy = { ...(v as Record<string, unknown>) };
      if (typeof copy[sub] === 'string') copy[sub] = r(copy[sub] as string);
      return copy;
    };
    if (Array.isArray(inner)) out[k] = inner.map(one);
    else if (typeof inner === 'object' && inner !== null) out[k] = one(inner);
  }
  for (const k of lists) if (Array.isArray(out[k])) out[k] = (out[k] as unknown[]).map((v) => (typeof v === 'string' ? r(v) : v));
  return out as T;
}

/**
 * Text and list fields of a request body that hold page or user text; URLs
 * are not among them. A selection's text-quote anchor is page text too:
 * the server stores it as sent.
 */
export const REDACTED_TEXT = [
  'source_title',
  'title',
  'note',
  'inbox_note',
  'content',
  'selection',
  // Each element's text and heading; its selector names a place on the page, not page text
  // (Strict still clears personal data from it: `selectorRedactor`).
  'elements.content',
  'elements.heading',
  'anchor.exact',
  'anchor.prefix',
  'anchor.suffix',
  // An item's mapped fields; `fields.link` is a URL, checked, not redacted.
  'fields.title',
  'fields.authors',
  'fields.date',
  'fields.summary',
  // The list's detected query: search text from the list URL, stored as text.
  // The same text in `list.url` and `list.pages` is redacted in place there
  // (`redactQueryValues`, applied by `outboundCapture`).
  'list.query',
] as const;
export const REDACTED_LISTS = ['hints', 'mentions'] as const;
