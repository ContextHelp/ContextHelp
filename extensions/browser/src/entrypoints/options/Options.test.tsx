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

const REDACT_LABEL = 'Redact before sending';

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

// The server's pipelines, for the default pipeline picker.
let mockPipelines: () => Promise<{ name: string; description: string }[]>;
jest.mock('../../services/api', () => ({
  apiService: { get: () => ({ profiles: () => mockClient.profiles(), pipelines: () => mockPipelines() }) },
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

// Settings pages hear the worker's settings:changed through this.
jest.mock('../../data/settings-events', () => ({
  watchSettingsChanged: (f: () => void) => {
    mockWatchers.add(f);
    return () => void mockWatchers.delete(f);
  },
}));

import { Options } from './Options';
import { Settings } from './Settings';
import { stanceName } from '../../ui/testing/stance';
import { LiveStanceStyle } from '../../data/stance-style';
import { StancePicker } from '../../ui/composites/StancePicker';

const field = (label: string) => screen.getByLabelText(label, { selector: 'input, textarea' }) as HTMLInputElement;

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
  mockValues.set('reviewQueued', { on: true });
  mockMeta.set('meta', { seeded: true });
  mockWatchers.clear();
  mockShared = undefined;
}

async function click(name: string) {
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name }));
  });
}

type PageName = 'Servers' | 'Defaults' | 'Open ctxt in' | 'Privacy';

/** The settings root, once the worker's view is in. */
async function rootShown() {
  await screen.findByRole('navigation', { name: 'Settings pages' });
}

/** Open a page from the root. */
async function open(page: PageName) {
  await rootShown();
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: page }));
  });
  await screen.findByRole('heading', { level: 1, name: page });
}

/** The options page, on `page`. */
async function onPage(page: PageName) {
  const r = render(<Options />);
  await open(page);
  return r;
}

async function hydrated(url = 'https://ctxt.example.test') {
  await waitFor(() => expect(field('Server URL').value).toBe(url));
}

/** The save bar's state text. */
const saveStatus = () => document.getElementById('save-status')!.textContent;
const saveButton = () => screen.getByRole('button', { name: 'Save' }) as HTMLButtonElement;
/** Save is off (aria-disabled: it keeps focus, a submit does nothing). */
const saveOff = () => saveButton().getAttribute('aria-disabled') === 'true';
/** The save bar's alert text: empty unless a save needs fixing or failed. */
const saveAlert = () => document.getElementById('save-alert')!.textContent;

beforeEach(() => {
  mockClient = healthy();
  mockServerAccess = true;
  mockEnsureAccess.mockReset().mockResolvedValue(true);
  mockEnsureTabs.mockReset().mockResolvedValue(true);
  mockRevokeTabs.mockReset().mockResolvedValue(undefined);
  mockLookupStatus = 'unchecked';
  mockBrowser = 'chrome';
  mockPipelines = async () => [
    { name: 'quick', description: '' },
    { name: 'digest', description: 'Daily digest' },
  ];
  seed('https://ctxt.example.test', 'old-token');
});

describe('Settings root', () => {
  const row = (name: string) => screen.getByRole('button', { name });
  const summary = (name: string) => document.getElementById(row(name).getAttribute('aria-describedby')!)!.textContent;

  it('lists Servers, Defaults, Open ctxt in and Privacy, each with what it holds now', async () => {
    mockStore.set('instanceName', 'Home');
    mockStore.set('defaultProfile', 'research');
    mockValues.set('defaultHighlightStance', null);
    mockValues.set('domainDeny', ['ads.example.com']);
    render(<Options />);
    await rootShown();

    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Settings');
    // The title 15/18 semibold, from the type scale.
    expect(screen.getByRole('heading', { level: 1 }).className.split(/\s+/)).toEqual(expect.arrayContaining(['text-heading', 'font-semibold']));
    expect(within(screen.getByRole('navigation', { name: 'Settings pages' })).getAllByRole('button').map((b) => b.getAttribute('aria-labelledby') && document.getElementById(b.getAttribute('aria-labelledby')!)!.textContent)).toEqual([
      'Servers',
      'Defaults',
      'Open ctxt in',
      'Privacy',
    ]);
    expect(summary('Servers')).toBe('Home (active) · 1 server');
    expect(summary('Defaults')).toBe('Profile research · no default stance · server pipeline');
    expect(summary('Open ctxt in')).toBe('Side panel');
    expect(summary('Privacy')).toBe('Page lookups off · redaction default · domains');
  });

  it('Firefox: the panel is the Sidebar', async () => {
    mockBrowser = 'firefox';
    render(<Options />);
    await rootShown();
    expect(summary('Open ctxt in')).toBe('Sidebar');
  });

  it('the options page root has no Back; in the panel its Back closes settings', async () => {
    const { unmount } = render(<Options />);
    await rootShown();
    expect(screen.queryByRole('button', { name: 'Back' })).toBeNull();
    unmount();

    const close = jest.fn();
    render(<Settings onClose={close} />);
    await rootShown();
    // In the panel, opening settings moves focus to their title.
    expect(document.activeElement).toBe(screen.getByRole('heading', { level: 1, name: 'Settings' }));
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(close).toHaveBeenCalledTimes(1);
  });

  // As drawn: Back is as wide as its content (6 + 18 + 4 + label + 10), the
  // title takes the rest, and only the right end keeps a fixed 64px block.
  it('the header: Back sized by its content, the title the rest, a 64px block at the right end', async () => {
    render(<Settings onClose={() => undefined} />);
    await rootShown();
    const back = screen.getByRole('button', { name: 'Back' });
    const title = screen.getByRole('heading', { level: 1, name: 'Settings' });
    const header = title.parentElement!;
    const cls = (el: Element) => (el.getAttribute('class') ?? '').split(/\s+/);
    expect(back.parentElement).toBe(header);
    expect(cls(back)).toEqual(expect.arrayContaining(['shrink-0', 'pl-1.5', 'pr-2.5', 'gap-1']));
    expect(cls(title)).toEqual(expect.arrayContaining(['grow', 'basis-0', 'text-center']));
    // Its ink a pixel under the line's centre, where the design sets it.
    expect(cls(title)).toEqual(expect.arrayContaining(['relative', 'top-px']));
    const end = header.lastElementChild!;
    expect(end).not.toBe(title);
    expect(cls(end)).toEqual(expect.arrayContaining(['w-16', 'shrink-0']));
    expect(header.querySelectorAll('.w-16')).toHaveLength(1);
  });

  it('a row opens its page with focus on the title; Back returns to the root with focus on that row', async () => {
    render(<Options />);
    await rootShown();
    // The options page leaves focus where the page load put it.
    expect(document.activeElement).toBe(document.body);

    await open('Privacy');
    expect(document.activeElement).toBe(screen.getByRole('heading', { level: 1, name: 'Privacy' }));

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    });
    expect(document.activeElement).toBe(row('Privacy'));
  });

  it('opened on a page (Privacy): that page, focus on its title; Back goes to the root, on that row', async () => {
    render(<Settings onClose={() => {}} page="privacy" />);
    await waitFor(() => expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Privacy'));
    expect(document.activeElement).toBe(screen.getByRole('heading', { level: 1, name: 'Privacy' }));
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    });
    expect(document.activeElement).toBe(row('Privacy'));
  });

  it('a save on a page shows in the root summary on Back', async () => {
    render(<Options />);
    await open('Open ctxt in');
    fireEvent.click(screen.getByRole('radio', { name: 'Window' }));
    await click('Save');
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    });
    expect(summary('Open ctxt in')).toBe('Window');
  });

  it('a settings change made elsewhere shows in the root without reopening it', async () => {
    // One worker: the other page's write reaches the same service.
    mockShared = mockService();
    const worker = mockShared;
    render(<Options />);
    await rootShown();
    expect(summary('Open ctxt in')).toBe('Side panel');
    await act(async () => {
      await worker.update({ openIn: 'window' });
    });
    await waitFor(() => expect(summary('Open ctxt in')).toBe('Window'));
  });

  it('settings that cannot be read: says so, with why, and Retry reads them again', async () => {
    mockShared = mockService();
    const get = mockShared.get.bind(mockShared);
    mockShared.get = async () => {
      throw new Error('The worker did not answer');
    };
    render(<Settings onClose={() => {}} />);
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toBe('Settings could not be read.The worker did not answer.');
    expect(screen.getByRole('heading', { level: 1, name: 'Settings' })).toBeTruthy();
    expect(screen.queryByRole('navigation', { name: 'Settings pages' })).toBeNull();
    mockShared.get = async () => {
      throw 'no worker';
    };
    await click('Retry');
    expect(screen.getByRole('alert').textContent).toBe('Settings could not be read.no worker.');
    mockShared.get = get;
    await click('Retry');
    await rootShown();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('Back drops unsaved edits on the page', async () => {
    render(<Options />);
    await open('Servers');
    await hydrated();
    fireEvent.change(field('Instance name'), { target: { value: 'unsaved' } });
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    });
    expect(mockUpdates).toEqual([]);
    await open('Servers');
    expect(field('Instance name').value).toBe('default');
  });
});

