import { render, screen } from '@testing-library/react';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const OWNER_HINT = 'notes are private to you';
const RESTRICTED_HINT = "the server owner can read your notes; people they share with cannot. you won't see it again";

// The panel reads its settings through Exo storage, the page through the
// tabs API and the caller through the worker's api service; all are faked
// so the form renders without a browser.
const mockIsOwner = jest.fn<Promise<boolean>, []>();
let mockUrl: string | undefined = 'https://ctxt.example.test';

jest.mock('@exo/adapter-react/storage', () => ({
  usePersisted: () => [mockUrl, () => undefined],
}));

jest.mock('../../page', () => ({
  activePage: () => new Promise(() => undefined),
}));

jest.mock('../../services/api', () => ({
  apiService: { get: () => ({ isOwner: () => mockIsOwner() }) },
}));

jest.mock('../../settings', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
  serverUrl: {},
  defaultProfile: {},
}));

import { App } from './App';

beforeEach(() => {
  mockUrl = 'https://ctxt.example.test';
  mockIsOwner.mockReset();
});

describe('sidepanel note field', () => {
  it('describes the textarea with the note hint', async () => {
    mockIsOwner.mockResolvedValue(true);
    render(<App />);
    const note = screen.getByLabelText('Note (optional)');
    const hint = await screen.findByText(OWNER_HINT);
    expect(hint.tagName).toBe('SMALL');
    expect(hint.id).not.toBe('');
    expect(note.getAttribute('aria-describedby')).toBe(hint.id);
  });

  it('says notes are private when the credential is the owner', async () => {
    mockIsOwner.mockResolvedValue(true);
    render(<App />);
    expect(await screen.findByText(OWNER_HINT)).toBeTruthy();
    expect(screen.queryByText(RESTRICTED_HINT)).toBeNull();
  });

  it('says the owner reads the notes of a restricted principal', async () => {
    mockIsOwner.mockResolvedValue(false);
    render(<App />);
    await screen.findByText(RESTRICTED_HINT);
    await Promise.resolve();
    expect(screen.queryByText(OWNER_HINT)).toBeNull();
    expect(screen.getByLabelText('Note (optional)').getAttribute('aria-describedby')).toBe(
      screen.getByText(RESTRICTED_HINT).id,
    );
  });

  it('says the restricted wording when the caller cannot be read', async () => {
    mockIsOwner.mockRejectedValue(new Error('403'));
    render(<App />);
    await screen.findByText(RESTRICTED_HINT);
    await Promise.resolve();
    expect(screen.queryByText(OWNER_HINT)).toBeNull();
  });

  it('says the restricted wording while the caller is unknown', () => {
    mockIsOwner.mockReturnValue(new Promise(() => undefined));
    render(<App />);
    expect(screen.getByText(RESTRICTED_HINT)).toBeTruthy();
  });

  it('says the restricted wording with no server saved', () => {
    mockUrl = undefined;
    render(<App />);
    expect(screen.getByText(RESTRICTED_HINT)).toBeTruthy();
    expect(mockIsOwner).not.toHaveBeenCalled();
  });
});
