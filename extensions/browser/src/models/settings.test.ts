/**
 * @jest-environment node
 */
import {
  SETTINGS_DEFAULTS,
  checkSettingsPatch,
  domainAllowed,
  isLocalhost,
  lookupsAllowed,
  parseList,
} from './settings';

describe('SETTINGS_DEFAULTS', () => {
  it('starts with lookups off, Default redaction, review of queued captures on and every list empty', () => {
    expect(SETTINGS_DEFAULTS).toEqual({
      defaultProfile: '',
      defaultPipeline: '',
      domainAllow: [],
      domainDeny: [],
      lookupsEnabled: false,
      redactPreset: 'default' as const,
      redactCustom: [],
      defaultHighlightStance: 'neutral',
      defaultStance: null,
      openIn: 'panel',
      reviewQueued: true,
    });
  });

  it('holds no token field', () => {
    expect(Object.keys(SETTINGS_DEFAULTS).some((k) => /token/i.test(k))).toBe(false);
  });
});

describe('isLocalhost', () => {
  it.each([
    ['http://localhost:8080', true],
    ['http://127.0.0.1:8080/ctxt', true],
    ['http://127.1.2.3', true],
    ['http://[::1]:8080', true],
    ['http://ctxt.localhost', true],
    ['https://ctxt.example.test', false],
    ['http://192.168.1.10:8080', false],
    ['http://localhost.example.test', false],
    ['not a url', false],
    ['', false],
  ])('%s -> %s', (url, want) => {
    expect(isLocalhost(url)).toBe(want);
  });
});

describe('lookupsAllowed', () => {
  it('is on only when enabled and the server is local', () => {
    expect(lookupsAllowed({ lookupsEnabled: true, serverUrl: 'http://localhost:8080' })).toBe(true);
    expect(lookupsAllowed({ lookupsEnabled: true, serverUrl: 'https://ctxt.example.test' })).toBe(false);
    expect(lookupsAllowed({ lookupsEnabled: false, serverUrl: 'http://localhost:8080' })).toBe(false);
  });
});

describe('domainAllowed', () => {
  it.each<[string, string[], string[], boolean]>([
    // Empty allow list: every domain.
    ['example.com', [], [], true],
    ['news.example.com', [], ['example.com'], true],
    // Exact entries match only that host.
    ['example.com', ['example.com'], [], true],
    ['www.example.com', ['example.com'], [], false],
    // Allow '*.' matches subdomains at any depth, not the bare domain.
    ['news.example.com', ['*.example.com'], [], true],
    ['a.b.example.com', ['*.example.com'], [], true],
    ['example.com', ['*.example.com'], [], false],
    ['badexample.com', ['*.example.com'], [], false],
    // Deny wins over allow.
    ['example.com', ['example.com'], ['example.com'], false],
    ['ads.example.com', ['*.example.com'], ['ads.example.com'], false],
    ['x.ads.example.com', [], ['*.ads.example.com'], false],
    // Deny '*.' fails closed: the bare domain and every subdomain.
    ['example.com', [], ['*.example.com'], false],
    ['a.b.example.com', [], ['*.example.com'], false],
    ['example.com', ['example.com'], ['*.example.com'], false],
    ['badexample.com', [], ['*.example.com'], true],
    ['example.com.evil.test', [], ['*.example.com'], true],
    // Not on a non-empty allow list.
    ['other.test', ['example.com'], [], false],
    // Case and a trailing dot do not matter.
    ['News.Example.COM.', ['*.example.com'], [], true],
    ['', [], [], false],
  ])('%s allow=%j deny=%j -> %s', (host, allow, deny, want) => {
    expect(domainAllowed(host, allow, deny)).toBe(want);
  });
});

describe('parseList', () => {
  it('splits lines, trims, drops blanks and repeats', () => {
    expect(parseList(' a \n\nb\r\na\n  ')).toEqual(['a', 'b']);
  });
});

