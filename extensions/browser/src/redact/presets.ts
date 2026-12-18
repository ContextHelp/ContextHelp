import { DEFAULT_RULES, type RedactRule } from './rules';

/**
 * How much the extension redacts before sending, from the most to none:
 *
 * - `strict`: `default` plus personal data (emails, phone numbers, IP
 *   addresses), with the server redaction library's own rules;
 * - `default`: every rule the server runs (keys, tokens, card numbers,
 *   US social security numbers) plus passwords;
 * - `minimal`: keys and tokens only;
 * - `off`: nothing.
 *
 * Listed in the order the options show them. Each step redacts at least
 * every character the one below it does: a preset only adds rules, and
 * overlapping regions merge into their union.
 */
export const REDACT_PRESETS = ['default', 'strict', 'minimal', 'off'] as const;
export type RedactPreset = (typeof REDACT_PRESETS)[number];

export function isRedactPreset(v: unknown): v is RedactPreset {
  return typeof v === 'string' && (REDACT_PRESETS as readonly string[]).includes(v);
}

/** The server rules that find keys and tokens: what `minimal` keeps. */
export const KEY_RULE_IDS: readonly string[] = ['aws-access-key', 'aws-secret-key', 'github-pat', 'openai-key', 'bearer-token'];

const isWordish = (c: number) => (c >= 48 && c <= 57) || (c >= 65 && c <= 90) || (c >= 97 && c <= 122);

