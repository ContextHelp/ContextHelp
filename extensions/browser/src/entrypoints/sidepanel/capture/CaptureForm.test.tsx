import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { fakeSource, object, type FakeData } from '../../../data/testing/fake-source';
import { installDomShims } from '../../../ui/testing/dom';
import { memoryRouteStore, memorySwitcherStore } from '../../../worker/testing/navigator';
import type { Capture } from '../../../models/captures';
import { CaptureOff, CaptureRefused } from '../../../models/outbound';
import type { Page } from '../../../page';
import { LimitReached, type CaptureRequest, type PickedElement, type SelectionPeek } from '../../../services/contracts';
import { createFormDraft } from '../../../assist/related-draft';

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
import { HINTS_HELP } from './HintField';

const PAGE: Page = { tabId: 5, title: 'A post', url: 'https://example.com/post', captureUrl: 'https://example.com/post' };
/** Picked elements as the worker answers them. */
const el = (selector: string, label: string, preview: string): PickedElement => ({ selector, url: PAGE.url, title: 'A post', preview, label });
const TABLE = el('main > table', 'table', '| a | b |');
const CHART = el('main > figure', 'figure.chart', 'Reading pace by chapter');
const QUOTE = el('main > blockquote', 'blockquote', 'A question is a note you can come back to.');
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
  /**
   * What the next picks answer, in order. With none left, a pick waits as
   * the page does, until the panel stops it (Done picking) or `escape()`.
   */
  const picked: Array<PickedElement | Error | Promise<PickedElement>> = [TABLE];
  /** The draft the form keeps, outside it: what it writes after it is gone shows here. */
  const draft = createFormDraft();
  let waiting: ((e: Error) => void) | null = null;
  const cancelled = () => Object.assign(new Error('element picker cancelled'), { name: 'PickerCancelled' });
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
      pick: async (tabId, staged = []) => {
        calls.push(`pick tab=${tabId} staged=${staged.join('|')}`);
        const next = picked.shift();
        if (!next) return new Promise<PickedElement>((_, reject) => (waiting = reject));
        if (next instanceof Error) throw next;
        return await next;
      },
      stopPick: async (tabId) => {
        calls.push(`stopPick tab=${tabId}`);
        waiting?.(cancelled());
        waiting = null;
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
      home={<CaptureForm services={services} draft={draft} />}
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
    draft,
    source,
    access,
    switchTo,
    settingsSaved,
    unmount: view.unmount,
    failWith: (e: unknown) => (fail = e),
    /** The picks to answer next, in order. */
    picks: (...next: Array<PickedElement | Error | Promise<PickedElement>>) => picked.splice(0, picked.length, ...next),
    /** A pick answer still on its way: `answer` settles it. */
    held: () => {
      let answer!: (v: PickedElement | Error) => void;
      const p = new Promise<PickedElement>((resolve, reject) => (answer = (v) => (v instanceof Error ? reject(v) : resolve(v))));
      return { p, answer: (v: PickedElement | Error) => act(async () => answer(v)) };
    },
    /** Esc on the page: the waiting pick ends as cancelled. */
    escape: () =>
      act(async () => {
        waiting?.(cancelled());
        waiting = null;
      }),
  };
}

const submitButton = (name: string) => screen.getByRole('button', { name });
const stanceRadio = (label: string) => within(screen.getByRole('radiogroup', { name: /^Stance/ })).getByRole('radio', { name: stanceName(label) });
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

