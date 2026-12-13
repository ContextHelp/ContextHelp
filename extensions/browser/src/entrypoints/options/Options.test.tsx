import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import type { BoundToken } from '../../server-change';
import { SettingsService, type Store } from '../../worker/settings';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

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

let mockToken: BoundToken = { origin: '', token: '' };

const mockService = new SettingsService({
  instanceName: memory('instanceName'),
  serverUrl: memory('serverUrl'),
  defaultProfile: memory('defaultProfile'),
  token: { ready: Promise.resolve(), get: () => mockToken, set: async (v) => void (mockToken = v) },
});

/** The saved token, if it would be sent to the saved server. */
const savedToken = () => (mockToken.origin === new URL(mockStore.get('serverUrl') ?? '').origin ? mockToken.token : '');

jest.mock('../../services/settings', () => ({
  settingsService: { get: () => mockService },
}));

jest.mock('../../settings', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
}));

jest.mock('../../access', () => ({
  AccessState: () => null,
  ensureAccess: (pattern: string) => mockEnsureAccess(pattern),
}));

import { Options } from './Options';

const field = (label: string) => screen.getByLabelText(label) as HTMLInputElement;

function seed(url: string, token: string) {
  mockStore.clear();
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

async function hydrated() {
  await waitFor(() => expect(field('Server URL').value).toBe('https://ctxt.example.test'));
}

beforeEach(() => {
  mockEnsureAccess.mockReset().mockResolvedValue(true);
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
    expect(screen.getByRole('status').textContent).toMatch(/user name or password/);
  });
});
