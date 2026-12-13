import { DEFAULT_RULES, type RedactRule } from './rules';

export type { RedactRule } from './rules';
export { DEFAULT_RULES } from './rules';

export interface RedactResult {
  text: string;
  /** Redacted regions per rule id; rules that did not fire are absent. */
  hits: Record<string, number>;
}

interface Hit {
  start: number;
  end: number;
  rule: number;
}

/**
 * Replaces every rule match in text. Same semantics as the server's
 * redactor: all rules match against the original text, overlapping or
 * adjacent hits merge into one region, and a region takes the
 * replacement of its earliest (then longest, then first-listed) hit.
 */
export function redact(text: string, rules: readonly RedactRule[] = DEFAULT_RULES): RedactResult {
  const hits: Hit[] = [];
  rules.forEach((rule, i) => {
    for (const m of text.matchAll(globalOf(rule.pattern))) {
      if (m[0].length > 0) hits.push({ start: m.index, end: m.index + m[0].length, rule: i });
    }
  });
  const counts: Record<string, number> = {};
  if (hits.length === 0) return { text, hits: counts };

  hits.sort((a, b) => a.start - b.start || b.end - a.end || a.rule - b.rule);
  const regions: Hit[] = [{ ...hits[0] }];
  for (const h of hits.slice(1)) {
    const last = regions[regions.length - 1];
    if (h.start <= last.end) last.end = Math.max(last.end, h.end);
    else regions.push({ ...h });
  }

  let out = '';
  let pos = 0;
  for (const g of regions) {
    const rule = rules[g.rule];
    out += text.slice(pos, g.start) + rule.replacement;
    counts[rule.id] = (counts[rule.id] ?? 0) + 1;
    pos = g.end;
  }
  return { text: out + text.slice(pos), hits: counts };
}

/** matchAll requires the g flag; it clones the regex, so lastIndex never leaks. */
function globalOf(re: RegExp): RegExp {
  return re.global ? re : new RegExp(re.source, re.flags + 'g');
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
