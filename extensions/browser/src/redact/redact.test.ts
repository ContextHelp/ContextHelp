import { redact, spans, userRules } from './redact';
import { DEFAULT_RULES, type RedactRule } from './rules';

// Fixtures are assembled at runtime so secret scanners do not flag this file.
const rep = (s: string, n: number) => s.repeat(n);
const AWS_ACCESS = 'AKIA' + 'IOSFODNN7EXAMPLE';
const AWS_SECRET = ['wJalrXUtn', 'FEMI/K7MD', 'ENG/bPxRfiCY', 'EXAMPLEKEY'].join('');
const GITHUB_PAT = 'ghp_' + 'abcdefghijklmnopqrstuvwxyz0123456789';
const OPENAI_KEY = 'sk-' + 'abcdefghij0123456789KLMN';
const BEARER = 'eyJhbGciOiJIUzI1' + 'NiJ9.payload.sig';
const SSN = '123-45-' + '6789';
const CARD = '4111 1111 ' + '1111 1111';

interface Case {
  id: string;
  secret: string;
  replacement: string;
  near: string;
}

const CASES: Case[] = [
  { id: 'aws-access-key', secret: AWS_ACCESS, replacement: '[AWS_ACCESS_KEY_REDACTED]', near: 'AKIA' + 'IOSFODNN7EXAMP' },
  { id: 'aws-secret-key', secret: AWS_SECRET, replacement: '[AWS_SECRET_REDACTED]', near: AWS_SECRET.slice(1) },
  { id: 'github-pat', secret: GITHUB_PAT, replacement: '[GITHUB_PAT_REDACTED]', near: GITHUB_PAT.slice(0, -1) },
  { id: 'openai-key', secret: OPENAI_KEY, replacement: '[OPENAI_KEY_REDACTED]', near: 'sk-' + 'abcdefghij012345678' },
  { id: 'bearer-token', secret: 'Bearer ' + BEARER, replacement: 'Bearer [TOKEN_REDACTED]', near: 'Bearer short.token' },
  { id: 'ssn-us', secret: SSN, replacement: '[SSN_REDACTED]', near: SSN + '0' },
  { id: 'credit-card', secret: CARD, replacement: '[CC_REDACTED]', near: '4111 1111 1111' },
];

describe('DEFAULT_RULES', () => {
  it('ports the seven Go rules in order with verbatim ids and replacements', () => {
    expect(DEFAULT_RULES.map((r) => [r.id, r.replacement])).toEqual([
      ['aws-access-key', '[AWS_ACCESS_KEY_REDACTED]'],
      ['aws-secret-key', '[AWS_SECRET_REDACTED]'],
      ['github-pat', '[GITHUB_PAT_REDACTED]'],
      ['openai-key', '[OPENAI_KEY_REDACTED]'],
      ['bearer-token', 'Bearer [TOKEN_REDACTED]'],
      ['ssn-us', '[SSN_REDACTED]'],
      ['credit-card', '[CC_REDACTED]'],
    ]);
  });

  const regexRules = DEFAULT_RULES.flatMap((r) => (r.pattern instanceof RegExp ? [{ id: r.id, re: r.pattern }] : []));

  it('every regex pattern is global', () => {
    expect(regexRules.every((r) => r.re.global)).toBe(true);
  });

  it('no regex pattern nests a quantifier inside a quantified group', () => {
    const nested = /\((?:[^()\\]|\\.)*[*+}?]\??\)[*+?{]/;
    expect(regexRules.filter((r) => nested.test(r.re.source)).map((r) => r.id)).toEqual([]);
  });

  it('no regex pattern uses the Unicode-wide \\s', () => {
    expect(regexRules.filter((r) => r.re.source.includes('\\s')).map((r) => r.id)).toEqual([]);
  });

  it('only credit-card is a scanner', () => {
    expect(DEFAULT_RULES.filter((r) => typeof r.pattern === 'function').map((r) => r.id)).toEqual(['credit-card']);
  });
});

