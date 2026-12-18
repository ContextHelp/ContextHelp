import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { fakeSource, type FakeData } from '../../../data/testing/fake-source';
import { installDomShims } from '../../../ui/testing/dom';
import { memoryRouteStore, memorySwitcherStore } from '../../../worker/testing/navigator';
import type { Capture } from '../../../models/captures';
import { CaptureOff, CaptureRefused } from '../../../models/outbound';
import type { Page } from '../../../page';
import { LimitReached, type CaptureRequest, type PickedElement } from '../../../services/contracts';
import type { InboxNote } from '../../../services/inbox';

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
import { CaptureForm, NOTE_REFUSED, PICKED_ELSEWHERE, NOTE_SOURCE, NOTE_TEXT_HINT, OWNER_NOTE_HINT, RESTRICTED_NOTE_HINT, type FormServices } from './CaptureForm';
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
  const notes: InboxNote[] = [];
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
    },
    inbox: {
      send: async (n) => {
        calls.push('inbox.send');
        notes.push(n);
        if (fail) throw fail;
        return { captureId: 'n1' };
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
    notes,
    previews,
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
    fireEvent.click(submitButton('Clip page'));
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta).not.toHaveProperty('profile');
  });

  it("with none set, the footer says the server's default", async () => {
    const w = setup();
    await ready();
    expect(footer('default profile')).toBeTruthy();
    fireEvent.click(submitButton('Clip page'));
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta).not.toHaveProperty('profile');
  });

  it('with the default profile unreadable and no pick, the footer says so', async () => {
    setup({ defaultUnreadable: true });
    await ready();
    expect(screen.getByText('Default profile setting unreadable, re-save in options.')).toBeTruthy();
  });

  it('after a switch in the footer: it shows the new target; neither clip nor note names a profile', async () => {
    const w = setup({ activeProfile: 'personal' });
    await ready();
    await waitFor(() => expect(footer('personal')).toBeTruthy());
    fireEvent.keyDown(footer('personal'), { key: 'Enter' });
    fireEvent.keyDown(screen.getByRole('menu'), { key: '2' });
    await waitFor(() => expect(footer('work')).toBeTruthy());
    fireEvent.click(submitButton('Clip page'));
    await screen.findByText('Captured.');
    expect(w.requests[0].meta).not.toHaveProperty('profile');

    pickTab('Note');
    fireEvent.change(await screen.findByLabelText('Text'), { target: { value: 'a thought' } });
    fireEvent.click(screen.getByRole('button', { name: 'Send to inbox' }));
    await screen.findByText('Note captured.');
    expect(w.notes[0]).not.toHaveProperty('profile');
  });
});

