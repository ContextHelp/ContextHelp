import { DEFAULT_RULES, type RedactRule } from './rules';

export type { RedactRule, Scanner } from './rules';
export { DEFAULT_RULES } from './rules';

export interface RedactResult {
  text: string;
  /** Redacted regions per rule id; rules that did not fire are absent. */
  hits: Record<string, number>;
}

/** A region to replace: [start, end) in text and the rule whose replacement it gets. */
export interface Span {
  start: number;
  end: number;
  rule: string;
}

interface Hit {
  start: number;
  end: number;
  rule: number;
}

/**
 * Regions redact() replaces, in order. Same steps as kit core/redact,
 * which the server runs: every rule matches the original text; each
 * match is trimmed of leading and trailing newlines and dropped if empty
 * or implausible; overlapping or adjacent hits merge into one region,
 * which takes the rule of its earliest (then longest, then first-listed)
 * hit. parity.json is the shared check.
 */
export function spans(text: string, rules: readonly RedactRule[] = DEFAULT_RULES): Span[] {
  return regions(text, rules).map((g) => ({ start: g.start, end: g.end, rule: rules[g.rule].id }));
}

/** Replaces every region spans() finds with its rule's replacement. */
export function redact(text: string, rules: readonly RedactRule[] = DEFAULT_RULES): RedactResult {
  const counts: Record<string, number> = {};
  let out = '';
  let pos = 0;
  for (const g of regions(text, rules)) {
    const rule = rules[g.rule];
    out += text.slice(pos, g.start) + rule.replacement;
    counts[rule.id] = (counts[rule.id] ?? 0) + 1;
    pos = g.end;
  }
  return { text: out + text.slice(pos), hits: counts };
}

function regions(text: string, rules: readonly RedactRule[]): Hit[] {
  const hits: Hit[] = [];
  rules.forEach((rule, i) => {
    for (let [start, end] of candidates(text, rule)) {
      while (start < end && text[start] === '\n') start++;
      while (end > start && text[end - 1] === '\n') end--;
      if (start === end || (rule.plausible && !rule.plausible(text, start, end))) continue;
      hits.push({ start, end, rule: i });
    }
  });
  if (hits.length === 0) return [];

  hits.sort((a, b) => a.start - b.start || b.end - a.end || a.rule - b.rule);
  const merged: Hit[] = [{ ...hits[0] }];
  for (const h of hits.slice(1)) {
    const last = merged[merged.length - 1];
    if (h.start <= last.end) last.end = Math.max(last.end, h.end);
    else merged.push({ ...h });
  }
  return merged;
}

function* candidates(text: string, rule: RedactRule): Iterable<readonly [number, number]> {
  if (typeof rule.pattern === 'function') {
    yield* rule.pattern(text);
    return;
  }
  // matchAll needs the g flag and clones the regex, so lastIndex never leaks.
  const re = rule.pattern.global ? rule.pattern : new RegExp(rule.pattern.source, rule.pattern.flags + 'g');
  for (const m of text.matchAll(re)) yield [m.index, m.index + m[0].length];
}

export interface InvalidPattern {
  pattern: string;
  error: string;
}

export interface UserRules {
  rules: RedactRule[];
  invalid: InvalidPattern[];
}

/**
 * Compiles user patterns from options as `custom-<position>` rules
 * (1-based, so ids stay stable when an earlier entry is invalid).
 * Blank entries are skipped; patterns that fail to compile are skipped
 * and reported.
 */
export function userRules(patterns: readonly string[]): UserRules {
  const out: UserRules = { rules: [], invalid: [] };
  patterns.forEach((pattern, i) => {
    if (pattern.trim() === '') return;
    try {
      out.rules.push({ id: `custom-${i + 1}`, pattern: new RegExp(pattern, 'g'), replacement: '[REDACTED]' });
    } catch (err) {
      out.invalid.push({ pattern, error: err instanceof Error ? err.message : String(err) });
    }
  });
  return out;
}