describe.each(CASES)('$id', ({ id, secret, replacement, near }) => {
  it('fires on the bare value', () => {
    expect(redact(secret)).toEqual({ text: replacement, hits: { [id]: 1 } });
  });

  it('fires inside surrounding prose', () => {
    const out = redact(`Heads up: the value ${secret} was pasted here, please rotate it.`);
    expect(out.text).toBe(`Heads up: the value ${replacement} was pasted here, please rotate it.`);
    expect(out.hits).toEqual({ [id]: 1 });
  });

  it.each([
    ['inline code', (s: string) => `Set \`${s}\` in the env.`],
    ['bold', (s: string) => `**${s}**`],
    ['list item', (s: string) => `- key: ${s}\n- next`],
    ['table cell', (s: string) => `| name | value |\n|---|---|\n| k | ${s} |`],
    ['code fence', (s: string) => `\`\`\`sh\nexport X="${s}"\n\`\`\``],
    ['blockquote', (s: string) => `> ${s}`],
  ])('fires in markdown: %s', (_kind, wrap) => {
    const out = redact(wrap(secret));
    expect(out.text).toBe(wrap(replacement));
    expect(out.hits).toEqual({ [id]: 1 });
  });

  it('leaves a near miss alone', () => {
    const text = `almost: ${near} end`;
    expect(redact(text)).toEqual({ text, hits: {} });
  });
});

describe('redact', () => {
  it('leaves clean text unchanged', () => {
    const text = 'This is just regular text with no secrets.';
    expect(redact(text)).toEqual({ text, hits: {} });
  });

  it('handles empty input', () => {
    expect(redact('')).toEqual({ text: '', hits: {} });
  });

  it('redacts every rule in one document and counts hits per rule', () => {
    const doc = [
      `# Notes`,
      `aws ${AWS_ACCESS} and again ${AWS_ACCESS}`,
      `token ${GITHUB_PAT}`,
      `ssn ${SSN}, card ${CARD}`,
    ].join('\n');
    const out = redact(doc);
    expect(out.text).toBe(
      [
        `# Notes`,
        `aws [AWS_ACCESS_KEY_REDACTED] and again [AWS_ACCESS_KEY_REDACTED]`,
        `token [GITHUB_PAT_REDACTED]`,
        `ssn [SSN_REDACTED], card [CC_REDACTED]`,
      ].join('\n'),
    );
    expect(out.hits).toEqual({ 'aws-access-key': 2, 'github-pat': 1, 'ssn-us': 1, 'credit-card': 1 });
  });

  it('matches on the original text and attributes an overlap to the earliest, longest hit', () => {
    // A 40-char bearer token also matches aws-secret-key; the bearer hit starts first.
    const token = rep('a', 40);
    expect(redact(`Authorization: Bearer ${token}`)).toEqual({
      text: 'Authorization: Bearer [TOKEN_REDACTED]',
      hits: { 'bearer-token': 1 },
    });
  });

  it('merges adjacent hits into one region', () => {
    expect(redact(rep('A', 80))).toEqual({ text: '[AWS_SECRET_REDACTED]', hits: { 'aws-secret-key': 1 } });
  });

  it('accepts any whitespace run after bearer, either case', () => {
    expect(redact(`bearer\t  ${BEARER}`)).toEqual({ text: 'Bearer [TOKEN_REDACTED]', hits: { 'bearer-token': 1 } });
  });

  it('accepts card numbers with dashes or no separators', () => {
    expect(redact('4111-1111-1111-1111').text).toBe('[CC_REDACTED]');
    expect(redact('4111111111111111').text).toBe('[CC_REDACTED]');
  });

  it('is reentrant: shared regex state does not leak between calls', () => {
    const text = `x ${GITHUB_PAT} y`;
    expect(redact(text)).toEqual(redact(text));
  });

  it('accepts non-global rules', () => {
    const rules = [{ id: 'x', pattern: /foo/, replacement: '[X]' }];
    expect(redact('foo foo', rules)).toEqual({ text: '[X] [X]', hits: { x: 2 } });
  });

  it('trims leading and trailing newlines from a match', () => {
    const rules = [{ id: 'x', pattern: /\n*foo\n*/g, replacement: '[X]' }];
    expect(redact('a\n\nfoo\nb', rules)).toEqual({ text: 'a\n\n[X]\nb', hits: { x: 1 } });
    expect(spans('\n\n', [{ id: 'nl', pattern: /\n+/g, replacement: '[N]' }])).toEqual([]);
  });

  it('drops matches the rule finds implausible', () => {
    const rules: RedactRule[] = [
      { id: 'x', pattern: /\d+/g, replacement: '[X]', plausible: (t, s, e) => t.slice(s, e) !== '42' },
    ];
    expect(redact('7 42 9', rules)).toEqual({ text: '[X] 42 [X]', hits: { x: 2 } });
  });

  it('accepts scanner rules', () => {
    const rules: RedactRule[] = [{ id: 'x', pattern: () => [[2, 5]], replacement: '[X]' }];
    expect(spans('a bcd e', rules)).toEqual([{ start: 2, end: 5, rule: 'x' }]);
    expect(redact('a bcd e', rules).text).toBe('a [X] e');
  });

  it('ignores zero-length matches', () => {
    const rules = [{ id: 'empty', pattern: /\b/g, replacement: '[E]' }];
    expect(redact('a b', rules)).toEqual({ text: 'a b', hits: {} });
  });

  it('runs no rules when given none', () => {
    expect(redact(`k ${AWS_ACCESS}`, [])).toEqual({ text: `k ${AWS_ACCESS}`, hits: {} });
  });

  it('finishes adversarial 50 KB inputs within a generous bound', () => {
    const inputs = [
      rep('1', 50_000),
      rep('1 ', 25_000) + 'x',
      rep('1-', 25_000) + 'x',
      rep('1  ', 16_666),
      'Bearer' + rep(' ', 50_000),
      rep('a', 50_000),
      rep('ghp_', 12_500),
      rep('sk-', 16_666),
      rep('123-45-', 7_142),
      '1' + rep(' ', 50_000) + '1',
      rep('1' + rep(' -', 50), 500),
      rep('4111 1111 1111 111x ', 2_500),
      rep('0', 15) + rep('-', 49_985),
    ];
    const start = performance.now();
    for (const s of inputs) redact(s);
    // Measured once; catastrophic backtracking takes seconds, not milliseconds.
    expect(performance.now() - start).toBeLessThan(500);
  });
});