describe('Save bar', () => {
  it('paints no ground of its own: the panel shows through, as on the page above it', async () => {
    await onPage('Servers');
    await hydrated();
    const bar = document.getElementById('save-status')!.closest('div.border-t')!;
    expect(bar.className).not.toMatch(/\bbg-[\w-]+/);
  });

  it('clean: says so, Save is off, no Cancel', async () => {
    await onPage('Servers');
    await hydrated();
    expect(saveStatus()).toBe('No unsaved changes');
    expect(saveOff()).toBe(true);
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull();
  });

  it('Save while clean sends nothing and keeps the bar as it was', async () => {
    await onPage('Servers');
    await hydrated();
    await click('Save');
    expect(mockUpdates).toEqual([]);
    expect(saveStatus()).toBe('No unsaved changes');
  });

  it('an edit: "Unsaved changes", Cancel and Save; Cancel puts the saved values back', async () => {
    await onPage('Servers');
    await hydrated();
    fireEvent.change(field('Instance name'), { target: { value: 'work' } });
    expect(saveStatus()).toBe('Unsaved changes');
    expect(saveOff()).toBe(false);
    await click('Cancel');
    expect(field('Instance name').value).toBe('default');
    // Cancel goes as it is pressed: focus moves to Save, not to the page.
    expect(document.activeElement).toBe(saveButton());
    expect(saveStatus()).toBe('No unsaved changes');
    expect(mockUpdates).toEqual([]);
  });

  it('a save: "Saved." in the bar, Save described by it', async () => {
    await onPage('Servers');
    await hydrated();
    fireEvent.change(field('Instance name'), { target: { value: 'work' } });
    saveButton().focus();
    await click('Save');
    expect(saveStatus()).toBe('Saved.');
    expect(saveButton().getAttribute('aria-describedby')).toBe('save-status save-alert');
    // Save keeps focus after the save turns it off.
    expect(document.activeElement).toBe(saveButton());
    expect(saveOff()).toBe(true);
  });

  it('a field that fails the check is marked and focused; the bar says how many to fix, as an alert', async () => {
    await onPage('Privacy');
    const deny = field('Never capture on these domains');
    fireEvent.change(deny, { target: { value: 'not a domain' } });
    fireEvent.keyDown(deny, { key: 'Enter' });
    await click('Save');
    expect(saveAlert()).toBe('Fix 1 field to save');
    expect(deny.getAttribute('aria-invalid')).toBe('true');
    expect(deny.getAttribute('aria-describedby')).toBe('domainDeny-error domainDeny-help');
    expect(document.getElementById('domainDeny-error')?.textContent).toMatch(/is not a domain/);
    expect(document.activeElement).toBe(deny);
    expect(mockUpdates).toEqual([]);
    fireEvent.click(screen.getByRole('button', { name: 'Remove not a domain' }));
    expect(deny.hasAttribute('aria-invalid')).toBe(false);
    expect(saveAlert()).toBe('');
    expect(saveStatus()).toBe('No unsaved changes');
  });

  it('a save the worker refuses says why, as an alert', async () => {
    mockShared = mockService();
    mockShared.update = async () => {
      throw new Error('settings unavailable');
    };
    await onPage('Open ctxt in');
    fireEvent.click(screen.getByRole('radio', { name: 'Window' }));
    await click('Save');
    expect(saveAlert()).toBe('Not saved: settings unavailable.');
  });
});

