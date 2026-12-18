import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { createMemoryStorageAdapter } from '@exo/testing';
import type { StorageAdapter } from '@exo/types';
import type { BoundToken, PickedProfile } from '../../server-change';
import type { Profile } from '../../api/types';
import { SettingsService, type ConnectionClient, type SettingsPatch } from '../../worker/settings';
import { createSettingsStores } from '../../worker/settings-store';
import { installDomShims } from '../../ui/testing/dom';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
installDomShims();

// The worker's settings service runs in-process over the real settings
// store, on an adapter backed by these maps (text fields in mockStore, the
// rest in mockValues, `meta` in mockMeta); build info and host access are
// faked. The page reaches the token only through the service, which never
// returns it. A field in mockBroken reads as invalid or unreadable.
const mockStore = new Map<string, string>();
const mockValues = new Map<string, unknown>();
const mockMeta = new Map<string, unknown>();
const mockBroken = new Map<string, 'invalid' | 'unreadable'>();
const mockUpdates: SettingsPatch[] = [];
const mockEnsureAccess = jest.fn<Promise<boolean>, [string]>();
const TEXT = new Set(['instanceName', 'serverUrl', 'defaultProfile']);

const mapOf = (field: string) => (field === 'meta' ? mockMeta : TEXT.has(field) ? mockStore : mockValues);
const fieldOf = (key: string) => key.replace(/^state:/, '');
const mockDb: StorageAdapter = {
  name: 'memory',
  capabilities: createMemoryStorageAdapter().capabilities,
  async get<T>(key: string) {
    const f = fieldOf(key);
    if (mockBroken.get(f) === 'unreadable') throw new Error('unreadable');
    if (mockBroken.get(f) === 'invalid') return { not: 'a setting' } as T;
    const m = mapOf(f);
    return (m.has(f) ? m.get(f) : undefined) as T | undefined;
  },
  async set<T>(key: string, v: T) {
    const f = fieldOf(key);
    mockBroken.delete(f);
    (mapOf(f) as Map<string, unknown>).set(f, v);
  },
  async remove(key: string) {
    mapOf(fieldOf(key)).delete(fieldOf(key));
  },
  async clear() {},
  watch: () => () => undefined,
};

const REDACT_LABEL = 'Redact secret-shaped text before sending (best effort)';

let mockToken: BoundToken = { origin: '', token: '' };
let mockActive: PickedProfile | null = null;

// What the server answers to the connection test and the profile list.
let mockClient: ConnectionClient;
// Whether the worker holds the host permission for the saved server.
let mockServerAccess = true;
const healthy = (): ConnectionClient => ({
  health: async () => ({ health: 'healthy' }),
  profiles: async (): Promise<Profile[]> => [
    { slug: 'work', description: 'Work notes', tags: [], default: true },
    { slug: 'home', description: '', tags: [], default: false },
  ],
});
const fail = (e: unknown) => async () => {
  throw e;
};

/** Told after every settings write, as extension pages are (settings:changed). */
const mockWatchers = new Set<() => void>();
/** While set, every page load reaches this one worker service. */
let mockShared: SettingsService | undefined;

/** A fresh worker service per page load: the stores hydrate from the maps as they are now. */
function mockService() {
  const service = new SettingsService(
    {
      settings: createSettingsStores({ adapter: mockDb }),
      token: { ready: Promise.resolve(), get: () => mockToken, set: async (v) => void (mockToken = v) },
      activeProfile: { ready: Promise.resolve(), get: () => mockActive, set: async (v) => void (mockActive = v) },
    },
    {
      connect: async () => mockClient,
      serverAccess: async () => mockServerAccess,
      onChanged: () => mockWatchers.forEach((f) => f()),
    },
  );
  const update = service.update.bind(service);
  service.update = (patch: SettingsPatch) => {
    mockUpdates.push(patch);
    return update(patch);
  };
  return service;
}

/** The saved token, if it would be sent to the saved server. */
const savedToken = () => (mockToken.origin === new URL(mockStore.get('serverUrl') ?? '').origin ? mockToken.token : '');

jest.mock('../../services/settings', () => ({
  settingsService: { get: () => mockShared ?? mockService() },
}));

jest.mock('../../services/api', () => ({
  apiService: { get: () => ({ profiles: () => mockClient.profiles() }) },
}));

jest.mock('../../settings', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
}));

// The browser the bundle was built for; picks the grant pattern.
let mockBrowser: 'chrome' | 'firefox' = 'chrome';
jest.mock('../../env/build', () => ({
  get BROWSER() {
    return mockBrowser;
  },
}));

const mockEnsureTabs = jest.fn<Promise<boolean>, []>();
const mockRevokeTabs = jest.fn<Promise<void>, []>();
jest.mock('../../access', () => ({
  AccessState: () => null,
  ensureAccess: (pattern: string) => mockEnsureAccess(pattern),
  ensureTabsAccess: () => mockEnsureTabs(),
  revokeTabsAccess: () => mockRevokeTabs(),
}));

// What the worker's lookups know about the saved server.
let mockLookupStatus = 'unchecked';
jest.mock('../../services/contracts', () => ({
  ...jest.requireActual<typeof import('../../services/contracts')>('../../services/contracts'),
  lookupService: { get: () => ({ status: async () => mockLookupStatus }) },
}));

import { Options } from './Options';
import { OptionsForm } from './OptionsForm';
import { stanceName } from '../../ui/testing/stance';
import { LiveStanceStyle } from '../../data/stance-style';
import { StancePicker } from '../../ui/composites/StancePicker';

