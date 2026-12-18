import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { fakeSource, object, type FakeData } from '../../../data/testing/fake-source';
import { installDomShims } from '../../../ui/testing/dom';
import { memoryRouteStore, memorySwitcherStore } from '../../../worker/testing/navigator';
import type { Capture } from '../../../models/captures';
import { CaptureOff, CaptureRefused } from '../../../models/outbound';
import type { Page } from '../../../page';
import { LimitReached, type CaptureRequest, type PickedElement, type SelectionPeek } from '../../../services/contracts';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
installDomShims();

// The stance defaults come from the worker's settings view (never from a
// storage area a content script can write); a failed field has no value.
const mockSaved: Record<string, unknown> = {};
const mockFailed = new Set<string>();
jest.mock('../../../settings', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
}));

import { Sidebar } from '../Sidebar';
import { CaptureForm, PICKED_ELSEWHERE, OWNER_NOTE_HINT, RESTRICTED_NOTE_HINT, capturedHere, shortUrl, LOOKUPS_ON, type FormServices } from './CaptureForm';
import { stanceName } from '../../../ui/testing/stance';

const PAGE: Page = { tabId: 5, title: 'A post', url: 'https://example.com/post', captureUrl: 'https://example.com/post' };
const PROFILES = [
  { slug: 'personal', description: '', tags: [], default: true },
  { slug: 'work', description: '', tags: [], default: false },
];

/** The calls that send, without the settings reads. */
const sends = (calls: string[]) => calls.filter((c) => c !== 'settings.get');

function setup(data: FakeData = {}, first: Page = PAGE) {
  let page = first;
  let changed = () => undefined as void;
  let settingsChanged = () => undefined as void;
  const calls: string[] = [];
  const requests: CaptureRequest[] = [];
  const lookups = { answer: true, calls: 0 };
  /** What the Selection tab reads from the page; null: the page could not be read. */
  const selected: { peek: SelectionPeek | null; until?: Promise<unknown> } = { peek: { text: 'a quoted line', length: 13 } };
  const previews: string[] = [];
  let fail: unknown;
  /** What the next picks answer, in order; the last one repeats. */
  const picked: Array<PickedElement | Error> = [
    { selector: 'main > table', url: PAGE.url, title: 'A post', preview: '| a | b |' },
  ];
  const access = { answer: Promise.resolve(true) as Promise<boolean> };
  const services: FormServices = {
    clipAccess: {
      request: (url) => {
        calls.push(`access ${url}`);
        return access.answer;
      },
    },
    capture: {
      request: async (r) => {
        calls.push(`request ${r.kind} tab=${r.tabId}`);
        requests.push(r);
        if (fail) throw fail;
        return { captureId: 'c1' };
      },
      submit: async (ids) => void calls.push(`submit ${ids.join(',')}`),
      list: async () => [] as Capture[],
      pick: async (tabId) => {
        calls.push(`pick tab=${tabId}`);
        const next = picked.length > 1 ? picked.shift()! : picked[0];
        if (next instanceof Error) throw next;
        return next;
      },
      selection: async () => {
        await selected.until;
        return selected.peek;
      },
    },
    lookups: {
      turnOn: async () => {
        lookups.calls += 1;
        return lookups.answer;
      },
    },
    suggest: { draft: async () => null, prefix: async () => null },
    activePage: async () => page,
    watchActivePage: (onChange) => {
      changed = onChange;
      return () => undefined;
    },
    preview: {
      hold: (tabId) => void previews.push(`hold ${tabId}`),
      release: (tabId) => void previews.push(`release ${tabId}`),
    },
    settings: {
      get: async () => {
        calls.push('settings.get');
        const view = (k: string) => (mockFailed.has(k) ? { status: 'invalid' as const } : { status: 'ok' as const, value: mockSaved[k] });
        return { defaultStance: view('defaultStance'), defaultHighlightStance: view('defaultHighlightStance') } as never;
      },
    },
    watchSettings: (onChange) => {
      settingsChanged = onChange;
      return () => undefined;
    },
  };
  const source = fakeSource({ profiles: PROFILES, connection: 'connected', ...data });
  // As the panel mounts it: under the sidebar's header (profile and health).
  const view = render(
    <Sidebar
      source={source}
      routes={memoryRouteStore()}
      switcher={memorySwitcherStore()}
      windowId={3}
      options={() => null}
      home={<CaptureForm services={services} />}
    />,
  );
  /** Another tab becomes active, as the browser reports it. */
  const switchTo = (p: Page) =>
    act(async () => {
      page = p;
      changed();
    });
  /** A settings save in options, as the worker announces it. */
  const settingsSaved = () =>
    act(async () => {
      settingsChanged();
    });
  return {
    calls,
    requests,
    previews,
    lookups,
    selected,
    source,
    access,
    switchTo,
    settingsSaved,
    unmount: view.unmount,
    failWith: (e: unknown) => (fail = e),
    /** The picks to answer next, in order. */
    picks: (...next: Array<PickedElement | Error>) => picked.splice(0, picked.length, ...next),
  };
}

