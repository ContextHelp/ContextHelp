import { redact, spans, type RedactRule } from './redact';
import { DEFAULT_RULES } from './rules';
import { KEY_RULE_IDS, PASSWORD_RULE, PII_RULES, REDACT_PRESETS, isRedactPreset, presetRules, strongest } from './presets';

declare const __dirname: string;
declare const require: (id: string) => unknown;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, enc: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

interface Result {
  output: string;
  spans: { rule: string; text: string }[];
}
interface Case extends Result {
  name: string;
  input: string;
  /** The extension's own result, where it deliberately differs from the library's. */
  extension?: Result;
}
const load = <T>(file: string) => JSON.parse(readFileSync(join(__dirname, 'testdata', file), 'utf8')) as T;
// Shared with the server: parity.json pins the default rules, pii.json the
// personal-data rules as the server's redaction library ships them
// (internal/ambient/redact checks both on the Go side).
const parity = load<{ cases: Case[] }>('parity.json');
const pii = load<{ rules: { id: string; replacement: string }[]; cases: Case[] }>('pii.json');

const PASSWORD_CASES = [
  'password: hunter22',
  'db_pass="s3cr3t!!" next',
  'PASSWORD=abcdef&user=x',
  "client_secret: 'abcdefgh'",
];
const ALL_INPUTS = [...parity.cases.map((c) => c.input), ...pii.cases.map((c) => c.input), ...PASSWORD_CASES];

/** The character positions `rules` replace in `text`. */
function covered(text: string, rules: readonly RedactRule[]): Set<number> {
  const out = new Set<number>();
  for (const s of spans(text, rules)) for (let i = s.start; i < s.end; i++) out.add(i);
  return out;
}

const subset = (a: Set<number>, b: Set<number>) => [...a].every((i) => b.has(i));

describe('redaction presets', () => {
  it('are offered in the order shown: Default, Strict, Minimal, Off', () => {
    expect(REDACT_PRESETS).toEqual(['default', 'strict', 'minimal', 'off']);
    expect(REDACT_PRESETS.every(isRedactPreset)).toBe(true);
    expect(isRedactPreset('on')).toBe(false);
    expect(isRedactPreset(true)).toBe(false);
  });

  it('off redacts nothing', () => {
    expect(presetRules('off')).toEqual([]);
  });

  describe('default: every rule the server runs, plus passwords', () => {
    it('keeps the server rules first, in their order, then the password rule', () => {
      expect(presetRules('default').map((r) => r.id)).toEqual([...DEFAULT_RULES.map((r) => r.id), PASSWORD_RULE.id]);
    });

    it.each(parity.cases)('reproduces the shared fixture: $name', ({ input, output }) => {
      expect(redact(input, presetRules('default')).text).toBe(output);
    });
  });

  describe('minimal: keys and tokens only', () => {
    it('is the key and token rules of the server set', () => {
      expect(presetRules('minimal').map((r) => r.id)).toEqual(KEY_RULE_IDS);
      expect(KEY_RULE_IDS).toEqual(['aws-access-key', 'aws-secret-key', 'github-pat', 'openai-key', 'bearer-token']);
    });

    it.each(parity.cases)('on the shared fixture, removes exactly its key and token spans: $name', ({ input, spans: want }) => {
      const got = spans(input, presetRules('minimal')).map((s) => ({ rule: s.rule, text: input.slice(s.start, s.end) }));
      expect(got).toEqual(want.filter((s) => KEY_RULE_IDS.includes(s.rule)));
    });

    it('leaves card numbers, social security numbers and passwords as they are', () => {
      const text = 'card 4111 1111 1111 1111, ssn 123-45-6789, password: hunter22';
      expect(redact(text, presetRules('minimal')).text).toBe(text);
    });
  });

  describe('strict: secrets and personal data', () => {
    it('is the default rules, then the personal-data rules of the server library', () => {
      expect(presetRules('strict').map((r) => r.id)).toEqual([...presetRules('default').map((r) => r.id), ...pii.rules.map((r) => r.id)]);
      expect(PII_RULES.map(({ id, replacement }) => ({ id, replacement }))).toEqual(pii.rules.map(({ id, replacement }) => ({ id, replacement })));
    });

    it.each(pii.cases)('finds the personal-data spans the server library finds, or its own where the case says so: $name', ({ input, ...lib }) => {
      const { output, spans: want } = lib.extension ?? lib;
      expect(spans(input, PII_RULES).map((s) => ({ rule: s.rule, text: input.slice(s.start, s.end) }))).toEqual(want);
      expect(redact(input, PII_RULES).text).toBe(output);
    });

    it.each([
      '2001:db8::8a2e:370:7334',
      '2001:db8:85a3::8a2e:370',
      '1::2:3:4:5:6:7',
      'fe80::1ff:fe23:4567:890a',
      'fe80::1',
      '2001:db8::',
      '::1',
      '::ffff:7f00:1',
    ])('replaces a compressed IPv6 address whole, every group after :: included: %s', (ip) => {
      expect(redact(`host ${ip} end`, PII_RULES).text).toBe('host <IP> end');
    });

    it.each(['std::string', 'Foo::bar()', 'at 12:30 sharp', 'note: see below'])('leaves text that only looks like IPv6 alone: %s', (text) => {
      expect(redact(text, PII_RULES).text).toBe(text);
    });

    it('removes emails, phone numbers and IP addresses beside the secrets', () => {
      const out = redact('jane@example.com, call +14155552671, host 10.0.0.1, password: hunter22 AKIAIOSFODNN7EXAMPLE', presetRules('strict')).text;
      expect(out).toBe('<EMAIL>, call <PHONE>, host <IP>, password: [PASSWORD_REDACTED] [AWS_ACCESS_KEY_REDACTED]');
    });
  });

  it.each(ALL_INPUTS.map((input) => [input]))('each step removes at least what the one below does: %j', (input) => {
    const off = covered(input, presetRules('off'));
    const minimal = covered(input, presetRules('minimal'));
    const def = covered(input, presetRules('default'));
    const strict = covered(input, presetRules('strict'));
    expect(off.size).toBe(0);
    expect(subset(minimal, def)).toBe(true);
    expect(subset(def, strict)).toBe(true);
  });

  it('strongest: the preset that redacts more of two', () => {
    expect(strongest('off', 'default')).toBe('default');
    expect(strongest('minimal', 'default')).toBe('default');
    expect(strongest('strict', 'default')).toBe('strict');
    expect(strongest('default', 'default')).toBe('default');
  });
});

