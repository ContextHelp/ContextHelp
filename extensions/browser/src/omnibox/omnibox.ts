// The `ctxt` keyword in the address bar (FR-12). Typing after it asks for
// a few rows through the lookup gate: only while lookups are in effect for
// a server on this computer that confirmed it keeps no search history, and
// sent with history=false, so a typed prefix is never recorded. Enter opens
// the side panel on the results (an explicit search, recorded as the
// sidebar box's submit is), or on the object of a picked suggestion.
// Nothing goes to the server from a private window, nor while the focused
// window is not known to be a normal one.
//
// Enter is a user action: Chrome passes it to the event, Firefox counts it
// as one from 143 (https://bugzilla.mozilla.org/show_bug.cgi?id=1542358,
// fixed in 143; MDN's User actions page says 142).
// The panel opens before anything is awaited, so the window it opens on is
// read ahead, while the user types; Enter before that read is in sends
// nothing.
import type { KnowledgeObject } from '../api/types';
import { toObjectSummary } from '../data/view';
import type { NavigateService } from '../services/navigate';
import type { SidepanelService } from '../services/page';
import { MAX_PARAM } from '../routes/targets';

/** Rows one omnibox query asks for. */
export const SUGGESTIONS = 5;
/** Quiet time after the last keystroke before a search goes out. */
export const DEBOUNCE_MS = 250;
/** Longest suggestion text, in characters, the ellipsis included. */
export const MAX_DESCRIPTION = 120;

/** One address bar row: `content` comes back to `onInputEntered` when picked. */
export interface Suggestion {
  content: string;
  description: string;
}

interface Event<F> {
  addListener(fn: F): void;
}

/** The part of `chrome.omnibox` / `browser.omnibox` used here. */
export interface OmniboxLike {
  onInputStarted: Event<() => void>;
  onInputChanged: Event<(text: string, suggest: (rows: Suggestion[]) => void) => void>;
  onInputEntered: Event<(text: string, disposition: string) => void>;
  onInputCancelled: Event<() => void>;
}

/** The focused window as read: `incognito` absent when not known. */
export interface FocusedWindow {
  windowId?: number;
  incognito?: boolean;
}

export interface OmniboxDeps {
  /**
   * A search that records no history, through the lookup gate; null when
   * the gate refuses. The profile is the worker's own.
   */
  suggest(q: string, limit: number): Promise<KnowledgeObject[] | null>;
  navigate: NavigateService['navigate'];
  sidepanel: Pick<SidepanelService, 'showSearch'>;
  /** The focused window: where the panel opens, and whether it is private. */
  currentWindow(): Promise<FocusedWindow | undefined>;
}

/** A window known to be a normal one, i.e. one the omnibox may search from. */
function normal(w: FocusedWindow | undefined): w is FocusedWindow & { incognito: false } {
  return w?.incognito === false;
}

// Chrome reads a description as XML: a bare `<` or `&` fails the whole
// suggest call, and escaping them shows the entities verbatim in Firefox.
// Look-alikes read the same on both.
const MARKUP: Record<string, string> = { '<': '‹', '&': '＆' };
const CONTROL = /[\u0000-\u001f\u007f]/g;

/** The row text of an object: the title the sidebar shows, safe for any browser's address bar. */
export function describeObject(o: KnowledgeObject): string {
  const text = toObjectSummary(o)
    .title.replace(CONTROL, '')
    .trim()
    .replace(/[<&]/g, (c) => MARKUP[c]);
  const chars = Array.from(text);
  return chars.length > MAX_DESCRIPTION ? chars.slice(0, MAX_DESCRIPTION - 1).join('') + '…' : text;
}

/**
 * Omnibox state: one debounced search at a time; a response for anything
 * but the latest request is dropped, and so is any after Enter or Escape.
 */
export class Omnibox {
  private timer: ReturnType<typeof setTimeout> | undefined;
  private seq = 0;
  /** The latest read of the focused window, and its answer once in. */
  private read: Promise<FocusedWindow | undefined> = Promise.resolve(undefined);
  private window: { read: Promise<FocusedWindow | undefined>; value: FocusedWindow | undefined } | undefined;
  /** Object ids last suggested: entering one opens the object. */
  private suggested = new Set<string>();

  constructor(private readonly deps: OmniboxDeps) {}

  started(): void {
    this.suggested = new Set();
    this.readWindow();
  }

  /**
   * Suggest rows for `text` after the debounce: the window read is awaited
   * first, and nothing is sent unless it is a normal window.
   */
  changed(text: string, suggest: (rows: Suggestion[]) => void): void {
    this.stop();
    const read = this.readWindow();
    const q = text.trim();
    if (q === '' || q.length > MAX_PARAM) {
      suggest([]);
      return;
    }
    const seq = this.seq;
    this.timer = setTimeout(() => {
      this.timer = undefined;
      void read
        .then((w) => {
          if (seq !== this.seq || !normal(w)) return null;
          return this.deps.suggest(q, SUGGESTIONS);
        })
        .then(
          (items) => {
            if (seq !== this.seq) return;
            const rows = (items ?? []).slice(0, SUGGESTIONS);
            this.suggested = new Set(rows.map((o) => o.id));
            suggest(rows.map((o) => ({ content: o.id, description: describeObject(o) })));
          },
          (err: unknown) => console.warn('omnibox: search:', (err as Error)?.name ?? 'error'),
        );
    }, DEBOUNCE_MS);
  }

  /**
   * Open the panel on the current window: a picked suggestion as its
   * object, anything else as a search. Not async before the panel opens,
   * so it goes only on the latest window read, once in and showing a
   * normal window; else nothing is opened or sent.
   */
  entered(text: string, _disposition: string): Promise<void> {
    this.stop();
    const w = this.window?.read === this.read ? this.window.value : undefined;
    if (!normal(w)) return Promise.resolve();
    const at = w.windowId !== undefined ? { windowId: w.windowId } : {};
    if (this.suggested.has(text)) return this.deps.navigate({ kind: 'object', id: text }, at);
    const q = text.trim();
    if (q === '' || q.length > MAX_PARAM) return Promise.resolve();
    return this.deps.sidepanel.showSearch(q, at);
  }

  cancelled(): void {
    this.stop();
  }

  /** Cancel the pending search and orphan the one in flight. */
  private stop(): void {
    if (this.timer !== undefined) clearTimeout(this.timer);
    this.timer = undefined;
    this.seq++;
  }

  /** Read the focused window afresh; a failed read is an unknown window. */
  private readWindow(): Promise<FocusedWindow | undefined> {
    const read = this.deps.currentWindow().then(
      (w) => w,
      () => undefined,
    );
    this.read = read;
    void read.then((value) => {
      if (this.read === read) this.window = { read, value };
    });
    return read;
  }
}

/** Attach the omnibox listeners; call at the worker's top level. Failures are logged without the query. */
export function registerOmnibox(api: OmniboxLike, omnibox: Omnibox): void {
  api.onInputStarted.addListener(() => omnibox.started());
  api.onInputChanged.addListener((text, suggest) => omnibox.changed(text, suggest));
  api.onInputEntered.addListener((text, disposition) => {
    omnibox.entered(text, disposition).catch((err: unknown) => {
      console.error('omnibox: open:', (err as Error)?.name ?? 'error');
    });
  });
  api.onInputCancelled.addListener(() => omnibox.cancelled());
}