const submitButton = (name: string) => screen.getByRole('button', { name });
const stanceRadio = (label: string) => within(screen.getByRole('radiogroup', { name: 'Stance' })).getByRole('radio', { name: stanceName(label) });
const tab = (name: string) => screen.getByRole('tab', { name });

/** Radix tabs switch on mousedown (pointer) or keyboard focus. */
function pickTab(name: string) {
  fireEvent.mouseDown(tab(name), { button: 0, ctrlKey: false });
}

async function ready() {
  await screen.findByText('A post');
  await waitFor(() => expect(screen.getByRole('button', { name: /^Saving to / })).toBeTruthy());
}

beforeEach(() => {
  for (const k of Object.keys(mockSaved)) delete mockSaved[k];
  mockFailed.clear();
  mockSaved.defaultStance = null;
  mockSaved.defaultHighlightStance = 'neutral';
});

describe('capture form: profile', () => {
  /** The panel footer's target: the fake source names no server, so the profile alone. */
  const footer = (name: string) => screen.getByRole('button', { name: `Saving to ${name}` });

  it("the footer names the session's profile; the clip names none (the worker stamps it)", async () => {
    const w = setup({ activeProfile: 'work' });
    await ready();
    await waitFor(() => expect(footer('work')).toBeTruthy());
    fireEvent.click(submitButton('Capture page'));
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta).not.toHaveProperty('profile');
  });

  it("with none set, the footer says the server's default", async () => {
    const w = setup();
    await ready();
    expect(footer('default profile')).toBeTruthy();
    fireEvent.click(submitButton('Capture page'));
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta).not.toHaveProperty('profile');
  });

  it('with the default profile unreadable and no pick, the footer says so', async () => {
    setup({ defaultUnreadable: true });
    await ready();
    expect(screen.getByText('Default profile setting unreadable, re-save in options.')).toBeTruthy();
  });

  it('after a switch in the footer: it shows the new target; the capture names no profile', async () => {
    const w = setup({ activeProfile: 'personal' });
    await ready();
    await waitFor(() => expect(footer('personal')).toBeTruthy());
    fireEvent.keyDown(footer('personal'), { key: 'Enter' });
    fireEvent.keyDown(screen.getByRole('menu'), { key: '2' });
    await waitFor(() => expect(footer('work')).toBeTruthy());
    fireEvent.click(submitButton('Capture page'));
    await screen.findByText('Captured.');
    expect(w.requests[0].meta).not.toHaveProperty('profile');
  });
});