const field = (label: string) => screen.getByLabelText(label) as HTMLInputElement;

function seed(url: string, token: string) {
  mockStore.clear();
  mockValues.clear();
  mockMeta.clear();
  mockBroken.clear();
  mockUpdates.length = 0;
  mockActive = null;
  mockStore.set('instanceName', 'default');
  mockStore.set('serverUrl', url);
  mockToken = { origin: new URL(url).origin, token };
  mockStore.set('defaultProfile', '');
  mockValues.set('defaultPipeline', '');
  mockValues.set('domainAllow', []);
  mockValues.set('domainDeny', []);
  mockValues.set('lookupsEnabled', false);
  mockValues.set('redactPreset', 'default');
  mockValues.set('redactCustom', []);
  mockValues.set('defaultHighlightStance', 'neutral');
  mockValues.set('defaultStance', null);
  mockValues.set('openIn', 'panel');
  mockValues.set('reviewQueued', true);
  mockMeta.set('meta', { seeded: true });
  mockWatchers.clear();
  mockShared = undefined;
}

async function click(name: string) {
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name }));
  });
}

async function hydrated(url = 'https://ctxt.example.test') {
  await waitFor(() => expect(field('Server URL').value).toBe(url));
}

beforeEach(() => {
  mockClient = healthy();
  mockServerAccess = true;
  mockEnsureAccess.mockReset().mockResolvedValue(true);
  mockEnsureTabs.mockReset().mockResolvedValue(true);
  mockRevokeTabs.mockReset().mockResolvedValue(undefined);
  mockLookupStatus = 'unchecked';
  mockBrowser = 'chrome';
  seed('https://ctxt.example.test', 'old-token');
});

