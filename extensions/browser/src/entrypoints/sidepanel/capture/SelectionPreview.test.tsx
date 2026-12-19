import { act, render, renderHook, screen } from '@testing-library/react';
import { MAX_SELECTION_PREVIEW } from '../../../content/protocol';
import type { SelectionPeek } from '../../../services/contracts';
import { SELECTION_HINT, SELECTION_POLL_MS, SelectionPreview, selectionSendable, trimmedHint, useSelectionPeek } from './SelectionPreview';

describe('SelectionPreview', () => {
  it('a selection: the text in the serif face, cut to six lines, and what is sent', () => {
    render(<SelectionPreview peek={{ text: 'Reading slowly is a habit.', length: 26 }} />);
    const region = screen.getByRole('region', { name: 'Selected text' });
    const quote = screen.getByText('Reading slowly is a habit.');
    expect(quote.className).toContain('font-serif');
    expect(quote.className).toContain('line-clamp-6');
    expect(region.getAttribute('aria-describedby')).toBeTruthy();
    expect(document.getElementById(region.getAttribute('aria-describedby')!)!.textContent).toBe(SELECTION_HINT);
    expect(selectionSendable({ text: 'Reading slowly is a habit.', length: 26 })).toBe(true);
  });

  it('a selection longer than its preview: how long it is, and that all of it is captured', () => {
    render(<SelectionPreview peek={{ text: 'x'.repeat(MAX_SELECTION_PREVIEW), length: 2340 }} />);
    expect(screen.getByText(trimmedHint(2340))).toBeTruthy();
    expect(trimmedHint(2340)).toBe('2,340 characters. The preview is trimmed; the whole text is captured. Nothing stays marked on the page.');
  });

  it.each<[string, SelectionPeek]>([
    ['nothing selected', { text: '', length: 0 }],
    ['only spaces', { text: '   ', length: 3 }],
  ])('%s: the empty state, pointing to Highlight for marks that stay', (_, peek) => {
    render(<SelectionPreview peek={peek} />);
    const empty = screen.getByRole('region', { name: 'Select text on the page' });
    expect(empty.textContent).toContain('Selection captures the text you have selected right now, as a one-off quote.');
    expect(empty.textContent).toContain('Want passages to stay marked? Use Highlight.');
    expect(selectionSendable(peek)).toBe(false);
  });

  it("the empty state's mark is the design's: 30px, four lines, the lower two at 40%", () => {
    render(<SelectionPreview peek={{ text: '', length: 0 }} />);
    const svg = screen.getByRole('region', { name: 'Select text on the page' }).querySelector('svg')!;
    expect(svg.getAttribute('aria-hidden')).toBe('true');
    expect(svg.getAttribute('viewBox')).toBe('0 0 24 24');
    const cls = (svg.getAttribute('class') ?? '').split(/\s+/);
    expect(cls).toContain('size-[30px]');
    expect(cls).not.toContain('size-8');
    expect(cls).toContain('text-foreground');
    expect(svg.getAttribute('stroke')).toBe('currentColor');
    expect(svg.getAttribute('stroke-width')).toBe('1.6');
    const paths = Array.from(svg.querySelectorAll('path')).map((p) => [p.getAttribute('d'), p.getAttribute('opacity')]);
    expect(paths).toEqual([
      ['M5 5h14M5 9h9', null],
      ['M5 14h14M5 18h6', '0.4'],
    ]);
  });

  it('the empty state\'s note keeps the design\'s 18px line', () => {
    render(<SelectionPreview peek={{ text: '', length: 0 }} />);
    const note = screen.getByText('Want passages to stay marked? Use Highlight.');
    expect(note.className.split(/\s+/)).toContain('leading-[18px]');
  });

  it('the page cannot be read: only what is sent, no empty state', () => {
    render(<SelectionPreview peek={null} />);
    expect(screen.getByText(SELECTION_HINT)).toBeTruthy();
    expect(screen.queryByRole('region')).toBeNull();
    // The capture reads the selection itself: the form can still send.
    expect(selectionSendable(null)).toBe(true);
  });

  it('not read yet: loading', () => {
    render(<SelectionPreview peek={undefined} />);
    expect(screen.getByRole('status', { name: 'Loading' })).toBeTruthy();
    expect(selectionSendable(undefined)).toBe(false);
  });
});

describe('useSelectionPeek', () => {
  beforeEach(() => jest.useFakeTimers());
  afterEach(() => jest.useRealTimers());

  it('reads at once, again on each tick and on focus; stops when the tab goes', async () => {
    const read = jest.fn(async (_tabId: number): Promise<SelectionPeek | null> => ({ text: 'a', length: 1 }));
    const { result, rerender } = renderHook(({ tabId }) => useSelectionPeek(read, tabId, 'https://a.test/'), { initialProps: { tabId: 4 as number | undefined } });
    await act(async () => undefined);
    expect(result.current).toEqual({ text: 'a', length: 1 });
    expect(read).toHaveBeenCalledTimes(1);
    await act(async () => jest.advanceTimersByTime(SELECTION_POLL_MS));
    expect(read).toHaveBeenCalledTimes(2);
    await act(async () => window.dispatchEvent(new Event('focus')));
    expect(read).toHaveBeenCalledTimes(3);
    expect(read.mock.calls.every(([id]) => id === 4)).toBe(true);
    rerender({ tabId: undefined });
    expect(result.current).toBeUndefined();
    await act(async () => jest.advanceTimersByTime(5 * SELECTION_POLL_MS));
    expect(read).toHaveBeenCalledTimes(3);
  });

  it('a failed read: null', async () => {
    const read = jest.fn(async () => Promise.reject(new Error('gone')));
    const { result } = renderHook(() => useSelectionPeek(read, 4, 'u'));
    await act(async () => undefined);
    expect(result.current).toBeNull();
  });
});