describe('capture form: clip', () => {
  it('Capture page requests a page capture of the active tab, then submits exactly it', async () => {
    const w = setup();
    await ready();
    fireEvent.click(submitButton('Capture page'));
    await screen.findByText('Captured.');
    expect(sends(w.calls)).toEqual(['access https://example.com/post', 'request page tab=5', 'submit c1']);
  });

  it('the grant for the site is asked for inside the click handler, before anything reaches the worker', async () => {
    const w = setup();
    await ready();
    let answer!: (v: boolean) => void;
    w.access.answer = new Promise((r) => (answer = r));
    // fireEvent runs the handler synchronously: the request is already made
    // when it returns, with no await before it (Firefox drops the user
    // action after one), and nothing has been sent.
    fireEvent.click(submitButton('Capture page'));
    expect(sends(w.calls)).toEqual(['access https://example.com/post']);
    // The worker is asked only once the prompt is answered.
    await act(async () => undefined);
    expect(w.requests).toHaveLength(0);
    answer(true);
    await screen.findByText('Captured.');
    expect(sends(w.calls)).toEqual(['access https://example.com/post', 'request page tab=5', 'submit c1']);
  });

  it.each<[string, () => Promise<boolean>]>([
    ['refused', async () => false],
    ['a prompt the browser cannot show', async () => Promise.reject(new Error('permissions.request needs a user action'))],
  ])('a grant %s: the clip still goes to the worker, which refuses it', async (_, answer) => {
    const w = setup();
    await ready();
    w.access.answer = answer();
    w.access.answer.catch(() => undefined);
    fireEvent.click(submitButton('Capture page'));
    await waitFor(() => expect(sends(w.calls)).toEqual(['access https://example.com/post', 'request page tab=5', 'submit c1']));
  });

  it('Enter in the hints field submits the form', async () => {
    const w = setup();
    await ready();
    const hints = screen.getByRole('combobox', { name: 'Hints' });
    fireEvent.change(hints, { target: { value: 'reading' } });
    fireEvent.submit(hints.closest('form')!);
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta.hints).toEqual(['reading']);
  });

  it('Selection tab: requests a selection capture', async () => {
    const w = setup();
    await ready();
    pickTab('Selection');
    fireEvent.click(await screen.findByRole('button', { name: 'Capture selection' }));
    await waitFor(() => expect(sends(w.calls)).toEqual(['access https://example.com/post', 'request selection tab=5', 'submit c1']));
  });

  it('a page that cannot be captured: says so, submit off', async () => {
    setup({}, { tabId: 5, title: 'Extensions', url: 'chrome://extensions' });
    await screen.findByText('Only http and https pages can be captured.');
    expect((submitButton('Capture page') as HTMLButtonElement).disabled).toBe(true);
  });

  it.each([
    ['LimitReached', new LimitReached({ ok: false, reason: 'daily-limit', origin: 'https://ctxt.example.test', limit: 500, left: 0 }), 'Daily capture limit reached: 0 of 500 left today. Nothing was sent.'],
    ['CaptureOff', new CaptureOff(), 'Capture is off for this site in Options.'],
    ['CaptureRefused', new CaptureRefused('incognito'), 'Private windows are not captured.'],
  ])('shows %s with its fixed reason, no URL', async (_, err, text) => {
    const w = setup();
    await ready();
    w.failWith(err);
    fireEvent.click(submitButton('Capture page'));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toBe(text);
    expect(alert.textContent).not.toMatch(/https?:|example/);
  });
});

describe('capture form: stance', () => {
  it("reads the defaults from the worker's settings view, and again after a settings save", async () => {
    mockSaved.defaultStance = 'agree';
    const w = setup();
    await ready();
    await waitFor(() => expect(stanceRadio('Agree').getAttribute('aria-checked')).toBe('true'));
    expect(w.calls).toContain('settings.get');
    mockSaved.defaultStance = 'disagree';
    await w.settingsSaved();
    await waitFor(() => expect(stanceRadio('Disagree').getAttribute('aria-checked')).toBe('true'));
  });

  it('a stance default the worker could not read prefills nothing', async () => {
    mockSaved.defaultHighlightStance = 'agree';
    mockFailed.add('defaultHighlightStance');
    setup();
    await ready();
    pickTab('Selection');
    await waitFor(() => expect(screen.getByRole('radiogroup', { name: 'Stance' })).toBeTruthy());
    const checked = within(screen.getByRole('radiogroup', { name: 'Stance' }))
      .getAllByRole('radio')
      .filter((r) => r.getAttribute('aria-checked') === 'true');
    expect(checked).toEqual([]);
  });

  it('unset on page and element unless picked: nothing sent', async () => {
    const w = setup();
    await ready();
    expect(screen.getByText('optional · none set')).toBeTruthy();
    fireEvent.click(submitButton('Capture page'));
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta).not.toHaveProperty('stance');
    pickTab('Element');
    fireEvent.click(await screen.findByRole('button', { name: 'Pick element' }));
    await screen.findByRole('region', { name: 'Picked element' });
    fireEvent.click(submitButton('Capture element'));
    await waitFor(() => expect(w.requests).toHaveLength(2));
    expect(w.requests[1].meta).not.toHaveProperty('stance');
  });

  it('a picked stance is sent as the typed value', async () => {
    const w = setup();
    await ready();
    fireEvent.click(stanceRadio('Lean disagree'));
    fireEvent.click(submitButton('Capture page'));
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta.stance).toBe('lean-disagree');
  });

  it('a highlight starts at its default from options, shown picked and changeable before sending', async () => {
    const w = setup();
    await ready();
    pickTab('Selection');
    await waitFor(() => expect(stanceRadio('Neutral').getAttribute('aria-checked')).toBe('true'));
    fireEvent.click(stanceRadio('Neutral')); // picked again: none
    fireEvent.click(screen.getByRole('button', { name: 'Capture selection' }));
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta).not.toHaveProperty('stance');
  });

  it('the default stance from options applies to the next capture, after a send too', async () => {
    const w = setup();
    await ready();
    mockSaved.defaultStance = 'agree';
    // Saved in options: the worker announces it and the form reads the view again.
    await w.settingsSaved();
    await waitFor(() => expect(stanceRadio('Agree').getAttribute('aria-checked')).toBe('true'));
    fireEvent.click(stanceRadio('Disagree'));
    fireEvent.click(submitButton('Capture page'));
    await screen.findByText('Captured.');
    expect(w.requests[0].meta.stance).toBe('disagree');
    await waitFor(() => expect(stanceRadio('Agree').getAttribute('aria-checked')).toBe('true'));
    fireEvent.click(submitButton('Capture page'));
    await waitFor(() => expect(w.requests).toHaveLength(2));
    expect(w.requests[1].meta.stance).toBe('agree');
  });
});

