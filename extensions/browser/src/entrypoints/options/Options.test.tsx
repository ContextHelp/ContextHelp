import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// Storage, build info and host access are faked: the form logic is under test.
const mockStore = new Map<string, string>();
const mockEnsureAccess = jest.fn<Promise<boolean>, [string]>();

jest.mock('@exo/adapter-react/storage', () => {
  const React = jest.requireActual<typeof import('react')>('react');
  return {
    usePersisted: (p: { key: string }) => {
      const [v, setV] = React.useState(mockStore.get(p.key));
      return [
        v,
        async (next: string) => {
          mockStore.set(p.key, next);
          setV(next);
        },
      ];
    },
  };
});

jest.mock('../../settings', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
  instanceName: { key: 'instanceName' },
  serverUrl: { key: 'serverUrl' },
  apiToken: { key: 'apiToken' },
  defaultProfile: { key: 'defaultProfile' },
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
  mockStore.set('apiToken', token);
  mockStore.set('defaultProfile', '');
}

async function save() {
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  });
}

beforeEach(() => {
  mockEnsureAccess.mockReset().mockResolvedValue(true);
  seed('https://ctxt.example.test', 'old-token');
});

describe('Options', () => {
  it('clears the saved token when the server origin changes', async () => {
    render(<Options />);
    await waitFor(() => expect(field('API token').value).toBe('old-token'));

    fireEvent.change(field('Server URL'), { target: { value: 'https://other.example.test' } });
    await save();

    expect(mockStore.get('serverUrl')).toBe('https://other.example.test');
    expect(mockStore.get('apiToken')).toBe('');
    expect(field('API token').value).toBe('');
    expect(screen.getByRole('status').textContent).toMatch(/enter the API token for the new server/);
  });

  it('keeps the token when only the path changes', async () => {
    render(<Options />);
    await waitFor(() => expect(field('API token').value).toBe('old-token'));

    fireEvent.change(field('Server URL'), { target: { value: 'https://ctxt.example.test/prefix' } });
    await save();

    expect(mockStore.get('apiToken')).toBe('old-token');
    expect(screen.getByRole('status').textContent).toBe('Saved.');
  });

  it('saves a token entered together with a new server', async () => {
    render(<Options />);
    await waitFor(() => expect(field('API token').value).toBe('old-token'));

    fireEvent.change(field('Server URL'), { target: { value: 'https://other.example.test' } });
    fireEvent.change(field('API token'), { target: { value: 'new-token' } });
    await save();

    expect(mockStore.get('apiToken')).toBe('new-token');
  });

  it('rejects a server URL with a user name or password and saves nothing', async () => {
    render(<Options />);
    await waitFor(() => expect(field('API token').value).toBe('old-token'));

    fireEvent.change(field('Server URL'), { target: { value: 'https://user:pw@other.example.test' } });
    await save();

    expect(mockEnsureAccess).not.toHaveBeenCalled();
    expect(mockStore.get('serverUrl')).toBe('https://ctxt.example.test');
    expect(mockStore.get('apiToken')).toBe('old-token');
    expect(screen.getByRole('status').textContent).toMatch(/user name or password/);
  });
});
