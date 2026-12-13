import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import type { BoundToken, PickedProfile } from '../../server-change';
import type { Profile } from '../../api/types';
import type { Stance } from '../../models/captures';
import { SettingsService, type ConnectionClient, type Store } from '../../worker/settings';
import { installDomShims } from '../../ui/testing/dom';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
installDomShims();

// The worker's settings service runs in-process over in-memory stores; build
// info and host access are faked. The page reaches the token only through
// the service, which never returns it.
const mockStore = new Map<string, string>();
const mockEnsureAccess = jest.fn<Promise<boolean>, [string]>();

function memory(key: string): Store<string> {
  return {
    ready: Promise.resolve(),
    get: () => mockStore.get(key) ?? '',
    set: async (v: string) => void mockStore.set(key, v),
  };
}

const mockValues = new Map<string, unknown>();

function value<T>(key: string, initial: T): Store<T> {
  return {
    ready: Promise.resolve(),
    get: () => (mockValues.has(key) ? (mockValues.get(key) as T) : initial),
    set: async (v: T) => void mockValues.set(key, v),
  };
}

const REDACT_LABEL = 'Redact secret-shaped text before sending (best effort)';

let mockToken: BoundToken = { origin: '', token: '' };

// What the server answers to the connection test and the profile list.
let mockClient: ConnectionClient;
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

const mockService = new SettingsService(
  {
    instanceName: memory('instanceName'),
    serverUrl: memory('serverUrl'),
    defaultProfile: memory('defaultProfile'),
    defaultPipeline: value('defaultPipeline', ''),
    domainAllow: value<string[]>('domainAllow', []),
    domainDeny: value<string[]>('domainDeny', []),
    lookupsEnabled: value('lookupsEnabled', false),
    redactEnabled: value('redactEnabled', true),
    redactCustom: value<string[]>('redactCustom', []),
    defaultHighlightStance: value<Stance | null>('defaultHighlightStance', 'neutral'),
    defaultStance: value<Stance | null>('defaultStance', null),
    token: { ready: Promise.resolve(), get: () => mockToken, set: async (v) => void (mockToken = v) },
    activeProfile: value<PickedProfile | null>('activeProfile', null),
  },
  { connect: async () => mockClient },
);

/** The saved token, if it would be sent to the saved server. */
const savedToken = () => (mockToken.origin === new URL(mockStore.get('serverUrl') ?? '').origin ? mockToken.token : '');

jest.mock('../../services/settings', () => ({
  settingsService: { get: () => mockService },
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

const field = (label: string) => screen.getByLabelText(label) as HTMLInputElement;

function seed(url: string, token: string) {
  mockStore.clear();
  mockValues.clear();
  mockStore.set('instanceName', 'default');
  mockStore.set('serverUrl', url);
  mockToken = { origin: new URL(url).origin, token };
  mockStore.set('defaultProfile', '');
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

  it('says the token lasts until the browser closes and belongs to this server', async () => {
    render(<Options />);
    await hydrated();

    const hint = screen.getByText(/until the browser closes/).textContent ?? '';
    expect(hint).toMatch(/enter it again after a restart/);
    expect(hint).toMatch(/changing the server removes it/);
    expect(hint).not.toMatch(/unencrypted/);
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

  it('removes the saved token', async () => {
    render(<Options />);
    await hydrated();

    await click('Remove saved API token');

    expect(savedToken()).toBe('');
    expect(screen.queryByRole('button', { name: 'Remove saved API token' })).toBeNull();
    expect(screen.getByRole('status').textContent).toBe('API token removed.');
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
    expect(mockValues.get('redactEnabled')).toBe(false);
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

    expect(mockValues.has('domainDeny')).toBe(false);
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

      expect(checked(HIGHLIGHT)).toEqual(['Neutral']);
      expect(checked(OTHER)).toEqual([]);
    });

    it('shows the saved defaults', async () => {
      mockValues.set('defaultHighlightStance', null);
      mockValues.set('defaultStance', 'lean-agree');
      render(<Options />);
      await hydrated();

      expect(checked(HIGHLIGHT)).toEqual([]);
      expect(checked(OTHER)).toEqual(['Lean agree']);
    });

    it('saves a picked default and an unset one', async () => {
      render(<Options />);
      await hydrated();

      fireEvent.click(within(group(OTHER)).getByRole('radio', { name: 'Disagree' }));
      // Picking the checked swatch again clears it.
      fireEvent.click(within(group(HIGHLIGHT)).getByRole('radio', { name: 'Neutral' }));
      await click('Save');

      expect(mockValues.get('defaultStance')).toBe('disagree');
      expect(mockValues.get('defaultHighlightStance')).toBeNull();
      expect(screen.getByRole('status').textContent).toBe('Saved.');
    });

    it('picks with keys 1–5 inside a picker', async () => {
      render(<Options />);
      await hydrated();

      fireEvent.keyDown(within(group(HIGHLIGHT)).getByRole('radio', { name: 'Agree' }), { key: '1' });
      expect(checked(HIGHLIGHT)).toEqual(['Agree']);
    });
  });

  describe('Test connection', () => {
    it('shows connected', async () => {
      render(<Options />);
      await hydrated();

      await click('Test connection');

      expect(mockEnsureAccess).toHaveBeenCalledWith('https://ctxt.example.test/*');
      expect(screen.getByRole('status').textContent).toMatch(/^Connected/);
      expect(screen.queryByRole('alert')).toBeNull();
    });

    it('shows unreachable', async () => {
      mockClient = { ...healthy(), health: fail({ kind: 'unreachable', reason: 'network' }) };
      render(<Options />);
      await hydrated();

      await click('Test connection');

      expect(screen.getByRole('alert').textContent).toMatch(/^Unreachable: .*server is running/);
    });

    it('shows unauthorized', async () => {
      mockClient = { ...healthy(), profiles: fail({ kind: 'unauthorized', status: 401 }) };
      render(<Options />);
      await hydrated();

      await click('Test connection');

      expect(screen.getByRole('alert').textContent).toMatch(/^Unauthorized: .*API token/);
    });

    it('tests the saved server and says so while the form has another one', async () => {
      render(<Options />);
      await hydrated();

      fireEvent.change(field('Server URL'), { target: { value: 'https://other.example.test' } });

      expect(screen.getByText(/Save first to test the new server/)).toBeTruthy();
    });
  });
});
