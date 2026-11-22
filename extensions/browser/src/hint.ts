/** `@ns.name` with at least one dot-separated segment after the first. */
export const MENTION_RE = /^@[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)+$/;

export function isValidMention(token: string): boolean {
  return MENTION_RE.test(token);
}

export interface ParsedHint {
  hints: string[];
  mentions: string[];
  /** `@tokens` that failed validation; they are sent as plain hints. */
  invalid: string[];
}

/**
 * Same rules as the CLI: split on commas and whitespace; `#x` is hint `x`;
 * a valid `@a.b` is a mention; anything else is a plain hint. Extension:
 * a leading backslash escapes the `@` (`\\@foo` is the literal hint `@foo`,
 * never a mention, no warning). The server stores hints verbatim and only
 * reads mentions from the `mentions` field, so no encoding is needed.
 */
export function parseHint(text: string): ParsedHint {
  const out: ParsedHint = { hints: [], mentions: [], invalid: [] };
  for (const token of text.split(/[\s,]+/)) {
    if (!token) continue;
    if (token.startsWith('\\@')) {
      out.hints.push(token.slice(1));
    } else if (token.startsWith('#')) {
      const tag = token.slice(1);
      if (tag) out.hints.push(tag);
    } else if (token.startsWith('@')) {
      if (isValidMention(token)) {
        out.mentions.push(token);
      } else {
        out.invalid.push(token);
        out.hints.push(token);
      }
    } else {
      out.hints.push(token);
    }
  }
  return out;
}

export interface ActiveToken {
  sigil: '@' | '#';
  /** Text typed after the sigil. */
  query: string;
  /** Index of the sigil in the input. */
  start: number;
  /** Caret position (end of the token). */
  end: number;
}

/** The `@foo` / `#foo` token ending at the caret, if any. */
export function activeToken(text: string, caret: number): ActiveToken | null {
  const m = /(^|[\s,])([@#])([^\s,]*)$/.exec(text.slice(0, caret));
  if (!m) return null;
  const sigil = m[2] as '@' | '#';
  return { sigil, query: m[3], start: caret - m[3].length - 1, end: caret };
}

/** Replace the active token with `insert` (plus a trailing space). */
export function applySuggestion(
  text: string,
  token: ActiveToken,
  insert: string,
): { text: string; caret: number } {
  const tail = text.slice(token.end);
  const sep = tail.startsWith(' ') ? '' : ' ';
  const next = `${text.slice(0, token.start)}${insert}${sep}${tail}`;
  return { text: next, caret: token.start + insert.length + 1 };
}

/** Entity slug (`project/foo` or `project.foo`) to a mention (`@project.foo`). */
export function slugToMention(slug: string): string {
  return `@${slug.replace(/^@/, '').replace(/\//g, '.')}`;
}

/**
 * `@tokens` that are invalid and already committed. A token is committed once
 * a separator follows it, the field is blurred, or the caller forces it
 * (submit). While focused, the token the caret is in or at the end of is still
 * being typed and is skipped.
 */
export function committedInvalidMentions(
  text: string,
  opts: { caret: number; focused: boolean; force?: boolean },
): string[] {
  const out: string[] = [];
  for (const m of text.matchAll(/[^\s,]+/g)) {
    const tok = m[0];
    if (!tok.startsWith('@') || tok.startsWith('\\@') || isValidMention(tok)) continue;
    const start = m.index ?? 0;
    const end = start + tok.length;
    const typing = opts.focused && !opts.force && opts.caret >= start && opts.caret <= end;
    if (!typing) out.push(tok);
  }
  return out;
}

/** Mention text as typed after `@`: `project/fo` is compared as `project.fo`. */
export function normalizeQuery(sigil: '@' | '#', query: string): string {
  return sigil === '@' ? query.replace(/\//g, '.') : query;
}

export interface RankInput {
  /** Text after the sigil, e.g. `project.foo` or `bar`. */
  text: string;
  count?: number;
  title?: string;
}

/**
 * Exact-prefix matches first (shortest, then higher count, then title/text),
 * then the rest (count, then title/text). Prefix test is case-insensitive.
 */
export function rank<T extends RankInput>(items: T[], query: string): T[] {
  const q = query.toLowerCase();
  const tier = (i: T) => (i.text.toLowerCase().startsWith(q) ? 0 : 1);
  return [...items].sort((a, b) => {
    const ta = tier(a);
    const tb = tier(b);
    if (ta !== tb) return ta - tb;
    if (ta === 0 && a.text.length !== b.text.length) return a.text.length - b.text.length;
    const ca = a.count ?? 0;
    const cb = b.count ?? 0;
    if (ca !== cb) return cb - ca;
    return (a.title ?? a.text).localeCompare(b.title ?? b.text);
  });
}

/**
 * Remaining characters of `suggestion` (with sigil) to show as ghost text, only
 * when the typed fragment is a case-exact prefix; otherwise null.
 */
export function ghostRemainder(token: ActiveToken, suggestion: string): string | null {
  if (!token.query || suggestion[0] !== token.sigil) return null;
  const typed = normalizeQuery(token.sigil, token.query);
  const full = suggestion.slice(1);
  if (full.length <= typed.length || !full.startsWith(typed)) return null;
  return full.slice(typed.length);
}
