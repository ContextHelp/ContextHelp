/** @jest-environment node */
import type { SettingsView } from '../../worker/settings';
import { defaultsSummary, openInLabel, openInSummary, privacySummary, serversSummary } from './summaries';

const ok = <T,>(value: T) => ({ status: 'ok' as const, value });

function view(over: Partial<SettingsView> = {}): SettingsView {
  return {
    instanceName: ok('Home'),
    serverUrl: ok('https://ctxt.example.test'),
    defaultProfile: ok(''),
    defaultPipeline: ok(''),
    domainAllow: ok([]),
    domainDeny: ok([]),
    lookupsEnabled: ok(false),
    redactPreset: ok('default'),
    redactCustom: ok([]),
    defaultHighlightStance: ok(null),
    defaultStance: ok(null),
    openIn: ok('panel'),
    reviewQueued: ok(true),
    hasToken: true,
    stanceStyle: 'face',
    ...over,
  } as SettingsView;
}

describe('settings root summaries', () => {
  it('Servers: the one server by name, active', () => {
    expect(serversSummary(view())).toBe('Home (active) · 1 server');
  });

  it('Servers: the host when the name cannot be read', () => {
    expect(serversSummary(view({ instanceName: { status: 'unreadable' } }))).toBe('ctxt.example.test (active) · 1 server');
  });

  it('Servers: says so when the server setting cannot be read', () => {
    expect(serversSummary(view({ serverUrl: { status: 'invalid' } }))).toBe('Server setting unreadable');
  });

  it('Defaults: server profile and pipeline, no stance', () => {
    expect(defaultsSummary(view())).toBe('server profile · no default stance · server pipeline');
  });

  it('Defaults: the chosen profile, pipeline and highlight stance', () => {
    expect(
      defaultsSummary(view({ defaultProfile: ok('research'), defaultPipeline: ok('digest'), defaultHighlightStance: ok('agree') })),
    ).toBe('Profile research · highlights Agree · pipeline digest');
  });

  it('Defaults: the stance for other captures when highlights have none', () => {
    expect(defaultsSummary(view({ defaultStance: ok('disagree') }))).toBe('server profile · captures Disagree · server pipeline');
  });

  it('Open ctxt in: the choice, in the browser\'s word', () => {
    expect(openInSummary(view(), 'chrome')).toBe('Side panel');
    expect(openInSummary(view(), 'firefox')).toBe('Sidebar');
    expect(openInSummary(view({ openIn: ok('window') }), 'firefox')).toBe('Window');
    expect(openInSummary(view({ openIn: { status: 'lost' } }), 'chrome')).toBe('Setting unreadable');
    expect(openInLabel('panel', 'chrome')).toBe('Side panel');
  });

  it('Privacy: lookups, preset and whether domains are limited', () => {
    expect(privacySummary(view())).toBe('Page lookups off · redaction default');
    expect(privacySummary(view({ lookupsEnabled: ok(true), redactPreset: ok('strict'), domainDeny: ok(['x.test']) }))).toBe(
      'Page lookups on · redaction strict · domains',
    );
    expect(privacySummary(view({ redactPreset: { status: 'unreadable' }, domainAllow: { status: 'unreadable' } }))).toBe(
      'Page lookups off · redaction default · domains unreadable',
    );
  });
});