describe('checkSettingsPatch', () => {
  it('accepts and normalizes a full patch', () => {
    const r = checkSettingsPatch({
      serverUrl: ' http://localhost:8080/ ',
      defaultProfile: ' work ',
      defaultPipeline: ' quick ',
      domainAllow: [' *.Example.com ', '', 'docs.test.'],
      domainDeny: ['ads.example.com', 'ads.example.com'],
      lookupsEnabled: true,
      redactPreset: 'off' as const,
      redactCustom: [' acme-[0-9] ', '', 'acme-[0-9]'],
    });
    expect(r).toEqual({
      ok: true,
      patch: {
        serverUrl: 'http://localhost:8080',
        defaultProfile: 'work',
        defaultPipeline: 'quick',
        domainAllow: ['*.example.com', 'docs.test'],
        domainDeny: ['ads.example.com'],
        lookupsEnabled: true,
        redactPreset: 'off' as const,
        // Exact text: kept as typed (trimmed), never read as a pattern.
        redactCustom: ['acme-[0-9]'],
      },
    });
  });

  it('leaves out what the patch does not name', () => {
    expect(checkSettingsPatch({ redactPreset: 'default' as const })).toEqual({ ok: true, patch: { redactPreset: 'default' as const } });
  });

  it.each([
    ['ftp://example.test', /use https/],
    ['http://ctxt.example.test', /plain http is allowed only for localhost/],
    ['https://user:pw@ctxt.example.test', /user name or password/],
    ['nope', /not an absolute URL/],
  ])('rejects the server URL %s', (serverUrl, reason) => {
    const r = checkSettingsPatch({ serverUrl });
    expect(r.ok).toBe(false);
    if (!r.ok) {
      expect(r.field).toBe('serverUrl');
      expect(r.reason).toMatch(reason);
    }
  });

  it.each(['https://example.com', 'example.com/path', '*example.com', 'ex*.com', 'a b.com', '*.', '*'])(
    'rejects the domain entry %s',
    (entry) => {
      const r = checkSettingsPatch({ domainDeny: [entry] });
      expect(r).toEqual({ ok: false, field: 'domainDeny', reason: expect.stringContaining(entry) });
    },
  );

  it.each(['instanceName', 'token'] as const)('rejects a %s that is not text, without repeating it', (field) => {
    const r = checkSettingsPatch({ [field]: { secret: 'tok-123' } as unknown as string });
    expect(r).toEqual({ ok: false, field, reason: 'not text' });
  });

  it('passes instance name and token through as typed', () => {
    expect(checkSettingsPatch({ instanceName: 'work', token: ' t ' })).toEqual({
      ok: true,
      patch: { instanceName: 'work', token: ' t ' },
    });
  });

  it('accepts a stance value or none for both stance defaults', () => {
    expect(checkSettingsPatch({ defaultHighlightStance: 'agree', defaultStance: null })).toEqual({
      ok: true,
      patch: { defaultHighlightStance: 'agree', defaultStance: null },
    });
    expect(checkSettingsPatch({ defaultHighlightStance: null, defaultStance: 'lean-disagree' })).toEqual({
      ok: true,
      patch: { defaultHighlightStance: null, defaultStance: 'lean-disagree' },
    });
  });

  it.each(['defaultHighlightStance', 'defaultStance'] as const)('rejects a %s that is not a stance', (field) => {
    expect(checkSettingsPatch({ [field]: 'Agree' as never })).toEqual({ ok: false, field, reason: 'not a stance' });
    expect(checkSettingsPatch({ [field]: 3 as never })).toEqual({ ok: false, field, reason: 'not a stance' });
  });

  it.each(['panel', 'window'] as const)('accepts %s for where ctxt opens', (openIn) => {
    expect(checkSettingsPatch({ openIn })).toEqual({ ok: true, patch: { openIn } });
  });

  it.each(['auto', 'tab', 'Window', '', null, 1])('rejects %p for where ctxt opens', (openIn) => {
    expect(checkSettingsPatch({ openIn: openIn as never })).toEqual({
      ok: false,
      field: 'openIn',
      reason: 'not side panel or window',
    });
  });

  it.each(['swatch', 'emoji', 'icon-label', 'face'] as const)('accepts %s for the stance style', (stanceStyle) => {
    expect(checkSettingsPatch({ stanceStyle })).toEqual({ ok: true, patch: { stanceStyle } });
  });

  it.each(['sparkles', 'Swatch', 'icon', '', null, 1])('rejects %p for the stance style', (stanceStyle) => {
    expect(checkSettingsPatch({ stanceStyle: stanceStyle as never })).toEqual({
      ok: false,
      field: 'stanceStyle',
      reason: 'not a stance style',
    });
  });

  it.each(['default', 'strict', 'minimal', 'off'] as const)('accepts the %s redaction preset', (redactPreset) => {
    expect(checkSettingsPatch({ redactPreset })).toEqual({ ok: true, patch: { redactPreset } });
  });

  it.each([true, false, 'on', 'Default', '', null, 1])('rejects %p for the redaction preset', (redactPreset) => {
    expect(checkSettingsPatch({ redactPreset: redactPreset as never })).toEqual({
      ok: false,
      field: 'redactPreset',
      reason: 'not a redaction preset',
    });
  });

  it.each([true, false])('accepts %p for reviewing queued captures after a server change', (reviewQueued) => {
    expect(checkSettingsPatch({ reviewQueued })).toEqual({ ok: true, patch: { reviewQueued } });
  });

  it('rejects a value of the wrong type', () => {
    expect(checkSettingsPatch({ reviewQueued: 'yes' as unknown as boolean })).toMatchObject({
      ok: false,
      field: 'reviewQueued',
    });
    expect(checkSettingsPatch({ lookupsEnabled: 'yes' as unknown as boolean })).toMatchObject({
      ok: false,
      field: 'lookupsEnabled',
    });
    expect(checkSettingsPatch({ domainAllow: 'example.com' as unknown as string[] })).toMatchObject({
      ok: false,
      field: 'domainAllow',
    });
  });
});

