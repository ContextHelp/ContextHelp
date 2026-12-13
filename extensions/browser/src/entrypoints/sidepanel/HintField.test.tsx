import { useState } from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import type { Suggester } from './useSuggestions';
import { HintField } from './HintField';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const entities = jest.fn();
const tags = jest.fn();
const client = { entities, tags } as unknown as Suggester;

function Harness({ force = false }: { force?: boolean }) {
  const [v, setV] = useState('');
  return (
    <>
      <HintField value={v} onChange={setV} client={client} forceValidate={force} />
      <button>other</button>
    </>
  );
}

const input = () => screen.getByRole('combobox') as HTMLInputElement;
const ghost = () => screen.getByTestId('ghost').querySelector('.ghost-rest')?.textContent ?? null;
const warn = () => document.querySelector('.warn');

function type(text: string) {
  fireEvent.focus(input());
  fireEvent.change(input(), { target: { value: text } });
}

beforeEach(() => {
  entities.mockReset().mockResolvedValue([]);
  tags.mockReset().mockResolvedValue([]);
});

describe('mention validation timing', () => {
  it('no warning or invalid styling while typing @Fo', () => {
    render(<Harness />);
    type('@');
    type('@F');
    type('@Fo');
    expect(warn()).toBeNull();
    expect(input().getAttribute('aria-invalid')).toBeNull();
  });

  it('warns once a space commits the invalid token', () => {
    render(<Harness />);
    type('@Fo');
    type('@Fo ');
    expect(warn()?.textContent).toContain('@Fo');
    expect(input().getAttribute('aria-invalid')).toBe('true');
  });

  it('warns on blur, and on submit (forceValidate)', () => {
    const { rerender } = render(<Harness />);
    type('@Fo');
    expect(warn()).toBeNull();
    fireEvent.blur(input());
    expect(warn()).not.toBeNull();
    fireEvent.focus(input());
    expect(warn()).toBeNull();
    rerender(<Harness force />);
    expect(warn()).not.toBeNull();
  });

  it('no warning for a valid mention or an escaped @', () => {
    render(<Harness />);
    type('@project.foo \\@bar ');
    expect(warn()).toBeNull();
  });
});

describe('mention autocomplete', () => {
  beforeEach(() => {
    entities.mockResolvedValue([
      { slug: 'project/foobar', title: 'Foo Bar' },
      { slug: 'project/foo', title: 'Foo' },
      { slug: 'team/xfoo', title: 'X' },
    ]);
  });

  it('shows ranked dropdown and ghost for a prefix match; Tab accepts with a space', async () => {
    render(<Harness />);
    type('@proj');
    await waitFor(() => expect(screen.getAllByRole('option')).toHaveLength(3));
    // shortest prefix match first
    expect(screen.getAllByRole('option')[0].textContent).toContain('@project.foo');
    expect(ghost()).toBe('ect.foo');
    expect(screen.getByTestId('ghost').getAttribute('aria-hidden')).toBe('true');
    fireEvent.keyDown(input(), { key: 'Tab' });
    expect(input().value).toBe('@project.foo ');
    expect(screen.getByRole('listbox', { hidden: true }).hasAttribute('hidden')).toBe(true);
    expect(warn()).toBeNull();
  });

  it('ArrowRight at end accepts the ghost', async () => {
    render(<Harness />);
    type('@proj');
    await waitFor(() => expect(ghost()).not.toBeNull());
    fireEvent.keyDown(input(), { key: 'ArrowRight' });
    expect(input().value).toBe('@project.foo ');
  });

  it('Enter inserts the highlighted item', async () => {
    render(<Harness />);
    type('@proj');
    await waitFor(() => expect(screen.getAllByRole('option')).toHaveLength(3));
    fireEvent.keyDown(input(), { key: 'ArrowDown' });
    expect(input().getAttribute('aria-activedescendant')).toBe(
      screen.getAllByRole('option')[1].id,
    );
    fireEvent.keyDown(input(), { key: 'Enter' });
    expect(input().value).toBe('@project.foobar ');
  });

  it('substring-only match shows the dropdown but no ghost', async () => {
    entities.mockResolvedValue([{ slug: 'team/xfoo', title: 'X' }]);
    render(<Harness />);
    type('@foo');
    await waitFor(() => expect(screen.getAllByRole('option').length).toBeGreaterThan(0));
    expect(ghost()).toBeNull();
    fireEvent.keyDown(input(), { key: 'Tab' });
    expect(input().value).toBe('@team.xfoo ');
  });

  it('Escape closes the dropdown', async () => {
    render(<Harness />);
    type('@proj');
    await waitFor(() => expect(screen.getAllByRole('option').length).toBeGreaterThan(0));
    fireEvent.keyDown(input(), { key: 'Escape' });
    expect(screen.getByRole('listbox', { hidden: true }).hasAttribute('hidden')).toBe(true);
  });

  it('does not autocomplete after \\@', async () => {
    render(<Harness />);
    type('\\@proj');
    await act(async () => {
      await new Promise((r) => setTimeout(r, 250));
    });
    expect(entities).not.toHaveBeenCalled();
    expect(screen.getByRole('listbox', { hidden: true }).hasAttribute('hidden')).toBe(true);
  });

  it('debounces network calls and caches per prefix', async () => {
    render(<Harness />);
    type('@p');
    type('@pr');
    type('@pro');
    await waitFor(() => expect(entities).toHaveBeenCalledTimes(1));
    expect(entities.mock.calls[0][0]).toBe('pro');
    type('@pr');
    await waitFor(() => expect(entities).toHaveBeenCalledTimes(2));
    type('@pro');
    await act(async () => {
      await new Promise((r) => setTimeout(r, 250));
    });
    expect(entities).toHaveBeenCalledTimes(2); // cache hit
  });
});

describe('tag autocomplete', () => {
  beforeEach(() => {
    tags.mockResolvedValue([
      { label: 'research-notes', count: 9 },
      { label: 'research', count: 2 },
      { label: 'pre-research', count: 5 },
    ]);
  });

  it('ranks, ghosts, and Tab inserts #label plus a space', async () => {
    render(<Harness />);
    type('#res');
    await waitFor(() => expect(screen.getAllByRole('option')).toHaveLength(3));
    expect(screen.getAllByRole('option')[0].textContent).toContain('#research');
    expect(ghost()).toBe('earch');
    fireEvent.keyDown(input(), { key: 'Tab' });
    expect(input().value).toBe('#research ');
  });

  it('omits labels that cannot be typed as a single token', async () => {
    tags.mockResolvedValue([{ label: 'reserved domains' }, { label: 'research' }]);
    render(<Harness />);
    type('#res');
    await waitFor(() => expect(screen.getAllByRole('option')).toHaveLength(1));
    expect(screen.getByRole('option').textContent).toContain('#research');
  });

  it('substring tag match: dropdown, no ghost', async () => {
    tags.mockResolvedValue([{ label: 'pre-research', count: 5 }]);
    render(<Harness />);
    type('#res');
    await waitFor(() => expect(screen.getAllByRole('option')).toHaveLength(1));
    expect(ghost()).toBeNull();
    fireEvent.keyDown(input(), { key: 'Enter' });
    expect(input().value).toBe('#pre-research ');
  });
});
