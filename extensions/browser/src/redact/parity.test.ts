import { redact, spans } from './redact';
import { DEFAULT_RULES } from './rules';

declare const __dirname: string;
declare const require: (id: string) => unknown;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, enc: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

// Shared with the server: internal/ambient/redact reads the same file and
// must produce the same spans and output from its default rules.
interface Fixture {
  rules: { id: string; replacement: string }[];
  cases: { name: string; input: string; output: string; spans: { rule: string; text: string }[] }[];
}
const fixture = JSON.parse(readFileSync(join(__dirname, 'testdata', 'parity.json'), 'utf8')) as Fixture;

describe('shared redaction fixture', () => {
  it('lists the default rules in order with their replacements', () => {
    expect(DEFAULT_RULES.map(({ id, replacement }) => ({ id, replacement }))).toEqual(fixture.rules);
  });

  it('fires every default rule at least once', () => {
    const fired = new Set(fixture.cases.flatMap((c) => c.spans.map((s) => s.rule)));
    expect(DEFAULT_RULES.filter((r) => !fired.has(r.id)).map((r) => r.id)).toEqual([]);
  });

  describe.each(fixture.cases)('$name', ({ input, output, spans: want }) => {
    it('finds the same spans', () => {
      expect(spans(input).map((s) => ({ rule: s.rule, text: input.slice(s.start, s.end) }))).toEqual(want);
    });

    it('produces the same output and hit counts', () => {
      const hits: Record<string, number> = {};
      for (const s of want) hits[s.rule] = (hits[s.rule] ?? 0) + 1;
      expect(redact(input)).toEqual({ text: output, hits });
    });
  });
});