describe('capture form: on the panel', () => {
  it('sits on the panel itself: no card, no ground of its own; sections 14px apart', async () => {
    setup();
    await ready();
    const form = screen.getByRole('form', { name: 'Capture' });
    expect(form.querySelector('[data-slot="card"]')).toBeNull();
    expect(form.className).not.toMatch(/\bbg-[\w-]+/);
    expect(form.className).toMatch(/\bgap-3\.5\b/);
  });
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
    await waitFor(() => expect(screen.getByRole('radiogroup', { name: /^Stance/ })).toBeTruthy());
    const checked = within(screen.getByRole('radiogroup', { name: /^Stance/ }))
      .getAllByRole('radio')
      .filter((r) => r.getAttribute('aria-checked') === 'true');
    expect(checked).toEqual([]);
  });

  it('unset on page and element unless picked: nothing sent', async () => {
    const w = setup();
    await ready();
    expect(screen.getByText('keys 1 to 5')).toBeTruthy();
    fireEvent.click(submitButton('Capture page'));
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta).not.toHaveProperty('stance');
    pickTab('Element');
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Done picking' }));
    await screen.findByRole('list', { name: 'Staged elements' });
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

describe('capture form: note and stance labels (owner-only notes)', () => {
  it('the owner: the label says it, "Note (optional, private to you)", quieter after the word; no line under the field', async () => {
    setup({ owner: true });
    await ready();
    const note = await screen.findByRole('combobox', { name: 'Note (optional, private to you)' });
    expect(note.getAttribute('aria-describedby')).toBeNull();
    expect(screen.queryByText(OWNER_NOTE_HINT)).toBeNull();
  });

  it.each([
    ['another principal', { owner: false }],
    ['a caller that cannot be read', {}],
  ])('%s: "Note (optional)", and the line under it says who reads notes', async (_, data) => {
    setup(data);
    await ready();
    const note = await screen.findByRole('combobox', { name: 'Note (optional)' });
    await waitFor(() => expect(document.getElementById(note.getAttribute('aria-describedby')!)?.textContent).toBe(RESTRICTED_NOTE_HINT));
  });

  it('stance: "Stance (optional)", the aside quieter', async () => {
    setup();
    await ready();
    const group = screen.getByRole('radiogroup', { name: 'Stance (optional)' });
    const label = document.getElementById(group.getAttribute('aria-labelledby')!)!;
    expect(label.querySelector('span')!.className).toMatch(/\bfont-normal\b.*\btext-muted-foreground\b|\btext-muted-foreground\b.*\bfont-normal\b/);
  });
});

describe('capture form: layout', () => {
  it('kind tabs and what is under them 14px apart', async () => {
    setup();
    await ready();
    expect(tab('Page').closest('[data-slot="tabs"]')!.className).toMatch(/\bgap-3\.5\b/);
  });

  it('Selection: the selected text alone, no page title and address above it', async () => {
    setup();
    await ready();
    pickTab('Selection');
    await waitFor(() => expect(tab('Selection').getAttribute('data-state')).toBe('active'));
    expect(within(screen.getByRole('tabpanel', { name: 'Selection' })).queryByRole('region', { name: 'Current page' })).toBeNull();
  });

  it('Element: no hints, note or stance until an element is staged', async () => {
    setup();
    await ready();
    pickTab('Element');
    await waitFor(() => expect(tab('Element').getAttribute('data-state')).toBe('active'));
    expect(screen.queryByRole('combobox', { name: 'Hints' })).toBeNull();
    expect(screen.queryByRole('combobox', { name: /^Note/ })).toBeNull();
    expect(screen.queryByRole('radiogroup', { name: /^Stance/ })).toBeNull();
  });

  it('the footer action: 38 tall, 18 across, radius 9, semibold', async () => {
    setup();
    await ready();
    const submit = submitButton('Capture page');
    expect(submit.className.split(/\s+/)).toEqual(expect.arrayContaining(['h-[38px]', 'px-[18px]', 'rounded-[9px]', 'font-semibold']));
  });
});

describe('capture form: keyboard', () => {
  it('tab order: kind tabs, hints, note, stance, then the footer: target, submit', async () => {
    setup();
    await ready();
    const order = [
      tab('Page'),
      screen.getByRole('combobox', { name: 'Hints' }),
      screen.getByLabelText(/^Note \(optional/),
      within(screen.getByRole('radiogroup', { name: /^Stance/ })).getAllByRole('radio')[0],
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
    fireEvent.change(screen.getByLabelText(/^Note \(optional/), { target: { value: 'x' } });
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

describe('capture form: Element tab, a list of picked elements sent as one capture', () => {
  const list = () => screen.queryByRole('list', { name: 'Staged elements' });
  const rows = () => (list() ? within(list()!).getAllByRole('listitem') : []);
  const rowTitles = () => rows().map((r) => within(r).getByTestId('staged-title').textContent);
  const submit = () => screen.getByRole('button', { name: /^(Capture|Finish picking first)/ }) as HTMLButtonElement;
  const pickButton = () => screen.getByRole('button', { name: 'Pick an element' }) as HTMLButtonElement;
  const another = () => screen.getByRole('button', { name: '+ Pick another element' }) as HTMLButtonElement;
  const picking = () => screen.queryByRole('region', { name: 'Picking on the page' });

  /** Open the Element tab, pick each of `els` on the page, then Done picking. */
  async function stage(w: ReturnType<typeof setup>, ...els: PickedElement[]) {
    await ready();
    pickTab('Element');
    w.picks(...els);
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(rows()).toHaveLength(els.length));
    fireEvent.click(screen.getByRole('button', { name: 'Done picking' }));
    await waitFor(() => expect(picking()).toBeNull());
  }

  it('design values: primary pick button semibold at radius 9; the picking title 14/18, Done picking 13/16; 44px thumbs; Pick another 13/16 at radius 9', async () => {
    const cls = (el: Element) => el.className.split(/\s+/);
    const w = setup();
    await ready();
    pickTab('Element');
    expect(cls(await screen.findByRole('button', { name: 'Pick an element' }))).toEqual(expect.arrayContaining(['font-semibold', 'rounded-[9px]']));
    const prompt = screen.getByRole('heading', { name: 'Pick parts of this page' }).closest('section, [role=region]')!;
    expect(Array.from(prompt.querySelectorAll('svg path'), (p) => p.getAttribute('d'))).toEqual(['M4 4h5M4 4v5M20 4h-5M20 4v5M4 20h5M4 20v-5', 'M12 11l7 3-3 1.5L14.5 19z']);
    w.picks(CHART);
    fireEvent.click(pickButton());
    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(cls(within(picking()!).getByRole('heading'))).toContain('text-body/[18px]');
    expect(cls(screen.getByRole('button', { name: 'Done picking' }))).toContain('text-small/4');
    const thumb = rows()[0].querySelector('svg[data-thumb]')!;
    expect([thumb.getAttribute('width'), thumb.getAttribute('height')]).toEqual(['44', '44']);
    fireEvent.click(screen.getByRole('button', { name: 'Done picking' }));
    await waitFor(() => expect(picking()).toBeNull());
    expect(cls(another())).toEqual(expect.arrayContaining(['rounded-[9px]', 'text-small/4']));
  });

  it('empty: the pick prompt, and the submit reads Capture 0 elements, off', async () => {
    setup();
    await ready();
    pickTab('Element');
    expect(await screen.findByRole('heading', { name: 'Pick parts of this page' })).toBeTruthy();
    expect(screen.getByText('Click an element on the page to stage it. Pick as many as you like, then send them in one capture.')).toBeTruthy();
    expect(screen.getByText('Esc cancels while picking.')).toBeTruthy();
    expect(pickButton().disabled).toBe(false);
    expect(submit().textContent).toBe('Capture 0 elements');
    expect(submit().disabled).toBe(true);
    expect(list()).toBeNull();
  });

  it('picking: asks for access, then picks with nothing staged; the picking card, Done focused, submit says finish first', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    w.picks();
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(picking()).not.toBeNull());
    expect(sends(w.calls)).toEqual(['access https://example.com/post', 'pick tab=5 staged=']);
    expect(within(picking()!).getByText('Hover to outline an element, click to stage it. Click again to pick more. Nothing is sent yet.')).toBeTruthy();
    expect(within(picking()!).getByText('or press Esc')).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Done picking' }));
    expect(submit().textContent).toBe('Finish picking first');
    expect(submit().disabled).toBe(true);
    expect(w.requests).toEqual([]);
  });

  it('each pick joins the list and the next pick names everything staged; rows have no remove while picking', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    w.picks(CHART, QUOTE);
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(rows()).toHaveLength(2));
    expect(sends(w.calls)).toEqual([
      'access https://example.com/post',
      'pick tab=5 staged=',
      'pick tab=5 staged=main > figure',
      'pick tab=5 staged=main > figure|main > blockquote',
    ]);
    expect(screen.getByText('Staged').parentElement!.textContent).toBe('Staged · 2');
    expect(screen.queryByRole('button', { name: /^Remove/ })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Clear all' })).toBeNull();
  });

  it('Done picking stops the pick in the tab; one staged: its row with Remove, Pick another, Capture element', async () => {
    const w = setup();
    await stage(w, CHART);
    expect(sends(w.calls)).toContain('stopPick tab=5');
    expect(screen.getByText('Staged').parentElement!.textContent).toBe('Staged · 1 element');
    expect(rowTitles()).toEqual(['figure.chart']);
    expect(within(rows()[0]).getByText('Reading pace by chapter')).toBeTruthy();
    expect(within(rows()[0]).queryByTestId('staged-index')).toBeNull();
    expect(screen.getByRole('button', { name: 'Remove figure.chart' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Clear all' })).toBeNull();
    expect(submit().textContent).toBe('Capture element');
    expect(submit().disabled).toBe(false);
    expect(document.activeElement).toBe(another());
  });

  // As drawn: the remove face sits 10px inside the row's edge and 10px after
  // the text. The 32px hit area holds the 28px face 2px in from each side,
  // so the button's wrapper pulls 2px out on both sides.
  it("a staged row's remove face sits on the row's padding: the hit area's 2px margin taken back each side", async () => {
    const w = setup();
    await stage(w, CHART);
    const remove = screen.getByRole('button', { name: 'Remove figure.chart' });
    const wrapper = remove.closest('[data-slot=icon-button]')!;
    expect((wrapper.getAttribute('class') ?? '').split(/\s+/)).toContain('-mx-0.5');
  });

  it('three staged: numbered rows, Clear all, hints applied to all 3, Capture 3 elements sends them as one capture in order', async () => {
    const w = setup();
    await stage(w, CHART, QUOTE, TABLE);
    expect(screen.getByText('Staged').parentElement!.textContent).toBe('Staged · 3 elements, one capture');
    expect(rowTitles()).toEqual(['figure.chart', 'blockquote', 'table']);
    expect(rows().map((r) => within(r).getByTestId('staged-index').textContent)).toEqual(['1', '2', '3']);
    expect(rows().map((r) => r.querySelector('[data-thumb]')!.getAttribute('data-thumb'))).toEqual(['chart', 'quote', 'table']);
    expect(screen.getByRole('button', { name: 'Clear all' })).toBeTruthy();
    const hints = screen.getByRole('combobox', { name: 'Hints · applied to all 3' });
    fireEvent.change(hints, { target: { value: 'reading' } });
    expect(submit().textContent).toBe('Capture 3 elements');
    fireEvent.click(submit());
    await waitFor(() => expect(sends(w.calls)).toContain('submit c1'));
    expect(w.requests).toEqual([
      { kind: 'element', tabId: 5, selectors: ['main > figure', 'main > blockquote', 'main > table'], meta: { hints: ['reading'] } },
    ]);
    expect(await screen.findByText('Captured.')).toBeTruthy();
    await waitFor(() => expect(list()).toBeNull());
    expect(submit().textContent).toBe('Capture 0 elements');
  });

  it('a click on a staged element picks it again: it leaves the list', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    w.picks(CHART, QUOTE, CHART);
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(sends(w.calls)).toContain('pick tab=5 staged=main > blockquote'));
    expect(rowTitles()).toEqual(['blockquote']);
  });

  it('Remove takes one row out; focus goes to the next row, then to Pick another', async () => {
    const w = setup();
    await stage(w, CHART, QUOTE);
    // With several, each Remove names its row's number too: two rows can share a label.
    expect(screen.getAllByRole('button', { name: /^Remove/ }).map((b) => b.getAttribute('aria-label'))).toEqual([
      'Remove 1 · figure.chart',
      'Remove 2 · blockquote',
    ]);
    fireEvent.click(screen.getByRole('button', { name: 'Remove 1 · figure.chart' }));
    expect(rowTitles()).toEqual(['blockquote']);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Remove blockquote' }));
    fireEvent.click(screen.getByRole('button', { name: 'Remove blockquote' }));
    expect(list()).toBeNull();
    expect(document.activeElement).toBe(pickButton());
    expect(w.requests).toEqual([]);
  });

  it('Clear all empties the list: the pick prompt again, focus on Pick an element', async () => {
    const w = setup();
    await stage(w, CHART, QUOTE);
    fireEvent.click(screen.getByRole('button', { name: 'Clear all' }));
    expect(list()).toBeNull();
    expect(screen.getByRole('heading', { name: 'Pick parts of this page' })).toBeTruthy();
    expect(document.activeElement).toBe(pickButton());
  });

  it('the staged count is a status: a remove is announced', async () => {
    const w = setup();
    await stage(w, CHART, QUOTE);
    const status = screen.getByText('Staged').closest('[role="status"]');
    expect(status!.textContent).toBe('Staged · 2 elements, one capture');
    fireEvent.click(screen.getByRole('button', { name: 'Remove 1 · figure.chart' }));
    expect(screen.getByText('Staged').closest('[role="status"]')!.textContent).toBe('Staged · 1 element');
  });

  it('Clear all on a page where picking is off: focus stays in the tab, not lost to the body', async () => {
    const w = setup();
    await stage(w, CHART, QUOTE);
    await w.switchTo({ tabId: 5, title: 'Extensions', url: 'chrome://extensions' });
    fireEvent.click(screen.getByRole('button', { name: 'Clear all' }));
    expect(pickButton().disabled).toBe(true);
    expect(document.activeElement).not.toBe(document.body);
    expect(document.activeElement!.contains(pickButton())).toBe(true);
  });

  it('Esc in the picking card ends picking, as Done picking does', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    const done = await screen.findByRole('button', { name: 'Done picking' });
    fireEvent.keyDown(done, { key: 'Escape' });
    await waitFor(() => expect(sends(w.calls)).toContain('stopPick tab=5'));
    await waitFor(() => expect(picking()).toBeNull());
  });

  it('Pick another element picks on with the list as it is', async () => {
    const w = setup();
    await stage(w, CHART);
    w.picks(QUOTE);
    fireEvent.click(another());
    await waitFor(() => expect(rows()).toHaveLength(2));
    expect(sends(w.calls)).toContain('pick tab=5 staged=main > figure');
  });

  it('Clear on the picker bar empties the list and picking goes on', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    w.picks(CHART, Object.assign(new Error('staged elements cleared'), { name: 'PickerCleared' }), QUOTE);
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(rowTitles()).toEqual(['blockquote']));
    expect(picking()).not.toBeNull();
    expect(sends(w.calls).filter((c) => c.startsWith('pick'))).toEqual([
      'pick tab=5 staged=',
      'pick tab=5 staged=main > figure',
      'pick tab=5 staged=',
      'pick tab=5 staged=main > blockquote',
    ]);
  });

  it('Esc on the page ends picking: no error, the list as it was', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    w.picks(CHART);
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(rows()).toHaveLength(1));
    await w.escape();
    await waitFor(() => expect(picking()).toBeNull());
    expect(screen.queryByRole('alert')).toBeNull();
    expect(rowTitles()).toEqual(['figure.chart']);
    expect(document.activeElement).toBe(another());
  });

  it('a pick that fails otherwise says so and ends picking; the list is kept', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    w.picks(CHART, new Error('no content script'));
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    expect((await screen.findByRole('alert')).textContent).toBe('Something went wrong. Try again.');
    expect(picking()).toBeNull();
    expect(rowTitles()).toEqual(['figure.chart']);
  });

  it(`at ${50} staged a further pick is not added, and the panel says why`, async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    const many = Array.from({ length: 51 }, (_, i) => el(`p:nth-of-type(${i + 1})`, 'p', `para ${i}`));
    w.picks(...many);
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    const limit = await screen.findByText('At most 50 elements go in one capture. Remove one to add another.');
    // Said in a status that was there before it filled, so it is announced.
    expect(limit.closest('[role="status"]')).toBeTruthy();
    expect(rows()).toHaveLength(50);
  });

  it('kept across a switch to another kind tab and back', async () => {
    const w = setup();
    await stage(w, CHART);
    pickTab('Page');
    pickTab('Element');
    expect(rowTitles()).toEqual(['figure.chart']);
    expect(submit().disabled).toBe(false);
  });

  it('kept on another page, but not sent there: submit off until back on the page they were picked on', async () => {
    const w = setup();
    await stage(w, CHART);
    await w.switchTo({ tabId: 5, title: 'Next', url: 'https://example.com/next', captureUrl: 'https://example.com/next' });
    expect(list()!.getAttribute('aria-describedby')).toBe(screen.getByText(PICKED_ELSEWHERE).id);
    expect(submit().disabled).toBe(true);
    await w.switchTo(PAGE);
    expect(screen.queryByText(PICKED_ELSEWHERE)).toBeNull();
    expect(submit().disabled).toBe(false);
  });

  it('Enter in a field submits the list, as on the other tabs', async () => {
    const w = setup();
    await stage(w, CHART, QUOTE);
    fireEvent.submit(screen.getByRole('combobox', { name: 'Hints · applied to all 2' }).closest('form')!);
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].selectors).toEqual(['main > figure', 'main > blockquote']);
  });

  const named = (name: string, message = name) => Object.assign(new Error(message), { name });
  const pickCalls = (w: ReturnType<typeof setup>) => sends(w.calls).filter((c) => c.startsWith('pick'));

  it('Done picking while a pick is on its way: no further pick is asked, picking ends', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    const next = w.held();
    w.picks(CHART, next.p, QUOTE);
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(pickCalls(w)).toHaveLength(2));
    fireEvent.click(screen.getByRole('button', { name: 'Done picking' }));
    await next.answer(named('PickerCancelled', 'element picker cancelled'));
    await waitFor(() => expect(picking()).toBeNull());
    expect(pickCalls(w)).toHaveLength(2);
    expect(rowTitles()).toEqual(['figure.chart']);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('a pick answered just after Done picking joins the list, and no further pick is asked', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    const next = w.held();
    w.picks(next.p, QUOTE);
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(pickCalls(w)).toHaveLength(1));
    fireEvent.click(screen.getByRole('button', { name: 'Done picking' }));
    await next.answer(CHART);
    await waitFor(() => expect(picking()).toBeNull());
    expect(pickCalls(w)).toHaveLength(1);
    expect(rowTitles()).toEqual(['figure.chart']);
  });

  it('the panel going away while a pick is on its way: what it answers is not written, no further pick is asked', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    const next = w.held();
    w.picks(CHART, next.p, QUOTE);
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(pickCalls(w)).toHaveLength(2));
    w.unmount();
    expect(sends(w.calls)).toContain('stopPick tab=5');
    await next.answer(QUOTE);
    await act(async () => undefined);
    expect(pickCalls(w)).toHaveLength(2);
    expect(w.draft.get().elements.map((e) => e.selector)).toEqual(['main > figure']);
  });

  it('a pick that fails otherwise stops the picker in the tab too', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    w.picks(CHART, new Error('Timed out'));
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await screen.findByRole('alert');
    expect(sends(w.calls)).toContain('stopPick tab=5');
  });

  it('a round left idle is asked again with the list as it is: no error, picking goes on', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    w.picks(CHART, named('PickerIdle'), QUOTE);
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(rowTitles()).toEqual(['figure.chart', 'blockquote']));
    expect(pickCalls(w)).toEqual([
      'pick tab=5 staged=',
      'pick tab=5 staged=main > figure',
      'pick tab=5 staged=main > figure',
      'pick tab=5 staged=main > figure|main > blockquote',
    ]);
    expect(picking()).not.toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('another tab becomes active while picking: picking ends in the tab it ran in, no error', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    w.picks(CHART);
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(rows()).toHaveLength(1));
    await w.switchTo({ tabId: 7, title: 'B', url: 'https://b.test/', captureUrl: 'https://b.test/' });
    await waitFor(() => expect(picking()).toBeNull());
    expect(sends(w.calls)).toContain('stopPick tab=5');
    expect(pickCalls(w)).toHaveLength(2);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(rowTitles()).toEqual(['figure.chart']);
  });

  it('the tab moves to another page while picking: picking ends there', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    w.picks();
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(picking()).not.toBeNull());
    await w.switchTo({ ...PAGE, url: 'https://example.com/next', captureUrl: 'https://example.com/next' });
    await waitFor(() => expect(picking()).toBeNull());
    expect(sends(w.calls)).toContain('stopPick tab=5');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('a pick answered after the shown page changed is not written: elements staged on the page shown now stay', async () => {
    const OTHER: Page = { tabId: 7, title: 'B', url: 'https://b.test/', captureUrl: 'https://b.test/' };
    const w = setup({}, OTHER);
    await screen.findByText('B');
    pickTab('Element');
    w.picks({ ...QUOTE, url: OTHER.url });
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(rows()).toHaveLength(1));
    fireEvent.click(screen.getByRole('button', { name: 'Done picking' }));
    await waitFor(() => expect(picking()).toBeNull());
    await w.switchTo(PAGE);
    const next = w.held();
    w.picks(next.p);
    fireEvent.click(screen.getByRole('button', { name: /Pick (an|another) element/ }));
    await waitFor(() => expect(pickCalls(w)).toHaveLength(3));
    await w.switchTo(OTHER);
    await next.answer(CHART);
    await waitFor(() => expect(picking()).toBeNull());
    expect(rowTitles()).toEqual(['blockquote']);
    expect(w.draft.get().elements.map((e) => e.tabId)).toEqual([7]);
  });

  it('a click on a staged element whose selector now reads differently takes that element out, by its place', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    w.picks(CHART, QUOTE, { ...el('main > figure:nth-of-type(2)', 'figure.chart', 'Reading pace by chapter'), stagedIndex: 0 });
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(pickCalls(w)).toHaveLength(4));
    expect(rowTitles()).toEqual(['blockquote']);
    expect(pickCalls(w)[3]).toBe('pick tab=5 staged=main > blockquote');
  });

  it('the panel going away while picking stops the pick in the tab', async () => {
    const w = setup();
    await ready();
    pickTab('Element');
    w.picks();
    fireEvent.click(await screen.findByRole('button', { name: 'Pick an element' }));
    await waitFor(() => expect(picking()).not.toBeNull());
    w.unmount();
    expect(sends(w.calls)).toContain('stopPick tab=5');
  });
});