/** A name that says the value after it is a password or secret, then `:`, `=` or `:=`. */
const PASSWORD_NAME = /(?:client_secret|secret_key|password|passphrase|passwd|secret|pass|pwd)["']?[\t ]*(?::=?|=)[\t ]*["']?/gi;
/** Shorter values are too often words ("password: none"). */
const PASSWORD_MIN = 6;
/** What ends a value: whitespace, quotes, and the separators of lists and query strings. */
const ends = (c: number) =>
  c === 32 || c === 9 || c === 10 || c === 13 || c === 12 || c === 11 || c === 34 || c === 39 || c === 96 || c === 44 || c === 59 || c === 38 || c === 60 || c === 62;

/**
 * The values of password assignments (`password: x`, `db_pass="x"`,
 * `client_secret=x`): the value only, the name stays. The name must not
 * follow a letter or digit (`bypass=` is no password). Linear: the name
 * pattern has no nested quantifier and each value is read once.
 */
export function* passwordValues(text: string): Generator<readonly [number, number]> {
  const re = new RegExp(PASSWORD_NAME.source, PASSWORD_NAME.flags);
  let m: RegExpExecArray | null;
  while ((m = re.exec(text)) !== null) {
    if (m.index > 0 && isWordish(text.charCodeAt(m.index - 1))) {
      re.lastIndex = m.index + 1;
      continue;
    }
    const start = m.index + m[0].length;
    let end = start;
    while (end < text.length && !ends(text.charCodeAt(end))) end++;
    if (end - start >= PASSWORD_MIN) {
      yield [start, end];
      re.lastIndex = end;
    } else {
      re.lastIndex = Math.max(start, m.index + 1);
    }
  }
}

export const PASSWORD_RULE: RedactRule = { id: 'password', pattern: passwordValues, replacement: '[PASSWORD_REDACTED]' };

const isLocal = (c: number) => isWordish(c) || c === 46 || c === 95 || c === 37 || c === 43 || c === 45; // . _ % + -
const isDomain = (c: number) => isWordish(c) || c === 46 || c === 45; // . -
const isLetter = (c: number) => (c >= 65 && c <= 90) || (c >= 97 && c <= 122);

/**
 * Matches of the library's email pattern
 * `([a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,})` as RE2 finds them,
 * without its backtracking (quadratic in JavaScript on long runs). For
 * each `@`: the local part reaches left as far as its characters go (not
 * before the previous match); the domain reaches right, and the match
 * ends after the letters of its last dot that has two or more letters
 * after it and a domain character before it. Each character is read a
 * bounded number of times.
 */
export function* emailCandidates(text: string): Generator<readonly [number, number]> {
  let floor = 0;
  for (let at = text.indexOf('@'); at >= 0; at = text.indexOf('@', at + 1)) {
    if (at < floor) continue;
    let start = at;
    while (start > floor && isLocal(text.charCodeAt(start - 1))) start--;
    if (start === at) continue;
    let right = at + 1;
    while (right < text.length && isDomain(text.charCodeAt(right))) right++;
    let end = -1;
    for (let k = right - 3; k >= at + 2; k--) {
      if (text.charCodeAt(k) !== 46 || !isLetter(text.charCodeAt(k + 1)) || !isLetter(text.charCodeAt(k + 2))) continue;
      end = k + 3;
      while (end < right && isLetter(text.charCodeAt(end))) end++;
      break;
    }
    if (end < 0) continue;
    yield [start, end];
    floor = end;
  }
}

const HEX = '[0-9a-fA-F]{1,4}';
const OCTET = '(?:25[0-5]|2[0-4]\\d|1\\d\\d|[1-9]?\\d)';
/** A dotted IPv4 address, as the ipv4 rule matches it. */
const IPV4 = `(?:${OCTET}\\.){3}${OCTET}`;

/**
 * An IPv6 address, full or compressed, matched whole. A full address with
 * an IPv4 tail first (six groups, then the dotted quad: the prefix is
 * replaced with it), then a full address, then one alternative per number
 * of groups before `::`, each taking every group after it, then `::` at
 * the end, then `::` at the start. The library's pattern matches the same
 * addresses whole; it also takes a zone id (`%eth0`) into the match,
 * where this one leaves it (testdata/pii.json pins both results).
 */
function ipv6Pattern(): RegExp {
  const middle = [1, 2, 3, 4, 5, 6].map((n) => `\\b(?:${HEX}:){${n}}(?::${HEX}){1,${7 - n}}\\b`);
  const alts = [
    `\\b(?:${HEX}:){6}${IPV4}\\b`,
    `\\b${HEX}(?::${HEX}){7}\\b`,
    ...middle,
    `\\b(?:${HEX}:){1,7}:(?![0-9a-fA-F:])`,
    `(?<![0-9A-Za-z_:])::${HEX}(?::${HEX}){0,6}\\b`,
  ];
  return new RegExp(alts.join('|'), 'g');
}

/**
 * The personal-data rules `strict` adds: the server redaction library's
 * Presidio rules for emails, phone numbers and IP addresses, with its ids
 * and labels (testdata/pii.json pins them on both sides). The email
 * pattern is a scanner (see `emailCandidates`); IPv6 is matched whole
 * (see `ipv6Pattern`); the others are bounded and kept as written, RE2's
 * `\s` spelled out as its ASCII class (JavaScript's also matches `\v`
 * and Unicode spaces).
 */
export const PII_RULES: readonly RedactRule[] = [
  { id: 'email', pattern: emailCandidates, replacement: '<EMAIL>' },
  { id: 'phone-e164', pattern: /\+[1-9]\d{6,14}/g, replacement: '<PHONE>' },
  { id: 'phone-us', pattern: /(?:\+?1[\t\n\f\r .\-]?)?\(?\d{3}\)?[\t\n\f\r .\-]\d{3}[\t\n\f\r .\-]\d{4}/g, replacement: '<PHONE>' },
  {
    id: 'ipv4',
    pattern: /\b(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\b/g,
    replacement: '<IP>',
  },
  { id: 'ipv6', pattern: ipv6Pattern(), replacement: '<IP>' },
];

const KEY_RULES = DEFAULT_RULES.filter((r) => KEY_RULE_IDS.includes(r.id));
const DEFAULT_SET: readonly RedactRule[] = [...DEFAULT_RULES, PASSWORD_RULE];
const BY_PRESET: Record<RedactPreset, readonly RedactRule[]> = {
  strict: [...DEFAULT_SET, ...PII_RULES],
  default: DEFAULT_SET,
  minimal: KEY_RULES,
  off: [],
};

/** The built-in rules of `preset`; the user's exact text comes after them. */
export function presetRules(preset: RedactPreset): readonly RedactRule[] {
  return BY_PRESET[preset];
}

const RANK: Record<RedactPreset, number> = { off: 0, minimal: 1, default: 2, strict: 3 };

/** The preset of the two that redacts more. */
export function strongest(a: RedactPreset, b: RedactPreset): RedactPreset {
  return RANK[a] >= RANK[b] ? a : b;
}
