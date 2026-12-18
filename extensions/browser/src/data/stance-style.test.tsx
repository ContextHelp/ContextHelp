/**
 * The stance style on an extension page: read from the worker's settings
 * service, read again after every settings write, handed to the stance
 * pickers below it.
 */
import { act, render, screen, waitFor } from '@testing-library/react';
import { installDomShims } from '../ui/testing/dom';
import { StancePicker } from '../ui/composites/StancePicker';
import type { StanceStyle } from '../ui/stance';
import { LiveStanceStyle } from './stance-style';

installDomShims();

function worker(initial: StanceStyle | Promise<never> = 'swatch') {
  let answer: StanceStyle | Promise<never> = initial;
  const listeners = new Set<() => void>();
  let reads = 0;
  return {
    settings: {
      get: async () => {
        reads++;
        return { stanceStyle: (await answer) as StanceStyle };
      },
    },
    watch: (f: () => void) => {
      listeners.add(f);
      return () => void listeners.delete(f);
    },
    answer: (v: StanceStyle | Promise<never>) => (answer = v),
    changed: () => listeners.forEach((f) => f()),
    listeners,
    reads: () => reads,
  };
}

const drawn = () => screen.getByRole('radiogroup', { name: 'Stance' }).getAttribute('data-appearance');

function page(w: ReturnType<typeof worker>) {
  return render(
    <LiveStanceStyle settings={w.settings} watch={w.watch}>
      <StancePicker value={null} onChange={() => {}} size="compact" />
    </LiveStanceStyle>,
  );
}

describe('LiveStanceStyle', () => {
  it('draws the pickers in the style the worker answers', async () => {
    const w = worker('emoji');
    page(w);
    await waitFor(() => expect(drawn()).toBe('emoji'));
  });

  it('thumbs and faces until the worker answers', () => {
    const w = worker(new Promise<never>(() => undefined));
    page(w);
    expect(drawn()).toBe('thumbs');
  });

  it('reads again after a settings write and redraws', async () => {
    const w = worker('swatch');
    page(w);
    await waitFor(() => expect(w.reads()).toBe(1));
    w.answer('face');
    await act(async () => w.changed());
    await waitFor(() => expect(drawn()).toBe('face'));
  });

  it('a failed read keeps the style already shown', async () => {
    const w = worker('icon-label');
    page(w);
    await waitFor(() => expect(drawn()).toBe('icon-label'));
    w.answer(Promise.reject(new Error('no worker')));
    await act(async () => w.changed());
    await waitFor(() => expect(w.reads()).toBe(2));
    expect(drawn()).toBe('icon-label');
  });

  it('stops listening when the page goes', async () => {
    const w = worker();
    const { unmount } = page(w);
    expect(w.listeners.size).toBe(1);
    unmount();
    expect(w.listeners.size).toBe(0);
  });
});