describe('capture form: hints help', () => {
  it("the syntax help is the field's tooltip and accessible description, not a visible line", async () => {
    setup();
    await ready();
    const hints = screen.getByRole('combobox', { name: 'Hints' });
    expect(hints.getAttribute('title')).toBe(HINTS_HELP);
    const described = (hints.getAttribute('aria-describedby') ?? '').split(' ').map((id) => document.getElementById(id));
    const help = described.find((el) => el?.textContent === HINTS_HELP);
    expect(help).toBeTruthy();
    expect(help!.className.split(/\s+/)).toContain('sr-only');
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
    // Nothing staged yet: the Element tab's own words, never Update.
    expect(await screen.findByRole('button', { name: 'Capture 0 elements' })).toBeTruthy();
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

  it('nothing selected: the prompt only, no hints, note, stance or related (as Element before a pick)', async () => {
    const w = setup();
    w.selected.peek = { text: '', length: 0 };
    await ready();
    pickTab('Selection');
    await screen.findByRole('region', { name: 'Select text on the page' });
    expect(screen.queryByRole('combobox', { name: 'Hints' })).toBeNull();
    expect(screen.queryByRole('combobox', { name: /^Note/ })).toBeNull();
    expect(screen.queryByRole('radiogroup', { name: /^Stance/ })).toBeNull();
    expect(screen.queryByRole('region', { name: 'Related' })).toBeNull();
  });

  it('text selected: hints, note and stance under it', async () => {
    setup();
    await ready();
    pickTab('Selection');
    await screen.findByRole('region', { name: 'Selected text' });
    expect(screen.getByRole('combobox', { name: 'Hints' })).toBeTruthy();
    expect(screen.getByRole('combobox', { name: /^Note/ })).toBeTruthy();
    expect(screen.getByRole('radiogroup', { name: /^Stance/ })).toBeTruthy();
  });

  it('the page selection clears while a note is being typed: the note keeps focus and its text; the fields go once focus leaves them', async () => {
    const w = setup();
    await ready();
    pickTab('Selection');
    await screen.findByRole('region', { name: 'Selected text' });
    const note = screen.getByRole('combobox', { name: /^Note/ }) as HTMLTextAreaElement;
    note.focus();
    fireEvent.change(note, { target: { value: 'half a thought' } });
    w.selected.peek = { text: '', length: 0 };
    await act(async () => void window.dispatchEvent(new Event('focus')));
    await screen.findByRole('region', { name: 'Select text on the page' });
    expect(screen.getByRole('combobox', { name: /^Note/ })).toBe(note);
    expect(document.activeElement).toBe(note);
    expect(note.value).toBe('half a thought');
    expect((submitButton('Capture selection') as HTMLButtonElement).disabled).toBe(true);
    act(() => note.blur());
    await waitFor(() => expect(screen.queryByRole('combobox', { name: /^Note/ })).toBeNull());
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
