import { render, screen } from '@testing-library/react';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// The panel reads its settings through Exo storage and the page through
// the tabs API; both are faked so the form renders without a browser.
jest.mock('@exo/adapter-react/storage', () => ({
  usePersisted: () => [undefined, () => undefined],
}));

jest.mock('../../page', () => ({
  activePage: () => new Promise(() => undefined),
}));

jest.mock('../../services/api', () => ({
  apiService: { get: () => ({}) },
}));

jest.mock('../../settings', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
  serverUrl: {},
  defaultProfile: {},
}));

import { App } from './App';

describe('sidepanel note field', () => {
  it('says notes are private and describes the textarea with it', () => {
    render(<App />);
    const note = screen.getByLabelText('Note (optional)');
    const hint = screen.getByText('notes are private to you');
    expect(hint.tagName).toBe('SMALL');
    expect(hint.id).not.toBe('');
    expect(note.getAttribute('aria-describedby')).toBe(hint.id);
  });
});