describe('capture form: note hint (owner-only notes)', () => {
  it.each([
    ['the owner', { owner: true }, OWNER_NOTE_HINT],
    ['another principal', { owner: false }, RESTRICTED_NOTE_HINT],
    ['a caller that cannot be read', {}, RESTRICTED_NOTE_HINT],
  ])('%s', async (_, data, hint) => {
    setup(data);
    await ready();
    await waitFor(() => expect(screen.getByLabelText('Note (optional)').getAttribute('aria-describedby')).toBeTruthy());
    const id = screen.getByLabelText('Note (optional)').getAttribute('aria-describedby')!;
    await waitFor(() => expect(document.getElementById(id)?.textContent).toBe(hint));
  });
});

describe('capture form: keyboard', () => {
  it('tab order: kind tabs, hints, note, stance, then the footer: target, submit', async () => {
    setup();
    await ready();
    const order = [
      tab('Page'),
      screen.getByRole('combobox', { name: 'Hints' }),
      screen.getByLabelText('Note (optional)'),
      within(screen.getByRole('radiogroup', { name: 'Stance' })).getAllByRole('radio')[0],
      screen.getByRole('button', { name: /^Saving to / }),
      submitButton('Capture page'),
    ];
    for (let i = 1; i < order.length; i++) {
      expect(order[i - 1].compareDocumentPosition(order[i]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    }
    for (const el of order) expect(el.tabIndex).toBeGreaterThanOrEqual(-1);
    await act(async () => undefined);
  });
});

describe('capture form: ingest preview', () => {
  it('the Page tab on a page that can be captured holds the preview on its tab', async () => {
    const w = setup();
    await ready();
    await waitFor(() => expect(w.previews).toEqual(['hold 5']));
  });

  it('another kind lets go of it; back on Page, held again', async () => {
    const w = setup();
    await ready();
    await waitFor(() => expect(w.previews).toEqual(['hold 5']));
    pickTab('Selection');
    await waitFor(() => expect(w.previews).toEqual(['hold 5', 'release 5']));
    pickTab('Page');
    await waitFor(() => expect(w.previews).toEqual(['hold 5', 'release 5', 'hold 5']));
  });

  it('submit lets go of it before the capture is staged; it stays off until the next edit', async () => {
    const w = setup();
    await ready();
    await waitFor(() => expect(w.previews).toEqual(['hold 5']));
    fireEvent.click(submitButton('Capture page'));
    await screen.findByText('Captured.');
    expect(w.previews).toEqual(['hold 5', 'release 5']);
    fireEvent.change(screen.getByLabelText('Note (optional)'), { target: { value: 'x' } });
    await waitFor(() => expect(w.previews).toEqual(['hold 5', 'release 5', 'hold 5']));
  });

  it('a refused submit: the form still shows the page, so the preview comes back', async () => {
    const w = setup();
    await ready();
    w.failWith(new CaptureOff());
    fireEvent.click(submitButton('Capture page'));
    await screen.findByRole('alert');
    await waitFor(() => expect(w.previews).toEqual(['hold 5', 'release 5', 'hold 5']));
  });

  it('another tab becomes active: the old tab is let go, the new one held', async () => {
    const w = setup();
    await ready();
    await waitFor(() => expect(w.previews).toEqual(['hold 5']));
    await w.switchTo({ tabId: 7, title: 'B', url: 'https://b.test/', captureUrl: 'https://b.test/' });
    await waitFor(() => expect(w.previews).toEqual(['hold 5', 'release 5', 'hold 7']));
  });

  it('the tab moves to another page: held again for the new document', async () => {
    const w = setup();
    await ready();
    await waitFor(() => expect(w.previews).toEqual(['hold 5']));
    await w.switchTo({ ...PAGE, url: 'https://example.com/next', captureUrl: 'https://example.com/next' });
    await waitFor(() => expect(w.previews).toEqual(['hold 5', 'release 5', 'hold 5']));
  });

  it('a page that cannot be captured is never held', async () => {
    const w = setup({}, { tabId: 5, title: 'Extensions', url: 'chrome://extensions' });
    await screen.findByText('Only http and https pages can be captured.');
    expect(w.previews).toEqual([]);
  });

  it('the form going away lets go of the tab', async () => {
    const w = setup();
    await ready();
    await waitFor(() => expect(w.previews).toEqual(['hold 5']));
    w.unmount();
    expect(w.previews).toEqual(['hold 5', 'release 5']);
  });
});

describe('capture form: Element tab, the pick staged until submit', () => {
  const picked = () => screen.queryByRole('region', { name: 'Picked element' });
  const clip = () => submitButton('Capture element') as HTMLButtonElement;

  async function pickOne(w: ReturnType<typeof setup>) {
    fireEvent.click(await screen.findByRole('button', { name: 'Pick element' }));
    await waitFor(() => expect(picked()).not.toBeNull());
    return w;
  }

  it('submit is off until an element is picked; picking asks for access, then picks, and sends nothing', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    await screen.findByRole('button', { name: 'Pick element' });
    expect(clip().disabled).toBe(true);
    await pickOne(w);
    expect(sends(w.calls)).toEqual(['access https://example.com/post', 'pick tab=5']);
    expect(w.requests).toEqual([]);
    expect(within(picked()!).getByText('| a | b |')).toBeTruthy();
    expect(within(picked()!).getByText('main > table')).toBeTruthy();
    expect(clip().disabled).toBe(false);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Pick again' }));
  });

  it('focus is moved once: a later visit to the Element tab leaves it where it is', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    await pickOne(w);
    fireEvent.click(screen.getByRole('button', { name: 'Clear' }));
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Pick element' }));
    pickTab('Page');
    tab('Page').focus();
    pickTab('Element');
    expect(document.activeElement).not.toBe(screen.getByRole('button', { name: 'Pick element' }));
  });

  it('submit sends the picked element once with the note and hints, then clears it', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    await pickOne(w);
    fireEvent.change(screen.getByRole('combobox', { name: 'Hints' }), { target: { value: 'tables' } });
    fireEvent.change(screen.getByLabelText('Note (optional)'), { target: { value: 'why it matters' } });
    fireEvent.click(clip());
    await waitFor(() => expect(sends(w.calls)).toContain('submit c1'));
    expect(w.requests).toEqual([
      { kind: 'element', tabId: 5, selector: 'main > table', meta: { hints: ['tables'], note: 'why it matters' } },
    ]);
    expect(await screen.findByText('Captured.')).toBeTruthy();
    await waitFor(() => expect(picked()).toBeNull());
    expect(clip().disabled).toBe(true);
  });

  it('Enter in a field submits the picked element, as on the other tabs', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    await pickOne(w);
    fireEvent.submit(screen.getByRole('combobox', { name: 'Hints' }).closest('form')!);
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].selector).toBe('main > table');
  });

  it('pick again replaces the staged element', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    w.picks(
      { selector: 'main > table', url: PAGE.url, title: 'A post', preview: '| a | b |' },
      { selector: 'aside > ul', url: PAGE.url, title: 'A post', preview: '- one' },
    );
    await pickOne(w);
    fireEvent.click(screen.getByRole('button', { name: 'Pick again' }));
    await waitFor(() => expect(within(picked()!).queryByText('aside > ul')).not.toBeNull());
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Pick again' }));
    expect(within(picked()!).queryByText('main > table')).toBeNull();
    fireEvent.click(clip());
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].selector).toBe('aside > ul');
  });

  it('clear removes the staged element; submit off again', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    await pickOne(w);
    fireEvent.click(screen.getByRole('button', { name: 'Clear' }));
    expect(picked()).toBeNull();
    expect(clip().disabled).toBe(true);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Pick element' }));
  });

  it('kept across a switch to another kind tab and back', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    await pickOne(w);
    pickTab('Page');
    pickTab('Element');
    expect(picked()).not.toBeNull();
    expect(clip().disabled).toBe(false);
  });

  it('kept on another page, but not sent there: submit off until back on the page it was picked on', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    await pickOne(w);
    await w.switchTo({ tabId: 5, title: 'Next', url: 'https://example.com/next', captureUrl: 'https://example.com/next' });
    expect(picked()).not.toBeNull();
    expect(picked()!.getAttribute('aria-describedby')).toBe(screen.getByText(PICKED_ELSEWHERE).id);
    expect(clip().disabled).toBe(true);
    await w.switchTo(PAGE);
    expect(screen.queryByText(PICKED_ELSEWHERE)).toBeNull();
    expect(clip().disabled).toBe(false);
  });

  it('Esc while picking: no error, nothing staged or sent, Pick element works again', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    // As the cancel arrives from the tab through the worker: a plain error carrying the picker's name.
    w.picks(Object.assign(new Error('element picker cancelled'), { name: 'PickerCancelled' }));
    const pick = await screen.findByRole('button', { name: 'Pick element' });
    fireEvent.click(pick);
    await waitFor(() => expect(sends(w.calls)).toContain('pick tab=5'));
    await waitFor(() => expect((pick as HTMLButtonElement).disabled).toBe(false));
    expect(pick.getAttribute('aria-busy')).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(picked()).toBeNull();
    expect(w.requests).toEqual([]);
  });

  it('a pick that fails otherwise says so; nothing staged', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    w.picks(new Error('no content script'));
    fireEvent.click(await screen.findByRole('button', { name: 'Pick element' }));
    expect((await screen.findByRole('alert')).textContent).toBe('Something went wrong. Try again.');
    expect(picked()).toBeNull();
  });
});

