/** Finds candidate spans as [start, end) pairs, left to right, non-overlapping. */
export type Scanner = (text: string) => Iterable<readonly [number, number]>;

export interface RedactRule {
  id: string;
  /** A regex, or a scanner for a shape no backtracking-safe regex can express. */
  pattern: RegExp | Scanner;
  replacement: string;
  /** Drops a candidate that is not a real finding (kit's collect-step check). */
  plausible?: (text: string, start: number, end: number) => boolean;
}

/**
 * Port of the server's ambient default redaction rules
 * (internal/ambient/redact over kit core/redact). Ids, order and
 * replacements are verbatim; testdata/parity.json pins spans and output
 * on both sides. Rewrites for JavaScript's backtracking engine:
 *
 * - bearer-token: RE2's `\s` is ASCII `[\t\n\f\r ]`; JavaScript's also
 *   matches `\v` and Unicode spaces, so the class is spelled out.
 * - credit-card: Go's `\b(?:\d[ -]*?){13,16}\b` nests a quantifier, so it
 *   is a scanner with the same leftmost-first matches, plus kit's Luhn
 *   and token-boundary checks.
 */
export const DEFAULT_RULES: readonly RedactRule[] = [
  { id: 'aws-access-key', pattern: /AKIA[0-9A-Z]{16}/g, replacement: '[AWS_ACCESS_KEY_REDACTED]' },
  { id: 'aws-secret-key', pattern: /[A-Za-z0-9/+=]{40}/g, replacement: '[AWS_SECRET_REDACTED]' },
  { id: 'github-pat', pattern: /ghp_[A-Za-z0-9]{36,}/g, replacement: '[GITHUB_PAT_REDACTED]' },
  { id: 'openai-key', pattern: /sk-[A-Za-z0-9]{20,}/g, replacement: '[OPENAI_KEY_REDACTED]' },
  {
    id: 'bearer-token',
    pattern: /[Bb]earer[\t\n\f\r ]+[A-Za-z0-9._\-+/=]{20,}/g,
    replacement: 'Bearer [TOKEN_REDACTED]',
  },
  { id: 'ssn-us', pattern: /\b\d{3}-\d{2}-\d{4}\b/g, replacement: '[SSN_REDACTED]' },
  { id: 'credit-card', pattern: cardCandidates, replacement: '[CC_REDACTED]', plausible: plausibleCard },
];

const isDigit = (c: number) => c >= 48 && c <= 57;
const isAlnum = (c: number) => isDigit(c) || (c >= 65 && c <= 90) || (c >= 97 && c <= 122);
const isWord = (c: number) => isAlnum(c) || c === 95;
const isSep = (c: number) => c === 32 || c === 45;
const isHex = (c: number) => isDigit(c) || (c >= 65 && c <= 70) || (c >= 97 && c <= 102);

/**
 * Matches of `\b(?:\d[ -]*?){13,16}\b` as RE2 finds them: from a digit
 * after a word boundary, digits joined by any run of spaces or dashes.
 * Once 13 digits are in, the match ends at the first digit not followed
 * by a word character; only a directly adjacent digit extends it, up to
 * 16. Linear: each start looks at most 16 digits ahead.
 */
export function* cardCandidates(text: string): Generator<readonly [number, number]> {
  let p = 0;
  while (p < text.length) {
    const end = cardAt(text, p);
    if (end < 0) {
      p++;
      continue;
    }
    yield [p, end];
    p = end;
  }
}

function cardAt(s: string, p: number): number {
  if (!isDigit(s.charCodeAt(p)) || (p > 0 && isWord(s.charCodeAt(p - 1)))) return -1;
  let i = p;
  for (let n = 1; ; n++) {
    const next = i + 1;
    if (n >= 13) {
      if (next >= s.length || !isWord(s.charCodeAt(next))) return next;
      if (n === 16 || !isDigit(s.charCodeAt(next))) return -1;
      i = next;
      continue;
    }
    let j = next;
    while (j < s.length && isSep(s.charCodeAt(j))) j++;
    if (j >= s.length || !isDigit(s.charCodeAt(j))) return -1;
    i = j;
  }
}

/** kit's credit-card check: Luhn passes and the digits are not part of a larger token. */
export function plausibleCard(text: string, start: number, end: number): boolean {
  return luhnValid(text.slice(start, end)) && !insideToken(text, start, end);
}

/** At least 13 digits (separators ignored) passing the Luhn mod-10 check. */
function luhnValid(s: string): boolean {
  let sum = 0;
  let n = 0;
  for (let i = s.length - 1; i >= 0; i--) {
    const c = s.charCodeAt(i);
    if (!isDigit(c)) continue;
    let d = c - 48;
    if (n % 2 === 1 && (d *= 2) > 9) d -= 9;
    sum += d;
    n++;
  }
  return n >= 13 && sum % 10 === 0;
}

const UUID_LEN = 36;

/** An adjacent alphanumeric, or overlap with an 8-4-4-4-12 hex run. */
function insideToken(s: string, start: number, end: number): boolean {
  if (start > 0 && isAlnum(s.charCodeAt(start - 1))) return true;
  if (end < s.length && isAlnum(s.charCodeAt(end))) return true;
  for (let u = Math.max(0, start - (UUID_LEN - 1)); u < end && u + UUID_LEN <= s.length; u++) {
    if (uuidAt(s, u)) return true;
  }
  return false;
}

function uuidAt(s: string, i: number): boolean {
  for (let k = 0; k < UUID_LEN; k++) {
    const c = s.charCodeAt(i + k);
    const dash = k === 8 || k === 13 || k === 18 || k === 23;
    if (dash ? c !== 45 : !isHex(c)) return false;
  }
  return true;
}