describe('checkSettingsPatch: caps (the same as the stored-value schema)', () => {
  it.each<[string, Record<string, unknown>]>([
    ['serverUrl over 2048 characters', { serverUrl: `https://a.example/${'x'.repeat(2048)}` }],
    ['an empty instance name', { instanceName: '  ' }],
    ['an instance name over 64 characters', { instanceName: 'x'.repeat(65) }],
    ['a control character in the instance name', { instanceName: 'a\u0000b' }],
    ['a profile over 128 characters', { defaultProfile: 'p'.repeat(129) }],
    ['a pipeline with a line break', { defaultPipeline: 'a\nb' }],
    ['501 allowed domains', { domainAllow: Array.from({ length: 501 }, (_, i) => `d${i}.example`) }],
    ['a deny entry over 255 characters', { domainDeny: [`${'a'.repeat(250)}.example`] }],
    ['101 redaction entries', { redactCustom: Array.from({ length: 101 }, (_, i) => `t${i}`) }],
    ['a redaction entry over 256 characters', { redactCustom: ['x'.repeat(257)] }],
    ['redaction text over 16 KiB in all', { redactCustom: Array.from({ length: 70 }, (_, i) => `${i}`.padEnd(250, 'y')) }],
  ])('refuses %s', (_, patch) => {
    expect(checkSettingsPatch(patch)).toMatchObject({ ok: false });
  });

  it('accepts values at the caps', () => {
    expect(
      checkSettingsPatch({
        instanceName: 'x'.repeat(64),
        defaultProfile: 'p'.repeat(128),
        domainAllow: Array.from({ length: 500 }, (_, i) => `d${i}.example`),
        redactCustom: Array.from({ length: 100 }, (_, i) => `t${i}`),
      }),
    ).toMatchObject({ ok: true });
  });
});