describe('Servers page', () => {
  beforeEach(async () => {
    await onPage('Servers');
    await hydrated();
  });

  it('never shows the saved token, only that one is saved', () => {
    expect(field('API token').value).toBe('');
    expect(document.body.innerHTML).not.toContain('old-token');
    expect(screen.getByText(/An API token is saved/)).toBeTruthy();
  });

  it('keeps the saved token when the field is left blank', async () => {
    fireEvent.change(field('Instance name'), { target: { value: 'work' } });
    await click('Save');
    expect(savedToken()).toBe('old-token');
    expect(mockStore.get('instanceName')).toBe('work');
    expect(saveStatus()).toBe('Saved.');
  });

  it('clears the saved token when the server origin changes', async () => {
    fireEvent.change(field('Server URL'), { target: { value: 'https://other.example.test' } });
    await click('Save');
    expect(mockStore.get('serverUrl')).toBe('https://other.example.test');
    expect(savedToken()).toBe('');
    expect(screen.queryByText(/An API token is saved/)).toBeNull();
    expect(saveStatus()).toMatch(/enter the API token for the new server/);
  });

  it('says the Firefox server access covers every port on the host', () => {
    expect(screen.getByText(/In Firefox, that access covers every port on the server's host\./)).toBeTruthy();
  });

  it('keeps the token when only the path changes', async () => {
    fireEvent.change(field('Server URL'), { target: { value: 'https://ctxt.example.test/prefix' } });
    await click('Save');
    expect(savedToken()).toBe('old-token');
    expect(saveStatus()).toBe('Saved.');
  });

  it('saves a token entered together with a new server, then empties the field', async () => {
    fireEvent.change(field('Server URL'), { target: { value: 'https://other.example.test' } });
    fireEvent.change(field('API token'), { target: { value: 'new-token' } });
    await click('Save');
    expect(savedToken()).toBe('new-token');
    expect(field('API token').value).toBe('');
  });

  it('Forget token removes the saved token; the page then shows none is saved', async () => {
    await click('Forget token');
    expect(savedToken()).toBe('');
    expect(screen.queryByRole('button', { name: 'Forget token' })).toBeNull();
    expect(screen.queryByText(/An API token is saved/)).toBeNull();
    expect(screen.getByText('API token forgotten.')).toBeTruthy();
  });

  it('says where the token is kept, that Forget token is not erasure, and to revoke a key that may be exposed', () => {
    const help = screen.getByText(/Saved on this computer/).textContent ?? '';
    expect(help).toContain(
      'Saved on this computer in the browser profile, unencrypted, and kept across browser restarts. ' +
        'Tied to this server: changing the server removes it. Forget token removes it from the extension, ' +
        'but copies can stay on disk until the browser compacts its files: if this profile may have been copied, ' +
        'revoke the key on the server.',
    );
    expect(help).not.toMatch(/memory|enter it again/);
  });

  it('keeps the token out of the password manager', () => {
    expect(field('API token').getAttribute('autocomplete')).toBe('new-password');
  });

  it('rejects a server URL with a user name or password and saves nothing', async () => {
    fireEvent.change(field('Server URL'), { target: { value: 'https://user:pw@other.example.test' } });
    await click('Save');
    expect(mockEnsureAccess).not.toHaveBeenCalled();
    expect(mockStore.get('serverUrl')).toBe('https://ctxt.example.test');
    expect(savedToken()).toBe('old-token');
    expect(saveAlert()).toBe('Fix 1 field to save');
    expect(document.getElementById('serverUrl-error')?.textContent).toMatch(/user name or password/);
    expect(document.activeElement).toBe(field('Server URL'));
  });

  it('says a different server clears the default profile and pipeline, which the worker does on save', async () => {
    const CLEARS = 'Saving a different server clears the default profile and pipeline: choose them again in Defaults.';
    mockStore.set('defaultProfile', 'acme-matter');
    mockValues.set('defaultPipeline', 'a-pipe');
    expect(screen.queryByText(CLEARS)).toBeNull();
    fireEvent.change(field('Server URL'), { target: { value: 'https://ctxt.example.test/other-path' } });
    expect(screen.queryByText(CLEARS)).toBeNull();
    fireEvent.change(field('Server URL'), { target: { value: 'https://other.example.test' } });
    expect(screen.getByText(CLEARS)).toBeTruthy();
    await click('Save');
    expect(mockUpdates.at(-1)).not.toHaveProperty('defaultProfile');
    expect(mockStore.get('defaultProfile')).toBe('');
    expect(mockValues.get('defaultPipeline')).toBe('');
  });
});

describe('Servers page: access and lookups', () => {
  it.each([
    ['chrome', 'http://127.0.0.1:8080/*'],
    ['firefox', 'http://127.0.0.1/*'],
  ] as const)('%s: Save asks for access to the server as that browser matches it', async (browser, pattern) => {
    mockBrowser = browser;
    await onPage('Servers');
    await hydrated();
    fireEvent.change(field('Server URL'), { target: { value: 'http://127.0.0.1:8080' } });
    await click('Save');
    expect(mockEnsureAccess).toHaveBeenCalledWith(pattern);
    expect(mockStore.get('serverUrl')).toBe('http://127.0.0.1:8080');
  });

  it('saving a server that is not local turns lookups off and gives the tabs grant back', async () => {
    seed('http://localhost:8080', '');
    mockValues.set('lookupsEnabled', true);
    await onPage('Servers');
    await hydrated('http://localhost:8080');
    fireEvent.change(field('Server URL'), { target: { value: 'https://ctxt.example.test' } });
    await click('Save');
    expect(mockValues.get('lookupsEnabled')).toBe(false);
    expect(mockRevokeTabs).toHaveBeenCalled();
  });

  it('saving another local server keeps lookups and the grant', async () => {
    seed('http://localhost:8080', '');
    mockValues.set('lookupsEnabled', true);
    await onPage('Servers');
    await hydrated('http://localhost:8080');
    fireEvent.change(field('Server URL'), { target: { value: 'http://localhost:9090' } });
    await click('Save');
    expect(mockValues.get('lookupsEnabled')).toBe(true);
    expect(mockRevokeTabs).not.toHaveBeenCalled();
  });
});

describe('Test connection', () => {
  const button = () => screen.getByRole('button', { name: 'Test connection' });
  /** The result the button is described by: shown beside it, not in the save bar. */
  const result = () => {
    const id = button().getAttribute('aria-describedby');
    expect(id).toBeTruthy();
    const el = document.getElementById(id!)!;
    expect(saveButton().parentElement!.contains(el)).toBe(false);
    return el;
  };
  /** Whether `label`'s field is marked invalid, and the message it is described by. */
  const invalid = (label: string) => {
    const f = field(label);
    if (f.getAttribute('aria-invalid') !== 'true') return null;
    return document.getElementById(f.getAttribute('aria-describedby')!.split(' ')[0])?.textContent ?? '';
  };
  const page = async () => {
    await onPage('Servers');
    await hydrated();
  };

  it('shows connected beside the button, politely', async () => {
    await page();
    await click('Test connection');
    expect(mockEnsureAccess).toHaveBeenCalledWith('https://ctxt.example.test/*');
    expect(result().getAttribute('role')).toBe('status');
    expect(result().textContent).toMatch(/^Connected/);
    expect(within(result()).queryByRole('alert')).toBeNull();
    expect(saveAlert()).toBe('');
    expect(invalid('Server URL')).toBeNull();
    expect(invalid('API token')).toBeNull();
  });

  it('unreachable: the alert beside the button, the server URL marked and focused', async () => {
    mockClient = { ...healthy(), health: fail({ kind: 'unreachable', reason: 'network' }) };
    await page();
    await click('Test connection');
    expect(within(result()).getByRole('alert').textContent).toMatch(/^Unreachable: .*server is running/);
    expect(invalid('Server URL')).toBe('Cannot reach this server.');
    expect(invalid('API token')).toBeNull();
    expect(document.activeElement).toBe(field('Server URL'));
  });

  it('unauthorized: the API token marked and focused', async () => {
    mockClient = { ...healthy(), profiles: fail({ kind: 'unauthorized', status: 401 }) };
    await page();
    await click('Test connection');
    expect(within(result()).getByRole('alert').textContent).toMatch(/^Unauthorized: .*API token/);
    expect(invalid('API token')).toMatch(/^The server rejected this API token\./);
    expect(invalid('Server URL')).toBeNull();
    expect(document.activeElement).toBe(field('API token'));
    // A test's mark is not a save to fix: the save bar stays as it was.
    expect(saveAlert()).toBe('');
    expect(saveStatus()).toBe('No unsaved changes');
  });

  it('access to the server refused by the browser: the server URL marked, nothing sent', async () => {
    mockEnsureAccess.mockResolvedValue(false);
    const health = jest.fn(async () => ({ health: 'healthy' as const }));
    mockClient = { ...healthy(), health };
    await page();
    await click('Test connection');
    expect(within(result()).getByRole('alert').textContent).toMatch(/^No access: /);
    expect(invalid('Server URL')).toBe('This extension is not allowed to access this server.');
    expect(health).not.toHaveBeenCalled();
  });

  it('no answer and no host permission, as the worker finds: the server URL marked as no access', async () => {
    mockServerAccess = false;
    mockClient = { ...healthy(), health: fail({ kind: 'unreachable', reason: 'network' }) };
    await page();
    await click('Test connection');
    expect(within(result()).getByRole('alert').textContent).toMatch(/^No access: /);
    expect(invalid('Server URL')).toBe('This extension is not allowed to access this server.');
  });

  it('any other failure is named plainly, on the server URL', async () => {
    mockClient = { ...healthy(), health: fail({ kind: 'server', status: 502 }) };
    await page();
    await click('Test connection');
    expect(within(result()).getByRole('alert').textContent).toMatch(/^Server error: /);
    expect(invalid('Server URL')).toBe('This server answered with an error.');
    expect(document.activeElement).toBe(field('Server URL'));
  });

  it('a server URL that is not valid is marked and focused; nothing is tested', async () => {
    const health = jest.fn(async () => ({ health: 'healthy' as const }));
    mockClient = { ...healthy(), health };
    await page();
    fireEvent.change(field('Server URL'), { target: { value: 'ftp://ctxt.example.test' } });
    await click('Test connection');
    expect(within(result()).getByRole('alert').textContent).toBe('Not tested: the server URL is not valid.');
    expect(invalid('Server URL')).toBe('Use https, not ftp.');
    expect(document.activeElement).toBe(field('Server URL'));
    expect(health).not.toHaveBeenCalled();
    expect(mockEnsureAccess).not.toHaveBeenCalled();
  });

  it('editing a marked field clears its mark', async () => {
    mockClient = { ...healthy(), health: fail({ kind: 'unreachable', reason: 'network' }) };
    await page();
    await click('Test connection');
    expect(invalid('Server URL')).not.toBeNull();
    fireEvent.change(field('Server URL'), { target: { value: 'https://ctxt.example.test/x' } });
    expect(invalid('Server URL')).toBeNull();
    expect(field('Server URL').hasAttribute('aria-describedby')).toBe(false);
  });

  it('a later test that passes clears the marks', async () => {
    mockClient = { ...healthy(), profiles: fail({ kind: 'unauthorized', status: 401 }) };
    await page();
    await click('Test connection');
    expect(invalid('API token')).not.toBeNull();
    mockClient = healthy();
    await click('Test connection');
    expect(invalid('API token')).toBeNull();
    expect(result().textContent).toMatch(/^Connected/);
  });

  it('tests the saved server and says so while the page has another one', async () => {
    await page();
    fireEvent.change(field('Server URL'), { target: { value: 'https://other.example.test' } });
    expect(screen.getByText(/Save first to test the new server/)).toBeTruthy();
  });

  it('a test result and a save result are not shown at once', async () => {
    mockClient = { ...healthy(), health: fail({ kind: 'unreachable', reason: 'network' }) };
    await page();
    await click('Test connection');
    fireEvent.change(field('Instance name'), { target: { value: 'work' } });
    await click('Save');
    expect(within(result()).queryByRole('alert')).toBeNull();
    expect(saveStatus()).toBe('Saved.');
    mockClient = healthy();
    await click('Test connection');
    expect(saveStatus()).toBe('No unsaved changes');
  });
});

describe('Defaults page', () => {
  const trigger = (label: string) => screen.getByRole('combobox', { name: label });
  const options = () => screen.getAllByRole('option').map((o) => o.textContent);
  const openSelect = async (label: string) => {
    await act(async () => {
      fireEvent.keyDown(trigger(label), { key: 'ArrowDown' });
    });
    await screen.findByRole('listbox');
  };
  const choose = async (label: string, option: string) => {
    await openSelect(label);
    await act(async () => {
      fireEvent.click(screen.getByRole('option', { name: option }));
    });
  };

  it('picks the profile from the server\'s list; none is the server default', async () => {
    await onPage('Defaults');
    await waitFor(() => expect(trigger('Profile').textContent).toBe('Server default'));
    await openSelect('Profile');
    expect(options()).toEqual(['Server default', 'work', 'home']);
    await act(async () => {
      fireEvent.click(screen.getByRole('option', { name: 'home' }));
    });
    expect(trigger('Profile').textContent).toBe('home');
    await click('Save');
    expect(mockStore.get('defaultProfile')).toBe('home');
  });

  it('"No default" when the server marks no profile as its default', async () => {
    mockClient = {
      ...healthy(),
      profiles: async () => [{ slug: 'work', description: '', tags: [], default: false }],
    };
    await onPage('Defaults');
    await waitFor(() => expect(trigger('Profile').textContent).toBe('No default'));
  });

  it('keeps a saved profile the list lacks', async () => {
    mockStore.set('defaultProfile', 'archived');
    await onPage('Defaults');
    await waitFor(() => expect(trigger('Profile').textContent).toBe('archived'));
    await openSelect('Profile');
    expect(options()).toEqual(['Server default', 'work', 'home', 'archived']);
  });

  it('a profile list that cannot be loaded leaves a text field, with why', async () => {
    mockClient = { ...healthy(), profiles: fail({ kind: 'unreachable', reason: 'network' }) };
    await onPage('Defaults');
    await waitFor(() => expect(screen.getByText(/Could not load the server's profiles/)).toBeTruthy());
    fireEvent.change(field('Profile'), { target: { value: 'typed' } });
    await click('Save');
    expect(mockStore.get('defaultProfile')).toBe('typed');
  });

  it('picks the pipeline from the server\'s list, and back to the server default', async () => {
    mockValues.set('defaultPipeline', 'digest');
    await onPage('Defaults');
    await waitFor(() => expect(trigger('Pipeline').textContent).toBe('digest'));
    await openSelect('Pipeline');
    expect(options()).toEqual(['Server default', 'quick', 'digest']);
    expect(screen.getByRole('option', { name: 'digest' }).getAttribute('aria-selected')).toBe('true');
    await act(async () => {
      fireEvent.click(screen.getByRole('option', { name: 'Server default' }));
    });
    await click('Save');
    expect(mockValues.get('defaultPipeline')).toBe('');
  });

  it('the picked pipeline is told by its fill and weight, with no check mark', async () => {
    mockValues.set('defaultPipeline', 'digest');
    await onPage('Defaults');
    await waitFor(() => expect(trigger('Pipeline').textContent).toBe('digest'));
    await openSelect('Pipeline');
    const picked = screen.getByRole('option', { name: 'digest' });
    expect(picked.getAttribute('aria-selected')).toBe('true');
    expect(picked.className).toContain('data-[state=checked]:bg-info-bg');
    expect(picked.className).toContain('data-[state=checked]:font-semibold');
    for (const o of screen.getAllByRole('option')) expect(o.querySelector('svg')).toBeNull();
  });

  it('a pipeline list that cannot be loaded leaves a text field, with why', async () => {
    mockPipelines = fail({ kind: 'forbidden', status: 403 });
    await onPage('Defaults');
    await waitFor(() => expect(screen.getByText(/Could not load the server's pipelines/)).toBeTruthy());
    fireEvent.change(field('Pipeline'), { target: { value: 'quick' } });
    await click('Save');
    expect(mockValues.get('defaultPipeline')).toBe('quick');
  });

  it('an unreadable profile is shown disabled, left out of a save, and can be entered again', async () => {
    mockBroken.set('defaultProfile', 'unreadable');
    await onPage('Defaults');
    await waitFor(() => expect(trigger('Profile').hasAttribute('disabled')).toBe(true));
    expect(screen.getByText('Default profile setting unreadable, re-save in options.')).toBeTruthy();
    await choose('Pipeline', 'quick');
    await click('Save');
    expect(mockUpdates.at(-1)).not.toHaveProperty('defaultProfile');
    await click('Enter a new value: Profile');
    await click('Save');
    expect(mockUpdates.at(-1)).toMatchObject({ defaultProfile: '' });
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
  const OTHER = 'Default stance for page and element captures';

  it('starts highlights at neutral and other captures at no stance, each with its help', async () => {
    await onPage('Defaults');
    expect(checked(HIGHLIGHT)).toEqual([stanceName('Neutral')]);
    expect(checked(OTHER)).toEqual([]);
    expect(screen.getByText('Pick the selected one again for none. Page and element captures have their own default.')).toBeTruthy();
    expect(screen.getByText('Page and element captures start with this stance. Pick the selected one again for none.')).toBeTruthy();
  });

  it('shows the saved defaults', async () => {
    mockValues.set('defaultHighlightStance', null);
    mockValues.set('defaultStance', 'lean-agree');
    await onPage('Defaults');
    expect(checked(HIGHLIGHT)).toEqual([]);
    expect(checked(OTHER)).toEqual([stanceName('Lean agree')]);
  });

  it('saves a picked default and an unset one', async () => {
    await onPage('Defaults');
    fireEvent.click(within(group(OTHER)).getByRole('radio', { name: stanceName('Disagree') }));
    // Picking the checked swatch again clears it.
    fireEvent.click(within(group(HIGHLIGHT)).getByRole('radio', { name: stanceName('Neutral') }));
    await click('Save');
    expect(mockValues.get('defaultStance')).toBe('disagree');
    expect(mockValues.get('defaultHighlightStance')).toBeNull();
    expect(saveStatus()).toBe('Saved.');
  });

  it('draws both pickers as the panel does: 36px tiles 8px apart on the surface, 18px icons, picked over white; no keys line', async () => {
    await onPage('Defaults');
    for (const name of [HIGHLIGHT, OTHER]) {
      const g = group(name);
      expect(g.getAttribute('data-spacing')).toBe('2');
      expect(g.closest('[data-slot=rating-host]')!.className.split(/\s+/)).toContain('[--exo-rating-size:36px]');
      for (const r of within(g).getAllByRole('radio')) {
        expect(r.className.split(/\s+/)).toEqual(
          expect.arrayContaining([
            'bg-card',
            '[&_svg]:size-[18px]',
            'data-[state=on]:bg-[color-mix(in_oklch,var(--exo-rating-stroke)_var(--stance-tint),var(--secondary))]',
          ]),
        );
      }
      expect(g.getAttribute('aria-describedby')).toBeNull();
    }
    expect(screen.queryByText('keys 1 to 5')).toBeNull();
  });

  it('picks with keys 1–5 inside a picker', async () => {
    await onPage('Defaults');
    fireEvent.keyDown(within(group(HIGHLIGHT)).getByRole('radio', { name: stanceName('Agree') }), { key: '1' });
    expect(checked(HIGHLIGHT)).toEqual([stanceName('Agree')]);
  });
});

describe('Stance style', () => {
  const KEY = 'exo.rating.appearance.stance';
  const STYLES = ['1 of 5, Thumbs and faces', '2 of 5, Faces', '3 of 5, Swatch', '4 of 5, Emoji', '5 of 5, Icon and label'];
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

  it('offers the five styles on Defaults, each with a preview of the five stances; thumbs and faces while none is saved', async () => {
    await onPage('Defaults');
    expect(within(styles()).getAllByRole('radio').map((r) => r.getAttribute('aria-label'))).toEqual(STYLES);
    expect(chosen()).toEqual(['1 of 5, Thumbs and faces']);
    const previews = Array.from(styles().querySelectorAll('[data-slot=rating-preview]'));
    expect(previews.map((p) => p.getAttribute('data-appearance'))).toEqual(['thumbs', 'face', 'swatch', 'emoji', 'icon-label']);
    for (const p of previews) expect(p.querySelectorAll('[data-slot=rating-item]')).toHaveLength(5);
  });

  it("each preview's icons are drawn at 16px: the tile sizes no icon of its own", async () => {
    await onPage('Defaults');
    for (const tile of within(styles()).getAllByRole('radio')) {
      expect(tile.className.split(/\s+/)).toContain('[&_[data-slot=rating-preview]_svg]:size-4');
    }
  });

  // The design sets each emoji in a 1em (16px) text box centred in its cell;
  // the glyph is wider than its box and runs past its end, so it sits 2px
  // right of the cell's centre. A box as wide as the glyph would centre it.
  it("the Emoji preview's glyph box is 1em wide, its glyph running past the end as drawn", async () => {
    await onPage('Defaults');
    const tile = within(styles()).getByRole('radio', { name: '4 of 5, Emoji' });
    expect(tile.className.split(/\s+/)).toEqual(
      expect.arrayContaining([
        '[&_[data-slot=rating-preview][data-appearance=emoji]_[data-part=icon]]:w-[1em]',
        '[&_[data-slot=rating-preview][data-appearance=emoji]_[data-part=icon]]:whitespace-nowrap',
      ]),
    );
  });

  it('shows the saved style and draws the stance defaults in it', async () => {
    mockValues.set(KEY, 'swatch');
    await onPage('Defaults');
    expect(chosen()).toEqual(['3 of 5, Swatch']);
    expect(drawnAs('Default stance for highlights')).toBe('swatch');
  });

  it('a saved style it does not offer shows thumbs and faces', async () => {
    mockValues.set(KEY, 'sparkles');
    await onPage('Defaults');
    expect(chosen()).toEqual(['1 of 5, Thumbs and faces']);
    expect(drawnAs('Default stance for page and element captures')).toBe('thumbs');
  });

  it('a picked style redraws the stance defaults at once and is written on Save; Cancel puts it back', async () => {
    await onPage('Defaults');
    await pick('4 of 5, Emoji');
    expect(chosen()).toEqual(['4 of 5, Emoji']);
    expect(drawnAs('Default stance for highlights')).toBe('emoji');
    expect(mockValues.has(KEY)).toBe(false);
    await click('Cancel');
    expect(chosen()).toEqual(['1 of 5, Thumbs and faces']);
    expect(drawnAs('Default stance for highlights')).toBe('thumbs');

    await pick('4 of 5, Emoji');
    await click('Save');
    expect(mockValues.get(KEY)).toBe('emoji');
    expect(mockUpdates.at(-1)).toMatchObject({ stanceStyle: 'emoji' });
  });

  it('a style saved in settings inside the side panel redraws the panel picker live', async () => {
    mockShared = mockService();
    const settings = mockShared;
    const watch = (f: () => void) => {
      mockWatchers.add(f);
      return () => void mockWatchers.delete(f);
    };
    render(
      <LiveStanceStyle settings={settings} watch={watch}>
        <Settings onClose={() => {}} />
        <StancePicker value={null} onChange={() => {}} size="compact" label="Panel stance" />
      </LiveStanceStyle>,
    );
    await open('Defaults');
    await pick('4 of 5, Emoji');
    expect(drawnAs('Default stance for highlights')).toBe('emoji');
    expect(drawnAs('Panel stance')).toBe('thumbs');
    await click('Save');
    await waitFor(() => expect(drawnAs('Panel stance')).toBe('emoji'));
  });
});

describe('Open ctxt in page', () => {
  const OPEN_IN = 'Open ctxt in';
  const group = () => screen.getByRole('radiogroup', { name: OPEN_IN });
  const checked = () =>
    within(group())
      .getAllByRole('radio')
      .filter((r) => r.getAttribute('aria-checked') === 'true')
      .map((r) => r.textContent);

  it('offers Side panel and Window as tiles; side panel by default; no Auto', async () => {
    await onPage('Open ctxt in');
    expect(within(group()).getAllByRole('radio').map((r) => r.textContent)).toEqual(['Side panel', 'Window']);
    expect(checked()).toEqual(['Side panel']);
    expect(screen.queryByText(/Brave/)).toBeNull();
  });

  it('Firefox: Sidebar and Window', async () => {
    mockBrowser = 'firefox';
    await onPage('Open ctxt in');
    expect(within(group()).getAllByRole('radio').map((r) => r.textContent)).toEqual(['Sidebar', 'Window']);
  });

  it('a stored automatic choice from an older build reads as side panel', async () => {
    mockValues.set('openIn', 'auto');
    await onPage('Open ctxt in');
    expect(checked()).toEqual(['Side panel']);
    expect(screen.queryByRole('button', { name: `Enter a new value: ${OPEN_IN}` })).toBeNull();
  });

  it('shows the saved choice', async () => {
    mockValues.set('openIn', 'window');
    await onPage('Open ctxt in');
    expect(checked()).toEqual(['Window']);
  });

  it('saves a picked choice; arrow keys move between tiles', async () => {
    await onPage('Open ctxt in');
    fireEvent.click(within(group()).getByRole('radio', { name: 'Window' }));
    expect(checked()).toEqual(['Window']);
    await click('Save');
    expect(mockValues.get('openIn')).toBe('window');
    expect(saveStatus()).toBe('Saved.');
  });

  it('as drawn: the tiles 16px under their label; each picture with radius 5', async () => {
    await onPage('Open ctxt in');
    expect(group().parentElement!.className.split(/\s+/)).toContain('gap-4');
    const radii = Array.from(group().querySelectorAll('svg rect')).map((r) => r.getAttribute('rx'));
    // The panel picture's square inner strip edge has no radius.
    expect(radii).toEqual(['5', '5', null, '5', '5']);
  });

  it('no help line under the choice (as drawn): the tiles carry no description', async () => {
    await onPage('Open ctxt in');
    expect(screen.queryByText(/Where the toolbar button/)).toBeNull();
    expect(document.getElementById('openIn-help')).toBeNull();
    expect(group().hasAttribute('aria-describedby')).toBe(false);
  });

  it('an unreadable choice is shown empty and can be entered again', async () => {
    mockBroken.set('openIn', 'unreadable');
    await onPage('Open ctxt in');
    expect(checked()).toEqual([]);
    expect(saveOff()).toBe(true);
    await click(`Enter a new value: ${OPEN_IN}`);
    // Focus goes to the tiles it enabled; Save with none chosen says so there.
    expect(document.activeElement).toBe(within(group()).getByRole('radio', { name: 'Side panel' }));
    await click('Save');
    expect(saveAlert()).toBe('Fix 1 field to save');
    expect(document.getElementById('openIn-error')?.textContent).toBe('Choose where to open ctxt.');
    expect(mockUpdates).toEqual([]);
    fireEvent.click(within(group()).getByRole('radio', { name: 'Window' }));
    expect(saveAlert()).toBe('');
    await click('Save');
    expect(mockValues.get('openIn')).toBe('window');
  });
});

describe('Privacy page', () => {
  const covers = () => screen.queryByRole('button', { name: 'What it covers' });
  const scopeText = () => screen.queryByText(/^Secrets are text shaped like API keys/);

  it('scope: behind "What it covers", collapsed by default; opens and closes', async () => {
    await onPage('Privacy');
    const toggle = covers()!;
    expect(toggle.tagName).toBe('BUTTON');
    expect(toggle.getAttribute('type')).toBe('button');
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    expect(toggle.getAttribute('aria-controls')).toBeNull();
    expect(scopeText()).toBeNull();
    // Flush with the field's left edge: no side padding, icon or not.
    const classes = toggle.className.split(/\s+/);
    expect(classes).toContain('has-[>svg]:px-0');
    expect(classes).not.toContain('has-[>svg]:px-2.5');
    // The design's chevron: 14px, stroke 2.2, down when closed.
    const chevron = () => toggle.querySelector('svg')!;
    expect(chevron().getAttribute('class')).toMatch(/lucide-chevron-down.*size-3\.5/);
    expect(chevron().getAttribute('stroke-width')).toBe('2.2');
    fireEvent.click(toggle);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    expect(chevron().getAttribute('class')).toMatch(/lucide-chevron-up/);
    const scope = document.getElementById(toggle.getAttribute('aria-controls')!)!;
    expect(scope).toBe(scopeText());
    expect(scope.textContent).toBe(
      'Secrets are text shaped like API keys and tokens, passwords, card numbers and US social security numbers. Covers the title, note, hints, mentions and captured text this extension sends; Strict also clears personal data from the selectors of picked elements. Page addresses are sent as they are, and pages the server fetches itself are not covered.',
    );
    fireEvent.click(toggle);
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    expect(scopeText()).toBeNull();
  });

  it('"What it covers" is hidden while Off is chosen: nothing is covered', async () => {
    await onPage('Privacy');
    fireEvent.click(covers()!);
    fireEvent.click(within(presets()).getByRole('radio', { name: 'Off' }));
    expect(covers()).toBeNull();
    expect(scopeText()).toBeNull();
    fireEvent.click(within(presets()).getByRole('radio', { name: 'Minimal' }));
    expect(covers()).not.toBeNull();
  });

  it('"What it covers" is not drawn when Off is the saved preset', async () => {
    mockValues.set('redactPreset', 'off');
    await onPage('Privacy');
    expect(preset()).toEqual(['Off']);
    expect(covers()).toBeNull();
  });

  const presets = () => screen.getByRole('radiogroup', { name: REDACT_LABEL });
  const preset = () =>
    within(presets())
      .getAllByRole('radio')
      .filter((r) => r.getAttribute('aria-checked') === 'true')
      .map((r) => r.textContent);
  const lookups = () => screen.getByRole('switch', { name: 'Look up the page you are on' });
  const review = () => screen.getByRole('switch', { name: 'Review queued captures after a server change' });
  const add = (label: string, value: string) => {
    const input = field(label);
    fireEvent.change(input, { target: { value } });
    fireEvent.keyDown(input, { key: 'Enter' });
  };
  const chips = (label: string) =>
    within(screen.queryByRole('list', { name: label }) ?? document.createElement('ul'))
      .queryAllByRole('listitem')
      .map((li) => li.textContent);

  it('offers Default, Strict, Minimal and Off; says what the chosen one removes', async () => {
    await onPage('Privacy');
    expect(within(presets()).getAllByRole('radio').map((r) => r.textContent)).toEqual(['Default', 'Strict', 'Minimal', 'Off']);
    expect(preset()).toEqual(['Default']);
    const help = () => document.getElementById(presets().getAttribute('aria-describedby')!)!.textContent ?? '';
    // One line each; the scope is behind "What it covers".
    expect(help()).toBe('Default removes secrets only (best effort).');
    fireEvent.click(within(presets()).getByRole('radio', { name: 'Strict' }));
    expect(help()).toBe('Strict also removes emails, phone numbers and IP addresses (best effort).');
    fireEvent.click(within(presets()).getByRole('radio', { name: 'Minimal' }));
    expect(help()).toBe('Minimal removes keys and tokens only (best effort).');
    fireEvent.click(within(presets()).getByRole('radio', { name: 'Off' }));
    expect(help()).toBe('Off sends text as it is, the exact text below included.');
  });

  it.each(['strict', 'minimal', 'off', 'default'] as const)('shows and saves the %s preset', async (p) => {
    mockValues.set('redactPreset', p === 'default' ? 'off' : 'default');
    await onPage('Privacy');
    const label = { default: 'Default', strict: 'Strict', minimal: 'Minimal', off: 'Off' }[p];
    fireEvent.click(within(presets()).getByRole('radio', { name: label }));
    await click('Save');
    expect(mockValues.get('redactPreset')).toBe(p);
    expect(preset()).toEqual([label]);
  });

  it('keeps the exact-text list under the presets: saved entries shown one per line, saved as typed', async () => {
    mockValues.set('redactCustom', ['Project Nightjar', 'ACME-7']);
    await onPage('Privacy');
    expect(field('Also redact this exact text').value).toBe('Project Nightjar\nACME-7');
    const hint = screen.getByText(/letter for letter/).textContent ?? '';
    expect(hint).toMatch(/exact text/i);
    expect(hint).toMatch(/every preset but Off/);
    expect(hint).not.toMatch(/regex|regular expression|pattern/i);
    fireEvent.change(field('Also redact this exact text'), { target: { value: 'ACME-[0-9]\n\nproject x' } });
    await click('Save');
    expect(mockValues.get('redactCustom')).toEqual(['ACME-[0-9]', 'project x']);
  });

  it('domain lists as chips: Enter adds, normalised on save; × removes; Backspace takes the last back', async () => {
    mockValues.set('domainDeny', ['ads.example.com', '*.tracker.test']);
    await onPage('Privacy');
    expect(chips('Never capture on these domains')).toEqual(['ads.example.com', '*.tracker.test']);
    expect(field('Only capture on these domains').getAttribute('placeholder')).toBe('add a domain');

    add('Only capture on these domains', '*.Example.com');
    add('Only capture on these domains', 'docs.test');
    add('Only capture on these domains', 'docs.test');
    expect(chips('Only capture on these domains')).toEqual(['*.Example.com', 'docs.test']);

    fireEvent.click(screen.getByRole('button', { name: 'Remove ads.example.com' }));
    const deny = field('Never capture on these domains');
    fireEvent.keyDown(deny, { key: 'Backspace' });
    expect((deny as HTMLInputElement).value).toBe('*.tracker.test');
    expect(chips('Never capture on these domains')).toEqual([]);
    fireEvent.keyDown(deny, { key: 'Enter' });

    await click('Save');
    expect(mockValues.get('domainAllow')).toEqual(['*.example.com', 'docs.test']);
    expect(mockValues.get('domainDeny')).toEqual(['*.tracker.test']);
  });

  it('domain lists: one help line each, the rules the matcher keeps', async () => {
    await onPage('Privacy');
    const help = (label: string) => document.getElementById(`${label}-help`)!.textContent;
    expect(help('domainAllow')).toBe('Empty allows all. *.example.com means subdomains only.');
    expect(help('domainDeny')).toBe('This list wins. *.example.com also blocks example.com.');
  });

  it('a domain typed but not added is added when the field is left', async () => {
    await onPage('Privacy');
    const allow = field('Only capture on these domains');
    fireEvent.change(allow, { target: { value: 'late.test' } });
    fireEvent.blur(allow);
    await click('Save');
    expect(mockValues.get('domainAllow')).toEqual(['late.test']);
  });

  it('rejects an invalid domain entry and saves nothing', async () => {
    await onPage('Privacy');
    add('Never capture on these domains', 'https://ads.example.com');
    await click('Save');
    expect(mockValues.get('domainDeny')).toEqual([]);
    expect(mockUpdates).toEqual([]);
    expect(document.getElementById('domainDeny-error')?.textContent).toMatch(/https:\/\/ads\.example\.com/);
  });

  it('review of queued captures: on by default, says what each state does, saves off', async () => {
    await onPage('Privacy');
    expect(review().getAttribute('aria-checked')).toBe('true');
    expect(screen.getByText('On: queued captures wait in Recent until you confirm them.')).toBeTruthy();
    fireEvent.click(review());
    expect(
      screen.getByText('Off: queued captures are sent to the new server automatically; captures held before you turn this off still wait in Recent.'),
    ).toBeTruthy();
    await click('Save');
    expect(mockValues.get('reviewQueued')).toMatchObject({ on: false });
    expect(review().getAttribute('aria-checked')).toBe('false');
  });

  it('lookups are off, with the reason, while the saved server is not local', async () => {
    await onPage('Privacy');
    expect(lookups().hasAttribute('disabled')).toBe(true);
    expect(lookups().getAttribute('aria-checked')).toBe('false');
    expect(screen.getByText(/only with a server on this computer/)).toBeTruthy();
  });

  it('saves lookups for a local server, asking for the tabs grant when turned on, and only then', async () => {
    seed('http://localhost:8080', '');
    await onPage('Privacy');
    expect(screen.getByText('Off by default. When on, each page address is sent to your server.')).toBeTruthy();
    await act(async () => {
      fireEvent.click(lookups());
    });
    expect(mockEnsureTabs).toHaveBeenCalledTimes(1);
    expect(lookups().getAttribute('aria-checked')).toBe('true');
    await click('Save');
    expect(mockValues.get('lookupsEnabled')).toBe(true);
    expect(mockRevokeTabs).not.toHaveBeenCalled();
  });

  it('gives the tabs grant back when saved with lookups off; Cancel keeps lookups and the grant', async () => {
    seed('http://localhost:8080', '');
    mockValues.set('lookupsEnabled', true);
    await onPage('Privacy');
    await act(async () => {
      fireEvent.click(lookups());
    });
    expect(mockEnsureTabs).not.toHaveBeenCalled();
    await click('Cancel');
    expect(lookups().getAttribute('aria-checked')).toBe('true');
    expect(mockRevokeTabs).not.toHaveBeenCalled();

    await act(async () => {
      fireEvent.click(lookups());
    });
    await click('Save');
    expect(mockValues.get('lookupsEnabled')).toBe(false);
    expect(mockRevokeTabs).toHaveBeenCalledTimes(1);
  });

  it('Cancel after turning lookups on gives the new grant back', async () => {
    seed('http://localhost:8080', '');
    await onPage('Privacy');
    await act(async () => {
      fireEvent.click(lookups());
    });
    await click('Cancel');
    expect(mockRevokeTabs).toHaveBeenCalledTimes(1);
    expect(lookups().getAttribute('aria-checked')).toBe('false');
  });

  it('Back after turning lookups on, unsaved, gives the new grant back', async () => {
    seed('http://localhost:8080', '');
    await onPage('Privacy');
    await act(async () => {
      fireEvent.click(lookups());
    });
    expect(mockEnsureTabs).toHaveBeenCalledTimes(1);
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    });
    expect(mockRevokeTabs).toHaveBeenCalledTimes(1);
    expect(mockValues.get('lookupsEnabled')).toBe(false);
  });

  it('closing settings after turning lookups on, unsaved, gives the new grant back', async () => {
    seed('http://localhost:8080', '');
    const { unmount } = await onPage('Privacy');
    await act(async () => {
      fireEvent.click(lookups());
    });
    unmount();
    expect(mockRevokeTabs).toHaveBeenCalledTimes(1);
  });

  it('lookups saved on keep the grant when the page is left', async () => {
    seed('http://localhost:8080', '');
    await onPage('Privacy');
    await act(async () => {
      fireEvent.click(lookups());
    });
    await click('Save');
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    });
    expect(mockRevokeTabs).not.toHaveBeenCalled();
  });

  it('saving other fields keeps the lookups choice kept for later while the server is not local', async () => {
    mockValues.set('lookupsEnabled', true);
    await onPage('Privacy');
    expect(lookups().getAttribute('aria-checked')).toBe('false');
    fireEvent.click(review());
    await click('Save');
    expect(mockValues.get('reviewQueued')).toMatchObject({ on: false });
    expect(mockValues.get('lookupsEnabled')).toBe(true);
    expect(mockUpdates.at(-1)).not.toHaveProperty('lookupsEnabled');
  });

  it('saving other fields on a local server leaves lookups and the grant alone', async () => {
    seed('http://localhost:8080', '');
    mockValues.set('lookupsEnabled', true);
    await onPage('Privacy');
    fireEvent.click(review());
    await click('Save');
    expect(mockValues.get('lookupsEnabled')).toBe(true);
    expect(mockUpdates.at(-1)).not.toHaveProperty('lookupsEnabled');
    expect(mockRevokeTabs).not.toHaveBeenCalled();
  });

  it('keeps lookups off, with a message, when the tabs grant is denied', async () => {
    seed('http://localhost:8080', '');
    mockEnsureTabs.mockResolvedValue(false);
    await onPage('Privacy');
    await act(async () => {
      fireEvent.click(lookups());
    });
    expect(lookups().getAttribute('aria-checked')).toBe('false');
    expect(screen.getByText('Lookups stay off: the browser did not allow reading the address of your tabs.')).toBeTruthy();
    expect(saveOff()).toBe(true);
  });

  it('says why lookups are off when the server records searches', async () => {
    seed('http://localhost:8080', '');
    mockValues.set('lookupsEnabled', true);
    mockLookupStatus = 'history-recorded';
    await onPage('Privacy');
    expect(
      await screen.findByText('Lookups are off for this server: it does not confirm that it skips search history for them. Update the server.'),
    ).toBeTruthy();
  });
});

describe('a setting the worker could not read', () => {
  const last = () => mockUpdates.at(-1)!;
  const enter = (label: string) => click(`Enter a new value: ${label}`);
  const presets = () => screen.getByRole('radiogroup', { name: REDACT_LABEL });

  it('6a: an unreadable deny list stays out of a save of another field; meta is not written', async () => {
    mockBroken.set('domainDeny', 'unreadable');
    mockMeta.clear();
    await onPage('Privacy');
    fireEvent.click(within(presets()).getByRole('radio', { name: 'Off' }));
    await click('Save');
    expect(last()).not.toHaveProperty('domainDeny');
    expect(last()).toMatchObject({ redactPreset: 'off' });
    expect(mockMeta.has('meta')).toBe(false);
  });

  it('6b: with the server unreadable, a save asks no access and sends no server', async () => {
    mockBroken.set('serverUrl', 'unreadable');
    mockMeta.clear();
    await onPage('Servers');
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
    await onPage('Privacy');
    const allow = field('Only capture on these domains');
    expect(allow.value).toBe('');
    expect(allow.disabled).toBe(true);
    expect(screen.getByText('Domain lists unreadable: captures and lookups are off. Save the domain lists again in options.')).toBeTruthy();
    expect(saveOff()).toBe(true);
    await enter('Only capture on these domains');
    expect(field('Only capture on these domains').disabled).toBe(false);
    expect(document.activeElement).toBe(field('Only capture on these domains'));
    await click('Save');
    expect(last()).toMatchObject({ domainAllow: [] });
    expect(mockValues.get('domainAllow')).toEqual([]);
  });

  it('6c: an unreadable preset is shown as Default, left out of a save, and can be entered again', async () => {
    mockBroken.set('redactPreset', 'unreadable');
    await onPage('Privacy');
    expect(within(presets()).getAllByRole('radio').every((r) => r.hasAttribute('disabled'))).toBe(true);
    expect(
      screen.getByText('Redaction settings unreadable: Default redaction is on. Save redaction in options to restore your choice and list.'),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole('switch', { name: 'Review queued captures after a server change' }));
    await click('Save');
    expect(last()).not.toHaveProperty('redactPreset');
    await enter(REDACT_LABEL);
    fireEvent.click(within(presets()).getByRole('radio', { name: 'Strict' }));
    await click('Save');
    expect(mockValues.get('redactPreset')).toBe('strict');
  });

  it('6d: the build default is never shown or sent for a failed server unless "Use default server" is clicked', async () => {
    mockBroken.set('serverUrl', 'invalid');
    const { container } = await onPage('Servers');
    await waitFor(() => expect(field('Instance name').value).toBe('default'));
    expect(field('Server URL').value).toBe('');
    expect(container.querySelector('input[value="https://ctxt.example.test"]')).toBeNull();
    expect(screen.getByText('Server setting unreadable, re-save in options.')).toBeTruthy();
    fireEvent.change(field('Instance name'), { target: { value: 'work' } });
    await click('Save');
    expect(JSON.stringify(mockUpdates)).not.toContain('https://ctxt.example.test');
    await click('Use default server');
    expect(field('Server URL').value).toBe('https://ctxt.example.test');
    await click('Save');
    expect(last()).toMatchObject({ serverUrl: 'https://ctxt.example.test' });
  });

  it('6e: a failed instance name is not replaced by the badge or the default', async () => {
    mockBroken.set('instanceName', 'invalid');
    await onPage('Servers');
    await hydrated();
    expect(field('Instance name').value).toBe('');
    fireEvent.change(field('API token'), { target: { value: 'new-token' } });
    await click('Save');
    expect(last()).not.toHaveProperty('instanceName');
  });

  it('a failed server field entered again is a change, even left empty', async () => {
    mockBroken.set('instanceName', 'invalid');
    await onPage('Servers');
    await hydrated();
    expect(saveOff()).toBe(true);
    await click('Enter a new value: Instance name');
    expect(saveStatus()).toBe('Unsaved changes');
    expect(saveOff()).toBe(false);
  });

  it('6f: every failed field entered again writes meta', async () => {
    mockBroken.set('domainDeny', 'unreadable');
    mockBroken.set('domainAllow', 'unreadable');
    mockMeta.clear();
    await onPage('Privacy');
    await enter('Never capture on these domains');
    await enter('Only capture on these domains');
    await click('Save');
    expect(mockMeta.has('meta')).toBe(true);
  });

  it('7: the token waits for the server address', async () => {
    mockBroken.set('serverUrl', 'unreadable');
    await onPage('Servers');
    await waitFor(() => expect(field('Instance name').value).toBe('default'));
    expect(field('API token').disabled).toBe(true);
    expect(screen.getByText('Save the server address first.')).toBeTruthy();
  });
});

describe('settings pages, design values', () => {
  const c = (el: Element) => (el.getAttribute('class') ?? '').split(/\s+/);

  it('header: Back 30 tall, 18px line, padded 6 then 10, no pull to the edge; the title on an 18px line', async () => {
    await onPage('Privacy');
    const back = screen.getByRole('button', { name: /Back/ });
    expect(c(back)).toEqual(expect.arrayContaining(['h-[30px]', 'gap-1', 'pl-1.5', 'pr-2.5', 'text-body/[18px]']));
    expect(c(back)).not.toContain('-ml-1.5');
    expect(c(screen.getByRole('heading', { level: 1, name: 'Privacy' }))).toContain('text-heading');
  });

  it('save bar: status 13/16; Save 38 tall', async () => {
    await onPage('Privacy');
    expect(c(document.getElementById('save-status')!.parentElement!)).toContain('text-small/4');
    expect(c(saveButton())).toContain('h-[38px]');
  });

  it('Privacy: fields 16px apart; the picked preset is the white fill only: no shadow, no edge', async () => {
    await onPage('Privacy');
    expect(c(screen.getByRole('switch', { name: 'Look up the page you are on' }).closest('form')!.firstElementChild!)).toContain('gap-4');
    for (const r of within(screen.getByRole('radiogroup', { name: REDACT_LABEL })).getAllByRole('radio')) {
      expect(c(r)).toContain('data-[state=checked]:bg-secondary');
      expect(c(r).filter((x) => x.startsWith('data-[state=checked]:') && /(shadow|ring|border|outline)/.test(x))).toEqual([]);
    }
  });

  it('Defaults: help lines 12/16 as drawn there (Privacy keeps 12/17)', async () => {
    await onPage('Defaults');
    for (const text of [/^Pick the selected one again for none/, /^Page and element captures start with/, /^How every stance picker draws/]) {
      const help = await screen.findByText(text);
      expect(c(help)).toEqual(expect.arrayContaining(['text-label', 'leading-4']));
      expect(c(help)).not.toContain('leading-[17px]');
    }
  });

  it('Privacy: help lines stay 12/17, as drawn there', async () => {
    await onPage('Privacy');
    expect(c(screen.getByText(/^Default removes secrets only/))).toContain('leading-[17px]');
  });

  it('Open ctxt in: group label 13/16 bold, tiles 8px apart, the picked tile edged in the ring colour; the panel drawing has its strip', async () => {
    await onPage('Open ctxt in');
    const group = screen.getByRole('radiogroup');
    expect(c(document.getElementById(group.getAttribute('aria-labelledby')!)!)).toEqual(expect.arrayContaining(['text-small/4', 'font-bold']));
    expect(c(group)).toContain('gap-2');
    const tiles = within(group).getAllByRole('radio');
    for (const t of tiles) expect(c(t)).toContain('data-[state=checked]:border-ring');
    const panel = tiles[0].querySelector('svg')!;
    expect(panel.querySelector('rect[x="38"][width="8"]')).not.toBeNull();
  });
});
