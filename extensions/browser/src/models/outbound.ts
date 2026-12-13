import type { AnalyzeRequest } from '../api/types';
import { DEFAULT_RULES, redact, userRules } from '../redact/redact';
import { domainAllowed, type Settings } from './settings';

/** The settings the worker applies to everything it sends about a page. */
export type OutboundRules = Pick<Settings, 'domainAllow' | 'domainDeny' | 'redactEnabled' | 'redactCustom'>;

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
 * Text redaction per the settings: the bundled secret-shape rules plus
 * the user's exact text when on, the identity when off.
 */
export function redactor(rules: OutboundRules): (text: string) => string {
  if (!rules.redactEnabled) return (text) => text;
  const all = [...DEFAULT_RULES, ...userRules(rules.redactCustom)];
  return (text) => redact(text, all).text;
}

/** Redacts the named text and list fields of `body`; other fields pass as they are. */
export function redactFields<T extends object>(
  body: T,
  text: readonly string[],
  lists: readonly string[],
  r: (text: string) => string,
): T {
  const out = { ...body } as Record<string, unknown>;
  for (const k of text) if (typeof out[k] === 'string') out[k] = r(out[k] as string);
  for (const k of lists) if (Array.isArray(out[k])) out[k] = (out[k] as unknown[]).map((v) => (typeof v === 'string' ? r(v) : v));
  return out as T;
}

/** Text and list fields of a request body that hold page or user text; URLs are not among them. */
export const REDACTED_TEXT = ['source_title', 'title', 'note', 'inbox_note', 'content', 'selection'] as const;
export const REDACTED_LISTS = ['hints', 'mentions'] as const;

/**
 * An analyze request checked and redacted for sending: refused with
 * `CaptureOff` when the domain lists refuse its URL, then title, note,
 * hints and mentions redacted. `content` is the page URL here, so it is
 * checked, not redacted.
 */
export function outboundAnalyze(req: AnalyzeRequest, rules: OutboundRules): AnalyzeRequest {
  checkDomain(req.content, rules);
  const text = REDACTED_TEXT.filter((k) => k !== 'content');
  return redactFields(req, text, REDACTED_LISTS, redactor(rules));
}