describe('userRules', () => {
  it('compiles valid patterns as global rules', () => {
    const { rules, invalid } = userRules(['acme-[0-9]{4}', 'internal\\.example']);
    expect(invalid).toEqual([]);
    expect(rules.map((r) => [r.id, r.replacement, r.pattern instanceof RegExp && r.pattern.global])).toEqual([
      ['custom-1', '[REDACTED]', true],
      ['custom-2', '[REDACTED]', true],
    ]);
    expect(redact('see acme-1234 at internal.example', rules)).toEqual({
      text: 'see [REDACTED] at [REDACTED]',
      hits: { 'custom-1': 1, 'custom-2': 1 },
    });
  });

  it('skips invalid patterns and reports each with its error', () => {
    const { rules, invalid } = userRules(['ok', '(unclosed', '[z-a]']);
    expect(rules.map((r) => r.id)).toEqual(['custom-1']);
    expect(invalid.map((e) => e.pattern)).toEqual(['(unclosed', '[z-a]']);
    for (const e of invalid) expect(e.error).toEqual(expect.any(String));
    expect(invalid[0].error).not.toBe('');
  });

  it('skips blank patterns without reporting them', () => {
    expect(userRules(['', '   '])).toEqual({ rules: [], invalid: [] });
  });

  it('numbers rules by position so ids stay stable when a pattern is invalid', () => {
    const { rules } = userRules(['(', 'b']);
    expect(rules.map((r) => r.id)).toEqual(['custom-2']);
  });

  it('composes with the defaults', () => {
    const { rules } = userRules(['acme-[0-9]{4}']);
    const out = redact(`acme-1234 ${AWS_ACCESS}`, [...DEFAULT_RULES, ...rules]);
    expect(out).toEqual({
      text: '[REDACTED] [AWS_ACCESS_KEY_REDACTED]',
      hits: { 'custom-1': 1, 'aws-access-key': 1 },
    });
  });
});