describe('password rule', () => {
  it.each([
    ['password: hunter22', 'password: [PASSWORD_REDACTED]'],
    ['db_pass="s3cr3t!!" next', 'db_pass="[PASSWORD_REDACTED]" next'],
    ['PASSWORD=abcdef&user=x', 'PASSWORD=[PASSWORD_REDACTED]&user=x'],
    ["client_secret: 'abcdefgh'", "client_secret: '[PASSWORD_REDACTED]'"],
    ['pwd := correct-horse', 'pwd := [PASSWORD_REDACTED]'],
    ['"passphrase": "correct horse"', '"passphrase": "[PASSWORD_REDACTED] horse"'],
  ])('redacts the value after a password name: %j', (input, output) => {
    expect(redact(input, [PASSWORD_RULE]).text).toBe(output);
  });

  it.each([
    'bypass=abcdefgh',
    'passport: X1234567',
    'password: abc',
    'Forgot your password? Reset it',
    'the secret wJalr is out',
    'password_hash=abcdefgh',
  ])('leaves text that is no password assignment: %j', (input) => {
    expect(redact(input, [PASSWORD_RULE]).text).toBe(input);
  });

  it('stays linear on a long run of names and separators', () => {
    const text = 'password='.repeat(20_000);
    const t0 = Date.now();
    redact(text, [PASSWORD_RULE]);
    expect(Date.now() - t0).toBeLessThan(1000);
  });
});

describe('email rule', () => {
  it('stays linear on long runs of address characters', () => {
    for (const text of ['a'.repeat(200_000), `${'a'.repeat(100_000)}@${'b'.repeat(100_000)}`, '@'.repeat(100_000), `x@${'.a'.repeat(50_000)}`]) {
      const t0 = Date.now();
      redact(text, PII_RULES);
      expect(Date.now() - t0).toBeLessThan(1000);
    }
  });
});