describe('capture form: clip', () => {
  it('Clip page requests a page capture of the active tab, then submits exactly it', async () => {
    const w = setup();
    await ready();
    fireEvent.click(submitButton('Clip page'));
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
    fireEvent.click(submitButton('Clip page'));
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
    fireEvent.click(submitButton('Clip page'));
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

  it('Highlight tab: requests a selection capture', async () => {
    const w = setup();
    await ready();
    pickTab('Highlight');
    fireEvent.click(await screen.findByRole('button', { name: 'Clip selection' }));
    await waitFor(() => expect(sends(w.calls)).toEqual(['access https://example.com/post', 'request selection tab=5', 'submit c1']));
  });

  it('a page that cannot be captured: says so, submit off', async () => {
    setup({}, { tabId: 5, title: 'Extensions', url: 'chrome://extensions' });
    await screen.findByText('Only http and https pages can be captured.');
    expect((submitButton('Clip page') as HTMLButtonElement).disabled).toBe(true);
  });

  it.each([
    ['LimitReached', new LimitReached({ ok: false, reason: 'daily-limit', origin: 'https://ctxt.example.test', limit: 500, left: 0 }), 'Daily capture limit reached: 0 of 500 left today. Nothing was sent.'],
    ['CaptureOff', new CaptureOff(), 'Capture is off for this site in Options.'],
    ['CaptureRefused', new CaptureRefused('incognito'), 'Private windows are not captured.'],
  ])('shows %s with its fixed reason, no URL', async (_, err, text) => {
    const w = setup();
    await ready();
    w.failWith(err);
    fireEvent.click(submitButton('Clip page'));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toBe(text);
    expect(alert.textContent).not.toMatch(/https?:|example/);
  });
});

describe('capture form: note to inbox', () => {
  it('sends the text with hints, note and profile; the button waits for text', async () => {
    const w = setup({ activeProfile: 'work' });
    await ready();
    pickTab('Note');
    const send = await screen.findByRole('button', { name: 'Send to inbox' });
    expect((send as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(screen.getByLabelText('Text'), { target: { value: 'compare with the 2019 paper' } });
    fireEvent.change(screen.getByRole('combobox', { name: 'Hints' }), { target: { value: '#reading @project.ctxt' } });
    fireEvent.change(screen.getByLabelText('Note (optional)'), { target: { value: 'why I kept it' } });
    fireEvent.click(send);
    await screen.findByText('Note captured.');
    expect(w.notes).toEqual([
      { tabId: 5, content: 'compare with the 2019 paper', note: 'why I kept it', hints: ['reading'], mentions: ['@project.ctxt'] },
    ]);
    expect(w.requests).toEqual([]);
    // A note reads nothing from the page: no grant asked for.
    expect(sends(w.calls)).toEqual(['inbox.send']);
  });

  it('shows the source URL that will be sent, before submit: a Source section, the caption under the URL', async () => {
    setup();
    await ready();
    pickTab('Note');
    const panel = await screen.findByRole('tabpanel', { name: 'Note' });
    const section = await within(panel).findByRole('region', { name: 'Source' });
    const url = within(section).getByText('https://example.com/post');
    const caption = within(section).getByText(NOTE_SOURCE);
    expect(url.compareDocumentPosition(caption) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(section.getAttribute('aria-describedby')).toBe(caption.id);
    expect(within(panel).getByLabelText('Text')).toBeTruthy();
  });

  it('other tabs keep the current-page section, no source caption', async () => {
    setup();
    await ready();
    expect(await screen.findByRole('region', { name: 'Current page' })).toBeTruthy();
    expect(screen.queryByText(NOTE_SOURCE)).toBeNull();
  });

  it.each([
    ['no URL', { tabId: 5, title: 'New tab', url: '' }, '(no URL)'],
    ['a page that cannot be captured', { tabId: 5, title: 'Extensions', url: 'chrome://extensions' }, 'chrome://extensions'],
  ] as const)('%s: shows it and why, submit off with text', async (_, page, shown) => {
    const w = setup({}, page);
    pickTab('Note');
    const panel = await screen.findByRole('tabpanel', { name: 'Note' });
    await waitFor(() => expect(within(panel).getByText(shown)).toBeTruthy());
    const refusal = within(panel).getByText(NOTE_REFUSED);
    expect(refusal.textContent).not.toMatch(/:\/\/|example|extensions/);
    expect(within(panel).queryByText('Only http and https pages can be captured.')).toBeNull();
    fireEvent.change(screen.getByLabelText('Text'), { target: { value: 'a thought' } });
    const send = screen.getByRole('button', { name: 'Send to inbox' }) as HTMLButtonElement;
    expect(send.disabled).toBe(true);
    fireEvent.click(send);
    await act(async () => undefined);
    expect(w.notes).toEqual([]);
  });

  it.each([
    ['no URL', { tabId: 5, title: 'New tab', url: '' }],
    ['a refused page', { tabId: 5, title: 'Extensions', url: 'chrome://extensions' }],
  ] as const)('%s: no source caption, since no URL is sent', async (_, page) => {
    setup({}, page);
    pickTab('Note');
    const panel = await screen.findByRole('tabpanel', { name: 'Note' });
    await within(panel).findByText(NOTE_REFUSED);
    const section = within(panel).getByRole('region', { name: 'Source' });
    expect(within(section).queryByText(NOTE_SOURCE)).toBeNull();
    expect(section.hasAttribute('aria-describedby')).toBe(false);
  });

  it('sends the tab it shows: after another tab becomes active, that one', async () => {
    const w = setup();
    await ready();
    pickTab('Note');
    await w.switchTo({ tabId: 9, title: 'Other', url: 'https://other.test/read', captureUrl: 'https://other.test/read' });
    const panel = await screen.findByRole('tabpanel', { name: 'Note' });
    await waitFor(() => expect(within(panel).getByText('https://other.test/read')).toBeTruthy());
    fireEvent.change(screen.getByLabelText('Text'), { target: { value: 'a thought' } });
    fireEvent.click(screen.getByRole('button', { name: 'Send to inbox' }));
    await screen.findByText('Note captured.');
    expect(w.notes.map((n) => n.tabId)).toEqual([9]);
  });

  it('note copy, word for word', () => {
    expect(NOTE_SOURCE).toBe("This page's URL is sent with the text.");
    expect(NOTE_TEXT_HINT).toBe('Saved as the inbox item; people it is shared with can read it.');
    expect(NOTE_REFUSED).toBe('Notes can only be sent from an http or https page.');
  });

  it('the text says it is saved as the inbox item', async () => {
    setup();
    await ready();
    pickTab('Note');
    const text = await screen.findByLabelText('Text');
    const id = text.getAttribute('aria-describedby')!;
    expect(document.getElementById(id)?.textContent).toBe(NOTE_TEXT_HINT);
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
    pickTab('Highlight');
    await waitFor(() => expect(screen.getByRole('radiogroup', { name: 'Stance' })).toBeTruthy());
    const checked = within(screen.getByRole('radiogroup', { name: 'Stance' }))
      .getAllByRole('radio')
      .filter((r) => r.getAttribute('aria-checked') === 'true');
    expect(checked).toEqual([]);
  });

  it('unset on page, element and note unless picked: nothing sent', async () => {
    const w = setup();
    await ready();
    expect(screen.getByText('optional · none set')).toBeTruthy();
    fireEvent.click(submitButton('Clip page'));
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta).not.toHaveProperty('stance');
    pickTab('Element');
    fireEvent.click(await screen.findByRole('button', { name: 'Pick element' }));
    await screen.findByRole('region', { name: 'Picked element' });
    fireEvent.click(submitButton('Clip element'));
    await waitFor(() => expect(w.requests).toHaveLength(2));
    expect(w.requests[1].meta).not.toHaveProperty('stance');
  });

  it('a picked stance is sent as the typed value', async () => {
    const w = setup();
    await ready();
    fireEvent.click(stanceRadio('Lean disagree'));
    fireEvent.click(submitButton('Clip page'));
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta.stance).toBe('lean-disagree');
  });

  it('a highlight starts at its default from options, shown picked and changeable before sending', async () => {
    const w = setup();
    await ready();
    pickTab('Highlight');
    await waitFor(() => expect(stanceRadio('Neutral').getAttribute('aria-checked')).toBe('true'));
    fireEvent.click(stanceRadio('Neutral')); // picked again: none
    fireEvent.click(screen.getByRole('button', { name: 'Clip selection' }));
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
    fireEvent.click(submitButton('Clip page'));
    await screen.findByText('Captured.');
    expect(w.requests[0].meta.stance).toBe('disagree');
    await waitFor(() => expect(stanceRadio('Agree').getAttribute('aria-checked')).toBe('true'));
    fireEvent.click(submitButton('Clip page'));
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
      submitButton('Clip page'),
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
    pickTab('Highlight');
    await waitFor(() => expect(w.previews).toEqual(['hold 5', 'release 5']));
    pickTab('Page');
    await waitFor(() => expect(w.previews).toEqual(['hold 5', 'release 5', 'hold 5']));
  });

  it('submit lets go of it before the capture is staged; it stays off until the next edit', async () => {
    const w = setup();
    await ready();
    await waitFor(() => expect(w.previews).toEqual(['hold 5']));
    fireEvent.click(submitButton('Clip page'));
    await screen.findByText('Captured.');
    expect(w.previews).toEqual(['hold 5', 'release 5']);
    fireEvent.change(screen.getByLabelText('Note (optional)'), { target: { value: 'x' } });
    await waitFor(() => expect(w.previews).toEqual(['hold 5', 'release 5', 'hold 5']));
  });

  it('a refused submit: the form still shows the page, so the preview comes back', async () => {
    const w = setup();
    await ready();
    w.failWith(new CaptureOff());
    fireEvent.click(submitButton('Clip page'));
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
  const clip = () => submitButton('Clip element') as HTMLButtonElement;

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