describe('Options', () => {
  it('never shows the saved token, only that one is saved', async () => {
    const { container } = render(<Options />);
    await hydrated();

    expect(field('API token').value).toBe('');
    expect(container.innerHTML).not.toContain('old-token');
    expect(screen.getByText(/An API token is saved/)).toBeTruthy();
  });

  it('keeps the saved token when the field is left blank', async () => {
    render(<Options />);
    await hydrated();

    fireEvent.change(field('Instance name'), { target: { value: 'work' } });
    await click('Save');

    expect(savedToken()).toBe('old-token');
    expect(mockStore.get('instanceName')).toBe('work');
    expect(screen.getByRole('status').textContent).toBe('Saved.');
  });

  it('clears the saved token when the server origin changes', async () => {
    render(<Options />);
    await hydrated();

    fireEvent.change(field('Server URL'), { target: { value: 'https://other.example.test' } });
    await click('Save');

    expect(mockStore.get('serverUrl')).toBe('https://other.example.test');
    expect(savedToken()).toBe('');
    expect(screen.queryByText(/An API token is saved/)).toBeNull();
    expect(screen.getByRole('status').textContent).toMatch(/enter the API token for the new server/);
  });

  it.each([
    ['chrome', 'http://127.0.0.1:8080/*'],
    ['firefox', 'http://127.0.0.1/*'],
  ] as const)('%s: Save asks for access to the server as that browser matches it', async (browser, pattern) => {
    mockBrowser = browser;
    render(<Options />);
    await hydrated();

    fireEvent.change(field('Server URL'), { target: { value: 'http://127.0.0.1:8080' } });
    await click('Save');

    expect(mockEnsureAccess).toHaveBeenCalledWith(pattern);
    expect(mockStore.get('serverUrl')).toBe('http://127.0.0.1:8080');
  });

  it('says the Firefox server access covers every port on the host', async () => {
    render(<Options />);
    await hydrated();

    expect(screen.getByText(/In Firefox, that access covers every port on the server's host\./)).toBeTruthy();
  });

  it('keeps the token when only the path changes', async () => {
    render(<Options />);
    await hydrated();

    fireEvent.change(field('Server URL'), { target: { value: 'https://ctxt.example.test/prefix' } });
    await click('Save');

    expect(savedToken()).toBe('old-token');
    expect(screen.getByRole('status').textContent).toBe('Saved.');
  });

  it('saves a token entered together with a new server, then empties the field', async () => {
    render(<Options />);
    await hydrated();

    fireEvent.change(field('Server URL'), { target: { value: 'https://other.example.test' } });
    fireEvent.change(field('API token'), { target: { value: 'new-token' } });
    await click('Save');

    expect(savedToken()).toBe('new-token');
    expect(field('API token').value).toBe('');
  });

  it('Forget token removes the saved token; options then show none is saved', async () => {
    render(<Options />);
    await hydrated();

    await click('Forget token');

    expect(savedToken()).toBe('');
    expect(screen.queryByRole('button', { name: 'Forget token' })).toBeNull();
    expect(screen.queryByText(/An API token is saved/)).toBeNull();
    expect(screen.getByRole('status').textContent).toBe('API token forgotten.');
  });

  it('says where the token is kept, that Forget token is not erasure, and to revoke a key that may be exposed', async () => {
    render(<Options />);
    await hydrated();

    const help = screen.getByText(/Saved on this computer/).textContent ?? '';
    expect(help).toContain(
      'Saved on this computer in the browser profile, unencrypted, and kept across browser restarts. ' +
        'Tied to this server: changing the server removes it. Forget token removes it from the extension, ' +
        'but copies can stay on disk until the browser compacts its files: if this profile may have been copied, ' +
        'revoke the key on the server.',
    );
    expect(help).not.toMatch(/memory|enter it again/);
  });

  it('rejects a server URL with a user name or password and saves nothing', async () => {
    render(<Options />);
    await hydrated();

    fireEvent.change(field('Server URL'), { target: { value: 'https://user:pw@other.example.test' } });
    await click('Save');

    expect(mockEnsureAccess).not.toHaveBeenCalled();
    expect(mockStore.get('serverUrl')).toBe('https://ctxt.example.test');
    expect(savedToken()).toBe('old-token');
    expect(screen.getByRole('alert').textContent).toMatch(/user name or password/);
  });
  it('saves the pipeline, domain lists and redaction settings', async () => {
    render(<Options />);
    await hydrated();

    fireEvent.change(field('Default pipeline (optional)'), { target: { value: 'quick' } });
    fireEvent.change(field('Only capture on these domains'), { target: { value: '*.Example.com\n\ndocs.test' } });
    fireEvent.change(field('Never capture on these domains'), { target: { value: 'ads.example.com' } });
    fireEvent.click(field(REDACT_LABEL));
    fireEvent.change(field('Also redact this exact text'), { target: { value: 'ACME-[0-9]\nproject x' } });
    await click('Save');

    expect(mockValues.get('defaultPipeline')).toBe('quick');
    expect(mockValues.get('domainAllow')).toEqual(['*.example.com', 'docs.test']);
    expect(mockValues.get('domainDeny')).toEqual(['ads.example.com']);
    expect(mockValues.get('redactPreset')).toBe('off');
    expect(mockValues.get('redactCustom')).toEqual(['ACME-[0-9]', 'project x']);
    expect(screen.getByRole('status').textContent).toBe('Saved.');
  });

  it('shows the saved lists one entry per line', async () => {
    mockValues.set('domainDeny', ['ads.example.com', '*.tracker.test']);
    render(<Options />);
    await hydrated();

    expect(field('Never capture on these domains').value).toBe('ads.example.com\n*.tracker.test');
  });

  it('describes redaction as best-effort secret masking, naming each rule family', async () => {
    render(<Options />);
    await hydrated();

    expect(screen.getByRole('checkbox', { name: REDACT_LABEL })).toBe(field(REDACT_LABEL));
    const help = screen.getByText(/^Best effort/).textContent ?? '';
    for (const family of ['AWS', 'GitHub', 'OpenAI-style sk- keys', 'bearer tokens', 'US social security numbers', 'Luhn-checked card numbers']) {
      expect(help).toContain(family);
    }
    expect(help).toMatch(/names, emails and other personal data are not removed/i);
    expect(help).not.toMatch(/sensitive data/i);
  });

  it('says deny *. covers the bare domain and allow *. does not', async () => {
    render(<Options />);
    await hydrated();

    expect(screen.getByText(/for its subdomains only/).textContent).toMatch(/not example\.com itself/);
    expect(screen.getByText(/also blocks example\.com itself/).textContent).toMatch(/A domain on both lists is never captured/);
  });

  it('keeps the token out of the password manager', async () => {
    render(<Options />);
    await hydrated();

    expect(field('API token').getAttribute('autocomplete')).toBe('new-password');
  });

  it('says custom redaction matches exact text, not patterns', async () => {
    render(<Options />);
    await hydrated();

    const hint = screen.getByText(/letter for letter/).textContent ?? '';
    expect(hint).toMatch(/exact text/i);
    expect(hint).not.toMatch(/regex|regular expression|pattern/i);
  });

  it('rejects an invalid domain entry and saves nothing', async () => {
    render(<Options />);
    await hydrated();

    fireEvent.change(field('Never capture on these domains'), { target: { value: 'https://ads.example.com' } });
    await click('Save');

    expect(mockValues.get('domainDeny')).toEqual([]);
    expect(mockUpdates).toEqual([]);
    expect(mockEnsureAccess).not.toHaveBeenCalled();
    expect(screen.getByRole('alert').textContent).toMatch(/https:\/\/ads\.example\.com/);
  });

  it('turns lookups off, with the reason, while the server is not local', async () => {
    render(<Options />);
    await hydrated();

    const toggle = field('Look up the page you are on');
    expect(toggle.disabled).toBe(true);
    expect(toggle.getAttribute('aria-checked')).toBe('false');
    expect(screen.getByText(/only with a server on this computer/)).toBeTruthy();

    fireEvent.change(field('Server URL'), { target: { value: 'http://localhost:8080' } });
    expect(field('Look up the page you are on').disabled).toBe(false);
  });

  it('saves lookups for a local server', async () => {
    seed('http://localhost:8080', '');
    render(<Options />);
    await hydrated('http://localhost:8080');

    await act(async () => {
      fireEvent.click(field('Look up the page you are on'));
    });
    await click('Save');

    expect(mockValues.get('lookupsEnabled')).toBe(true);
  });

  it('asks for the tabs grant when lookups are turned on, and only then', async () => {
    seed('http://localhost:8080', '');
    render(<Options />);
    await hydrated('http://localhost:8080');

    await act(async () => {
      fireEvent.click(field('Look up the page you are on'));
    });
    expect(mockEnsureTabs).toHaveBeenCalledTimes(1);
    expect(field('Look up the page you are on').getAttribute('aria-checked')).toBe('true');

    await act(async () => {
      fireEvent.click(field('Look up the page you are on'));
    });
    expect(mockEnsureTabs).toHaveBeenCalledTimes(1);
    expect(field('Look up the page you are on').getAttribute('aria-checked')).toBe('false');
  });

  it('gives the tabs grant back when lookups are turned off', async () => {
    seed('http://localhost:8080', '');
    render(<Options />);
    await hydrated('http://localhost:8080');

    await act(async () => {
      fireEvent.click(field('Look up the page you are on'));
    });
    expect(mockRevokeTabs).not.toHaveBeenCalled();
    await act(async () => {
      fireEvent.click(field('Look up the page you are on'));
    });
    expect(mockRevokeTabs).toHaveBeenCalledTimes(1);
  });

  it('gives the tabs grant back when saved with lookups off, a remote server included', async () => {
    seed('http://localhost:8080', '');
    mockValues.set('lookupsEnabled', true);
    render(<Options />);
    await hydrated('http://localhost:8080');

    fireEvent.change(field('Server URL'), { target: { value: 'https://ctxt.example.test' } });
    await click('Save');
    expect(mockValues.get('lookupsEnabled')).toBe(false);
    expect(mockRevokeTabs).toHaveBeenCalled();
  });

  it('keeps the tabs grant when saved with lookups on', async () => {
    seed('http://localhost:8080', '');
    mockValues.set('lookupsEnabled', true);
    render(<Options />);
    await hydrated('http://localhost:8080');
    await click('Save');
    expect(mockValues.get('lookupsEnabled')).toBe(true);
    expect(mockRevokeTabs).not.toHaveBeenCalled();
  });

  it('keeps lookups off, with a message, when the tabs grant is denied', async () => {
    seed('http://localhost:8080', '');
    mockEnsureTabs.mockResolvedValue(false);
    render(<Options />);
    await hydrated('http://localhost:8080');

    await act(async () => {
      fireEvent.click(field('Look up the page you are on'));
    });
    expect(field('Look up the page you are on').getAttribute('aria-checked')).toBe('false');
    expect(screen.getByRole('alert').textContent).toBe(
      'Lookups stay off: the browser did not allow reading the address of your tabs.',
    );

    await click('Save');
    expect(mockValues.get('lookupsEnabled')).toBe(false);
  });

  it('says why lookups are off when the server records searches', async () => {
    seed('http://localhost:8080', '');
    mockValues.set('lookupsEnabled', true);
    mockLookupStatus = 'history-recorded';
    render(<Options />);
    await hydrated('http://localhost:8080');

    expect(
      await screen.findByText(
        'Lookups are off for this server: it does not confirm that it skips search history for them. Update the server.',
      ),
    ).toBeTruthy();
  });

  it('offers the server profiles as suggestions for the default profile', async () => {
    const { container } = render(<Options />);
    await hydrated();

    await waitFor(() => expect(container.querySelectorAll('#profiles option')).toHaveLength(2));
    expect(field('Default profile (optional)').getAttribute('list')).toBe('profiles');
    expect([...container.querySelectorAll('#profiles option')].map((o) => (o as HTMLOptionElement).value)).toEqual([
      'work',
      'home',
    ]);
  });

  it('keeps the default profile free text when profiles cannot be loaded', async () => {
    mockClient = { ...healthy(), profiles: fail({ kind: 'unreachable', reason: 'network' }) };
    render(<Options />);
    await hydrated();

    await waitFor(() => expect(screen.getByText(/Could not load the server's profiles/)).toBeTruthy());
    fireEvent.change(field('Default profile (optional)'), { target: { value: 'typed' } });
    await click('Save');
    expect(mockStore.get('defaultProfile')).toBe('typed');
  });

  describe('Open ctxt in', () => {
    const OPEN_IN = 'Open ctxt in';
    const BRAVE_HINT = /If the side panel stays empty in Brave, choose Window\./;
    const group = () => screen.getByRole('radiogroup', { name: OPEN_IN });
    const checked = () =>
      within(group())
        .getAllByRole('radio')
        .filter((r) => r.getAttribute('aria-checked') === 'true')
        .map((r) => r.textContent);

    it('offers side panel and window; side panel by default', async () => {
      render(<Options />);
      await hydrated();
      expect(within(group()).getAllByRole('radio').map((r) => r.textContent)).toEqual(['Side panel', 'Window']);
      expect(checked()).toEqual(['Side panel']);
    });

    it('a stored automatic choice from an older build reads as side panel, and a save writes it so', async () => {
      mockValues.set('openIn', 'auto');
      render(<Options />);
      await hydrated();
      expect(checked()).toEqual(['Side panel']);
      expect(screen.queryByRole('button', { name: `Enter a new value: ${OPEN_IN}` })).toBeNull();
      await click('Save');
      expect(mockValues.get('openIn')).toBe('panel');
    });

    it('shows the saved choice', async () => {
      mockValues.set('openIn', 'window');
      render(<Options />);
      await hydrated();
      expect(checked()).toEqual(['Window']);
    });

    it('saves a picked choice; picking the chosen one again keeps it', async () => {
      render(<Options />);
      await hydrated();
      fireEvent.click(within(group()).getByRole('radio', { name: 'Window' }));
      fireEvent.click(within(group()).getByRole('radio', { name: 'Window' }));
      expect(checked()).toEqual(['Window']);
      await click('Save');
      expect(mockValues.get('openIn')).toBe('window');
      expect(screen.getByRole('status').textContent).toBe('Saved.');
    });

    it('says to choose Window if the side panel stays empty in Brave, tied to the choice', async () => {
      render(<Options />);
      await hydrated();
      const hint = screen.getByText(BRAVE_HINT);
      expect(group().getAttribute('aria-describedby')?.split(' ')).toContain(hint.id);
    });

    it('an unreadable choice is shown empty, left out of a save, and can be entered again', async () => {
      mockBroken.set('openIn', 'unreadable');
      render(<Options />);
      await hydrated();
      expect(checked()).toEqual([]);
      await click('Save');
      expect(mockUpdates.at(-1)).not.toHaveProperty('openIn');
      await click(`Enter a new value: ${OPEN_IN}`);
      fireEvent.click(within(group()).getByRole('radio', { name: 'Window' }));
      await click('Save');
      expect(mockValues.get('openIn')).toBe('window');
    });
  });

  describe('Stance defaults', () => {
    const group = (name: string) => screen.getByRole('radiogroup', { name });
    const checked = (name: string) =>
      within(group(name))
        .getAllByRole('radio')
        .filter((r) => r.getAttribute('aria-checked') === 'true')
        .map((r) => r.getAttribute('aria-label'));
    const HIGHLIGHT = 'Default stance for highlights';
    const OTHER = 'Default stance for other captures';

    it('starts highlights at neutral and other captures at no stance', async () => {
      render(<Options />);
      await hydrated();

      expect(checked(HIGHLIGHT)).toEqual([stanceName('Neutral')]);
      expect(checked(OTHER)).toEqual([]);
    });

    it('shows the saved defaults', async () => {
      mockValues.set('defaultHighlightStance', null);
      mockValues.set('defaultStance', 'lean-agree');
      render(<Options />);
      await hydrated();

      expect(checked(HIGHLIGHT)).toEqual([]);
      expect(checked(OTHER)).toEqual([stanceName('Lean agree')]);
    });

    it('saves a picked default and an unset one', async () => {
      render(<Options />);
      await hydrated();

      fireEvent.click(within(group(OTHER)).getByRole('radio', { name: stanceName('Disagree') }));
      // Picking the checked swatch again clears it.
      fireEvent.click(within(group(HIGHLIGHT)).getByRole('radio', { name: stanceName('Neutral') }));
      await click('Save');

      expect(mockValues.get('defaultStance')).toBe('disagree');
      expect(mockValues.get('defaultHighlightStance')).toBeNull();
      expect(screen.getByRole('status').textContent).toBe('Saved.');
    });

    it('picks with keys 1–5 inside a picker', async () => {
      render(<Options />);
      await hydrated();

      fireEvent.keyDown(within(group(HIGHLIGHT)).getByRole('radio', { name: stanceName('Agree') }), { key: '1' });
      expect(checked(HIGHLIGHT)).toEqual([stanceName('Agree')]);
    });
  });

  describe('Stance style', () => {
    const KEY = 'exo.rating.appearance.stance';
    const STYLES = ['1 of 4, Swatch', '2 of 4, Emoji', '3 of 4, Icon and label', '4 of 4, Face'];
    const styles = () => screen.getByRole('radiogroup', { name: 'Stance style' });
    const chosen = () =>
      within(styles())
        .getAllByRole('radio')
        .filter((r) => r.getAttribute('aria-checked') === 'true')
        .map((r) => r.getAttribute('aria-label'));
    const drawnAs = (name: string) => screen.getByRole('radiogroup', { name }).getAttribute('data-appearance');
    const pick = async (name: string) => {
      await act(async () => {
        fireEvent.click(within(styles()).getByRole('radio', { name }));
      });
    };

    it('offers the four styles, each with a preview of the five stances; face while none is saved', async () => {
      render(<Options />);
      await hydrated();

      expect(within(styles()).getAllByRole('radio').map((r) => r.getAttribute('aria-label'))).toEqual(STYLES);
      expect(chosen()).toEqual(['4 of 4, Face']);
      const previews = Array.from(styles().querySelectorAll('[data-slot=rating-preview]'));
      expect(previews.map((p) => p.getAttribute('data-appearance'))).toEqual(['swatch', 'emoji', 'icon-label', 'face']);
      for (const p of previews) expect(p.querySelectorAll('[data-slot=rating-item]')).toHaveLength(5);
      expect(screen.getByText('Stance style', { selector: 'span' })).toBeTruthy();
    });

    it('shows the saved style, one saved before face became the default included, and draws the stance defaults in it', async () => {
      mockValues.set(KEY, 'swatch');
      render(<Options />);
      await hydrated();

      expect(chosen()).toEqual(['1 of 4, Swatch']);
      expect(drawnAs('Default stance for highlights')).toBe('swatch');
    });

    it('a saved style it does not offer shows face', async () => {
      mockValues.set(KEY, 'sparkles');
      render(<Options />);
      await hydrated();

      expect(chosen()).toEqual(['4 of 4, Face']);
      expect(drawnAs('Default stance for other captures')).toBe('face');
    });

    it('a picked style redraws the stance defaults at once and is written on Save', async () => {
      render(<Options />);
      await hydrated();

      await pick('2 of 4, Emoji');
      expect(chosen()).toEqual(['2 of 4, Emoji']);
      expect(drawnAs('Default stance for highlights')).toBe('emoji');
      expect(drawnAs('Default stance for other captures')).toBe('emoji');
      expect(mockValues.has(KEY)).toBe(false);

      await click('Save');
      expect(mockValues.get(KEY)).toBe('emoji');
      expect(mockUpdates.at(-1)).toMatchObject({ stanceStyle: 'emoji' });
      expect(screen.getByRole('status').textContent).toBe('Saved.');
    });

    it('a style saved on the options page redraws the side panel picker live', async () => {
      mockShared = mockService();
      const settings = mockShared;
      const watch = (f: () => void) => {
        mockWatchers.add(f);
        return () => void mockWatchers.delete(f);
      };
      render(
        <LiveStanceStyle settings={settings} watch={watch}>
          <StancePicker value="agree" onChange={() => {}} size="compact" label="Panel stance" />
        </LiveStanceStyle>,
      );
      await waitFor(() => expect(drawnAs('Panel stance')).toBe('face'));
      render(<Options />);
      await hydrated();

      await pick('3 of 4, Icon and label');
      // Not saved yet: the panel keeps the saved style.
      expect(drawnAs('Panel stance')).toBe('face');
      await click('Save');
      await waitFor(() => expect(drawnAs('Panel stance')).toBe('icon-label'));
    });

    it('a style saved in the options inside the side panel redraws the panel picker live', async () => {
      mockShared = mockService();
      const settings = mockShared;
      const watch = (f: () => void) => {
        mockWatchers.add(f);
        return () => void mockWatchers.delete(f);
      };
      render(
        <LiveStanceStyle settings={settings} watch={watch}>
          <OptionsForm />
          <StancePicker value={null} onChange={() => {}} size="compact" label="Panel stance" />
        </LiveStanceStyle>,
      );
      await hydrated();

      await pick('2 of 4, Emoji');
      expect(drawnAs('Default stance for highlights')).toBe('emoji');
      expect(drawnAs('Panel stance')).toBe('face');
      await click('Save');
      await waitFor(() => expect(drawnAs('Panel stance')).toBe('emoji'));
    });
  });

  describe('Test connection', () => {
    const button = () => screen.getByRole('button', { name: 'Test connection' });
    /** The result the button is described by: shown beside it, not under Save. */
    const result = () => {
      const id = button().getAttribute('aria-describedby');
      expect(id).toBeTruthy();
      const el = document.getElementById(id!)!;
      expect(screen.getByRole('button', { name: 'Save' }).parentElement!.contains(el)).toBe(false);
      return el;
    };
    /** Whether `label`'s field is marked invalid, and the message it is described by. */
    const invalid = (label: string) => {
      const f = field(label);
      if (f.getAttribute('aria-invalid') !== 'true') return null;
      return document.getElementById(f.getAttribute('aria-describedby')!)?.textContent ?? '';
    };

    it('shows connected beside the button, politely', async () => {
      render(<Options />);
      await hydrated();

      await click('Test connection');

      expect(mockEnsureAccess).toHaveBeenCalledWith('https://ctxt.example.test/*');
      expect(screen.getByRole('status').textContent).toMatch(/^Connected/);
      expect(result().contains(screen.getByRole('status'))).toBe(true);
      expect(screen.queryByRole('alert')).toBeNull();
      expect(invalid('Server URL')).toBeNull();
      expect(invalid('API token')).toBeNull();
    });

    it('unreachable: the alert beside the button, the server URL marked and focused', async () => {
      mockClient = { ...healthy(), health: fail({ kind: 'unreachable', reason: 'network' }) };
      render(<Options />);
      await hydrated();

      await click('Test connection');

      expect(screen.getByRole('alert').textContent).toMatch(/^Unreachable: .*server is running/);
      expect(result().contains(screen.getByRole('alert'))).toBe(true);
      expect(invalid('Server URL')).toBe('Cannot reach this server.');
      expect(invalid('API token')).toBeNull();
      expect(document.activeElement).toBe(field('Server URL'));
    });

    it('unauthorized: the API token marked and focused', async () => {
      mockClient = { ...healthy(), profiles: fail({ kind: 'unauthorized', status: 401 }) };
      render(<Options />);
      await hydrated();

      await click('Test connection');

      expect(screen.getByRole('alert').textContent).toMatch(/^Unauthorized: .*API token/);
      expect(invalid('API token')).toBe('The server rejected this API token.');
      expect(invalid('Server URL')).toBeNull();
      expect(document.activeElement).toBe(field('API token'));
    });

    it('access to the server refused by the browser: the server URL marked, nothing sent', async () => {
      mockEnsureAccess.mockResolvedValue(false);
      const health = jest.fn(async () => ({ health: 'healthy' as const }));
      mockClient = { ...healthy(), health };
      render(<Options />);
      await hydrated();

      await click('Test connection');

      expect(screen.getByRole('alert').textContent).toMatch(/^No access: /);
      expect(invalid('Server URL')).toBe('This extension is not allowed to access this server.');
      expect(health).not.toHaveBeenCalled();
    });

    it('no answer and no host permission, as the worker finds: the server URL marked as no access', async () => {
      mockServerAccess = false;
      mockClient = { ...healthy(), health: fail({ kind: 'unreachable', reason: 'network' }) };
      render(<Options />);
      await hydrated();

      await click('Test connection');

      expect(screen.getByRole('alert').textContent).toMatch(/^No access: /);
      expect(invalid('Server URL')).toBe('This extension is not allowed to access this server.');
    });

    it('any other failure is named plainly, on the server URL', async () => {
      mockClient = { ...healthy(), health: fail({ kind: 'server', status: 502 }) };
      render(<Options />);
      await hydrated();

      await click('Test connection');

      expect(screen.getByRole('alert').textContent).toMatch(/^Server error: /);
      expect(invalid('Server URL')).toBe('This server answered with an error.');
      expect(document.activeElement).toBe(field('Server URL'));
    });

    it('a server URL that is not valid is marked and focused; nothing is tested', async () => {
      const health = jest.fn(async () => ({ health: 'healthy' as const }));
      mockClient = { ...healthy(), health };
      render(<Options />);
      await hydrated();

      fireEvent.change(field('Server URL'), { target: { value: 'ftp://ctxt.example.test' } });
      await click('Test connection');

      expect(screen.getByRole('alert').textContent).toBe('Not tested: the server URL is not valid.');
      expect(invalid('Server URL')).toBe('Use https, not ftp.');
      expect(document.activeElement).toBe(field('Server URL'));
      expect(health).not.toHaveBeenCalled();
      expect(mockEnsureAccess).not.toHaveBeenCalled();
    });

    it("editing a marked field clears its mark", async () => {
      mockClient = { ...healthy(), health: fail({ kind: 'unreachable', reason: 'network' }) };
      render(<Options />);
      await hydrated();
      await click('Test connection');
      expect(invalid('Server URL')).not.toBeNull();

      fireEvent.change(field('Server URL'), { target: { value: 'https://ctxt.example.test/x' } });

      expect(invalid('Server URL')).toBeNull();
      expect(field('Server URL').hasAttribute('aria-describedby')).toBe(false);
    });

    it('a later test that passes clears the marks', async () => {
      mockClient = { ...healthy(), profiles: fail({ kind: 'unauthorized', status: 401 }) };
      render(<Options />);
      await hydrated();
      await click('Test connection');
      expect(invalid('API token')).not.toBeNull();

      mockClient = healthy();
      await click('Test connection');

      expect(invalid('API token')).toBeNull();
      expect(screen.getByRole('status').textContent).toMatch(/^Connected/);
    });

    it('tests the saved server and says so while the form has another one', async () => {
      render(<Options />);
      await hydrated();

      fireEvent.change(field('Server URL'), { target: { value: 'https://other.example.test' } });

      expect(screen.getByText(/Save first to test the new server/)).toBeTruthy();
    });
  });

  describe('Save feedback', () => {
    const save = () => screen.getByRole('button', { name: 'Save' });
    const described = () => document.getElementById(save().getAttribute('aria-describedby') ?? '');

    it('the result is shown beside Save, and Save is described by it', async () => {
      render(<Options />);
      await hydrated();
      await click('Save');
      expect(screen.getByRole('status').textContent).toBe('Saved.');
      expect(described()?.contains(screen.getByRole('status'))).toBe(true);
    });

    it('a field that fails the check is marked and focused, with the reason beside Save', async () => {
      render(<Options />);
      await hydrated();
      const allow = field('Only capture on these domains');
      fireEvent.change(allow, { target: { value: 'not a domain' } });
      await click('Save');
      expect(screen.getByRole('alert').textContent).toMatch(/^Only capture on these domains: /);
      expect(described()?.contains(screen.getByRole('alert'))).toBe(true);
      expect(allow.getAttribute('aria-invalid')).toBe('true');
      expect(document.getElementById(allow.getAttribute('aria-describedby')!)?.textContent).toMatch(/is not a domain/);
      expect(document.activeElement).toBe(allow);
      fireEvent.change(allow, { target: { value: 'example.com' } });
      expect(allow.hasAttribute('aria-invalid')).toBe(false);
    });

    it('a save result goes when a test result comes', async () => {
      render(<Options />);
      await hydrated();
      fireEvent.change(field('Only capture on these domains'), { target: { value: 'not a domain' } });
      await click('Save');
      expect(screen.getByRole('alert')).toBeTruthy();
      await click('Test connection');
      expect(screen.queryByRole('alert')).toBeNull();
      expect(screen.getByRole('status').textContent).toMatch(/^Connected/);
    });

    it('a test result and a save result are not shown at once', async () => {
      mockClient = { ...healthy(), health: fail({ kind: 'unreachable', reason: 'network' }) };
      render(<Options />);
      await hydrated();
      await click('Test connection');
      await click('Save');
      expect(screen.queryByRole('alert')).toBeNull();
      expect(screen.getByRole('status').textContent).toBe('Saved.');
    });
  });

  describe('a setting the worker could not read', () => {
    const last = () => mockUpdates.at(-1)!;
    const enter = (label: string) => click(`Enter a new value: ${label}`);

    it('6a: an unreadable deny list stays out of a save of another field; meta is not written', async () => {
      mockBroken.set('domainDeny', 'unreadable');
      mockMeta.clear();
      render(<Options />);
      await hydrated();
      fireEvent.click(field(REDACT_LABEL));
      await click('Save');
      expect(last()).not.toHaveProperty('domainDeny');
      expect(last()).toMatchObject({ redactPreset: 'off' });
      expect(mockMeta.has('meta')).toBe(false);
    });

    it('6b: with the server unreadable, a save asks no access and sends no server', async () => {
      mockBroken.set('serverUrl', 'unreadable');
      mockMeta.clear();
      render(<Options />);
      await waitFor(() => expect(field('Instance name').value).toBe('default'));
      expect(field('Server URL').value).toBe('');
      expect(field('Server URL').disabled).toBe(true);
      fireEvent.change(field('Instance name'), { target: { value: 'work' } });
      await click('Save');
      expect(mockEnsureAccess).not.toHaveBeenCalled();
      expect(last()).not.toHaveProperty('serverUrl');
      expect(last()).not.toHaveProperty('lookupsEnabled');
      expect(mockStore.get('instanceName')).toBe('work');
      expect(mockMeta.has('meta')).toBe(false);
    });

    it('6c: renders empty and disabled with the message; "Enter a new value" puts it in the save, an empty list too', async () => {
      mockBroken.set('domainAllow', 'invalid');
      render(<Options />);
      await hydrated();
      const allow = field('Only capture on these domains');
      expect(allow.value).toBe('');
      expect(allow.disabled).toBe(true);
      expect(screen.getByText('Domain lists unreadable: captures and lookups are off. Save the domain lists again in options.')).toBeTruthy();
      await click('Save');
      expect(last()).not.toHaveProperty('domainAllow');
      await enter('Only capture on these domains');
      expect(field('Only capture on these domains').disabled).toBe(false);
      await click('Save');
      expect(last()).toMatchObject({ domainAllow: [] });
      expect(mockValues.get('domainAllow')).toEqual([]);
    });

    it('6d: the build default is never shown or sent for a failed server unless "Use default server" is clicked', async () => {
      mockBroken.set('serverUrl', 'invalid');
      const { container } = render(<Options />);
      await waitFor(() => expect(field('Instance name').value).toBe('default'));
      expect(field('Server URL').value).toBe('');
      expect(container.querySelector('input[value="https://ctxt.example.test"]')).toBeNull();
      expect(screen.getByText('Server setting unreadable, re-save in options.')).toBeTruthy();
      await click('Save');
      expect(JSON.stringify(mockUpdates)).not.toContain('https://ctxt.example.test');
      await click('Use default server');
      expect(field('Server URL').value).toBe('https://ctxt.example.test');
      await click('Save');
      expect(last()).toMatchObject({ serverUrl: 'https://ctxt.example.test' });
    });

    it('6e: a failed instance name is not replaced by the badge or the default', async () => {
      mockBroken.set('instanceName', 'invalid');
      render(<Options />);
      await hydrated();
      expect(field('Instance name').value).toBe('');
      await click('Save');
      expect(last()).not.toHaveProperty('instanceName');
    });

    it('6f: every failed field entered again writes meta', async () => {
      mockBroken.set('serverUrl', 'invalid');
      mockBroken.set('domainDeny', 'unreadable');
      mockMeta.clear();
      render(<Options />);
      await waitFor(() => expect(field('Instance name').value).toBe('default'));
      await enter('Server URL');
      fireEvent.change(field('Server URL'), { target: { value: 'https://ctxt.example.test' } });
      await enter('Never capture on these domains');
      await click('Save');
      expect(mockMeta.has('meta')).toBe(true);
    });

    it('7: the token waits for the server address', async () => {
      mockBroken.set('serverUrl', 'unreadable');
      render(<Options />);
      await waitFor(() => expect(field('Instance name').value).toBe('default'));
      expect(field('API token').disabled).toBe(true);
      expect(screen.getByText('Save the server address first.')).toBeTruthy();
    });
  });

  describe('19h: a server on another origin', () => {
    const PROFILE_HELP = "Changing the server clears the default profile. Enter one for the new server, or leave it empty to use that server's default.";
    const PIPELINE_HELP = "Changing the server clears the default pipeline. Enter one for the new server, or leave it empty to use that server's default.";

    beforeEach(() => {
      mockStore.set('defaultProfile', 'acme-matter');
      mockValues.set('defaultPipeline', 'a-pipe');
    });

    it('empties profile and pipeline with a help line; the saved origin again restores them', async () => {
      render(<Options />);
      await hydrated();
      expect(field('Default profile (optional)').value).toBe('acme-matter');
      fireEvent.change(field('Server URL'), { target: { value: 'https://other.example.test' } });
      expect(field('Default profile (optional)').value).toBe('');
      expect(field('Default pipeline (optional)').value).toBe('');
      expect(field('Default profile (optional)').placeholder).toBe('Server default');
      expect(screen.getByText(PROFILE_HELP)).toBeTruthy();
      expect(screen.getByText(PIPELINE_HELP)).toBeTruthy();
      fireEvent.change(field('Server URL'), { target: { value: 'https://ctxt.example.test/other-path' } });
      expect(field('Default profile (optional)').value).toBe('acme-matter');
      expect(field('Default pipeline (optional)').value).toBe('a-pipe');
      expect(screen.queryByText(PROFILE_HELP)).toBeNull();
    });

    it('a save leaves them out; the worker clears them; the fields show the placeholder', async () => {
      render(<Options />);
      await hydrated();
      fireEvent.change(field('Server URL'), { target: { value: 'https://other.example.test' } });
      await click('Save');
      expect(mockUpdates.at(-1)).not.toHaveProperty('defaultProfile');
      expect(mockUpdates.at(-1)).not.toHaveProperty('defaultPipeline');
      expect(mockStore.get('defaultProfile')).toBe('');
      expect(mockValues.get('defaultPipeline')).toBe('');
      expect(field('Default profile (optional)').value).toBe('');
      expect(field('Default profile (optional)').placeholder).toBe('Server default');
    });

    it('a profile typed after the change is saved for the new server', async () => {
      render(<Options />);
      await hydrated();
      fireEvent.change(field('Server URL'), { target: { value: 'https://other.example.test' } });
      fireEvent.change(field('Default profile (optional)'), { target: { value: 'beta' } });
      await click('Save');
      expect(mockUpdates.at(-1)).toMatchObject({ defaultProfile: 'beta' });
      expect(mockStore.get('defaultProfile')).toBe('beta');
    });
  });
});
