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