describe('capture form: kind tabs', () => {
  it('Page, Selection and Element, in that order; no quick note', async () => {
    setup();
    await ready();
    // The form's own tabs, not the panel's Capture / Recent nav around it.
    const nav = screen.getByRole('tablist', { name: 'Views' });
    const kinds = screen.getAllByRole('tab').filter((t) => !nav.contains(t));
    expect(kinds.map((t) => t.textContent)).toEqual(['Page', 'Selection', 'Element']);
    expect(screen.queryByLabelText('Text')).toBeNull();
  });

  it('the page is named by its title and its address without the scheme', async () => {
    setup();
    await ready();
    const page = screen.getAllByRole('region', { name: 'Current page' })[0];
    expect(page.textContent).toBe('A postexample.com/post');
  });
});

describe('capture form: Page tab banner and primary label', () => {
  const CAPTURED = object('p1', { summaries: ['A post'], created_at: '2026-03-01T09:00:00Z' });

  it('the page object for this profile: Captured before, and the button reads Update', async () => {
    const w = setup({ objects: [CAPTURED], page: { url: PAGE.captureUrl!, title: 'A post', total: 1, object: CAPTURED, keyed: true } });
    await ready();
    await screen.findByRole('region', { name: 'Captured before' });
    expect(submitButton('Update')).toBeTruthy();
    fireEvent.click(submitButton('Update'));
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].kind).toBe('page');
  });

  it('an object from the page that is not its page object: Captured before, the button stays Capture page', async () => {
    setup({ objects: [CAPTURED], page: { url: PAGE.captureUrl!, title: 'A post', total: 1, object: CAPTURED } });
    await ready();
    await screen.findByRole('region', { name: 'Captured before' });
    expect(submitButton('Capture page')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Update' })).toBeNull();
  });

  it('Update is for the page only: Selection and Element read Capture', async () => {
    setup({ objects: [CAPTURED], page: { url: PAGE.captureUrl!, title: 'A post', total: 1, object: CAPTURED, keyed: true } });
    await ready();
    await screen.findByRole('button', { name: 'Update' });
    pickTab('Selection');
    expect(await screen.findByRole('button', { name: 'Capture selection' })).toBeTruthy();
    pickTab('Element');
    expect(await screen.findByRole('button', { name: 'Capture element' })).toBeTruthy();
  });

  it('an answer about another page: no Captured before, the button stays Capture page', async () => {
    setup({ objects: [CAPTURED], page: { url: 'https://example.com/other', title: 'Other', total: 1, object: CAPTURED, keyed: true } });
    await ready();
    await waitFor(() => expect(submitButton('Capture page')).toBeTruthy());
    expect(screen.queryByRole('region', { name: 'Captured before' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Update' })).toBeNull();
  });

  it('a failed read after a tab switch: no banner or Update left from the page before', async () => {
    const w = setup({ objects: [CAPTURED], page: { url: PAGE.captureUrl!, title: 'A post', total: 1, object: CAPTURED, keyed: true } });
    await ready();
    await screen.findByRole('region', { name: 'Captured before' });
    expect(submitButton('Update')).toBeTruthy();
    w.source.thisPage!.view = async () => Promise.reject(new Error('worker gone'));
    const OTHER: Page = { tabId: 6, title: 'Another post', url: 'https://example.com/another', captureUrl: 'https://example.com/another' };
    await w.switchTo(OTHER);
    await act(async () => w.source.emit({ kind: 'page' }));
    await screen.findByText('Another post');
    await waitFor(() => expect(submitButton('Capture page')).toBeTruthy());
    expect(screen.queryByRole('region', { name: 'Captured before' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Update' })).toBeNull();
  });

  it('never captured: no banner, Capture page', async () => {
    setup();
    await ready();
    expect(submitButton('Capture page')).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Captured before' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'Page lookups are off' })).toBeNull();
  });

  it('lookups off: the banner, with when Recent here captured the page; Turn on lookups asks the worker', async () => {
    const w = setup({
      page: { blocked: 'lookups-off' },
      captures: [
        { id: 'c0', kind: 'page', url: 'https://example.com/other', title: '', profile: '', state: 'sent', serverOrigin: '', createdAt: new Date().toISOString(), updatedAt: '' },
        { id: 'c1', kind: 'page', url: 'https://example.com/post#top', title: '', profile: '', state: 'done', serverOrigin: '', createdAt: new Date().toISOString(), updatedAt: '' },
      ],
    });
    await ready();
    const banner = await screen.findByRole('region', { name: 'Page lookups are off' });
    expect(submitButton('Capture page')).toBeTruthy();
    fireEvent.click(within(banner).getByRole('button', { name: 'Why?' }));
    await waitFor(() => expect(banner.textContent).toContain('You captured this page just now (found in Recent on this device).'));
    fireEvent.click(within(banner).getByRole('button', { name: 'Turn on lookups' }));
    await waitFor(() => expect(w.lookups.calls).toBe(1));
  });

  it('Turn on lookups that works: focus moves to what replaces the banner, and a status says lookups are on', async () => {
    const CAPTURED_ON = object('p1', { summaries: ['A post'], created_at: '2026-03-01T09:00:00Z' });
    const w = setup({ objects: [CAPTURED_ON], page: { blocked: 'lookups-off' } });
    await ready();
    const banner = await screen.findByRole('region', { name: 'Page lookups are off' });
    const button = within(banner).getByRole('button', { name: 'Turn on lookups' });
    button.focus();
    // The worker saves the setting; the page is read again and now found.
    w.source.thisPage!.view = async () => ({ url: PAGE.captureUrl!, title: 'A post', total: 1, object: CAPTURED_ON, keyed: true });
    fireEvent.click(button);
    await waitFor(() => expect(w.lookups.calls).toBe(1));
    await act(async () => w.source.emit({ kind: 'page' }));
    const found = await screen.findByRole('region', { name: 'Captured before' });
    await waitFor(() => expect(found.parentElement!.contains(document.activeElement) || document.activeElement === found.parentElement).toBe(true));
    expect(screen.getAllByRole('status').some((el) => el.textContent === LOOKUPS_ON)).toBe(true);
  });

  it('Turn on lookups refused: focus stays on the button, no status that lookups are on', async () => {
    const w = setup({ page: { blocked: 'lookups-off' } });
    w.lookups.answer = false;
    await ready();
    const banner = await screen.findByRole('region', { name: 'Page lookups are off' });
    const button = within(banner).getByRole('button', { name: 'Turn on lookups' });
    button.focus();
    fireEvent.click(button);
    await waitFor(() => expect(w.lookups.calls).toBe(1));
    await waitFor(() => expect(button.textContent).toBe('Turn on lookups'));
    expect(document.activeElement).toBe(button);
    expect(screen.getAllByRole('status').some((el) => el.textContent === LOOKUPS_ON)).toBe(false);
  });

  it('lookups off: Open in settings shows the options in the panel', async () => {
    setup({ page: { blocked: 'lookups-off' } });
    await ready();
    const banner = await screen.findByRole('region', { name: 'Page lookups are off' });
    expect(within(banner).getByRole('button', { name: /Open in settings/ })).toBeTruthy();
  });

  it('any other reason nothing was looked up: no banner', async () => {
    setup({ page: { blocked: 'remote-server' } });
    await ready();
    await waitFor(() => expect(submitButton('Capture page')).toBeTruthy());
    expect(screen.queryByRole('region', { name: 'Page lookups are off' })).toBeNull();
  });
});

describe('capture form: Selection tab', () => {
  it('shows the selected text and sends a selection capture', async () => {
    const w = setup();
    await ready();
    pickTab('Selection');
    const region = await screen.findByRole('region', { name: 'Selected text' });
    expect(region.textContent).toContain('a quoted line');
    fireEvent.click(submitButton('Capture selection'));
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].kind).toBe('selection');
  });

  it('nothing selected: the empty state, submit off', async () => {
    const w = setup();
    w.selected.peek = { text: '', length: 0 };
    await ready();
    pickTab('Selection');
    await screen.findByRole('region', { name: 'Select text on the page' });
    expect((submitButton('Capture selection') as HTMLButtonElement).disabled).toBe(true);
  });

  it('before the first read answers: loading, submit off until the text is there', async () => {
    const w = setup();
    let answer = () => undefined as void;
    w.selected.until = new Promise<void>((r) => (answer = r));
    await ready();
    pickTab('Selection');
    await screen.findByRole('status', { name: 'Loading' });
    expect((submitButton('Capture selection') as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(submitButton('Capture selection'));
    await act(async () => answer());
    await screen.findByRole('region', { name: 'Selected text' });
    expect((submitButton('Capture selection') as HTMLButtonElement).disabled).toBe(false);
    expect(w.requests).toHaveLength(0);
  });

  it('a page that cannot be read: the hint only, submit stays on (the capture reads the selection itself)', async () => {
    const w = setup();
    w.selected.peek = null;
    await ready();
    pickTab('Selection');
    await waitFor(() => expect(screen.queryByRole('status', { name: 'Loading' })).toBeNull());
    expect(screen.queryByRole('region', { name: 'Selected text' })).toBeNull();
    expect((submitButton('Capture selection') as HTMLButtonElement).disabled).toBe(false);
  });
});

describe('captured here and the short address', () => {
  const NOW = Date.parse('2026-12-18T12:00:00Z');
  const row = (url: string, state: 'sent' | 'done' | 'failed', createdAt: string) =>
    ({ id: url + state, kind: 'page', url, title: '', profile: '', state, serverOrigin: '', createdAt, updatedAt: createdAt }) as const;

  it('the newest sent capture of the page, by normalized URL', () => {
    const rows = [
      row('https://example.com/post', 'failed', '2026-12-18T11:59:00Z'),
      row('https://example.com/post#a', 'sent', '2026-12-18T09:00:00Z'),
      row('https://example.com/post', 'done', '2026-12-01T09:00:00Z'),
    ];
    expect(capturedHere(rows, 'https://example.com/post', NOW)).toBe('3 hours ago');
  });

  it('none sent, no URL or no list: null', () => {
    expect(capturedHere([row('https://example.com/post', 'failed', '2026-12-18T11:00:00Z')], 'https://example.com/post', NOW)).toBeNull();
    expect(capturedHere([], undefined, NOW)).toBeNull();
    expect(capturedHere(undefined, 'https://example.com/post', NOW)).toBeNull();
  });

  it.each([
    ['https://example.com/', 'example.com'],
    ['http://localhost:47610/article?x=1', 'localhost:47610/article?x=1'],
    ['about:blank', 'about:blank'],
    ['not a url', 'not a url'],
  ])('%s → %s', (url, short) => {
    expect(shortUrl(url)).toBe(short);
  });
});
