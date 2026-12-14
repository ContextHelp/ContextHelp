// The `ctxt` keyword in the address bar (FR-12). Typing after it asks the
// worker's knowledge search (the sidebar search box's own: the profile is
// resolved in the worker, sizes bounded there) for a few rows; Enter opens
// the side panel on the results, or on the object of a picked suggestion.
// What is typed goes to the configured server like any sidebar search.
//
// Enter is a user action: Chrome passes it to the event, Firefox counts a
// picked suggestion as one from 142
// (https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/User_actions).
// The panel opens before anything is awaited, so the window it opens on is
// read ahead, while the user types.
import type { KnowledgeObject } from '../api/types';
import { toObjectSummary } from '../data/view';
import type { KnowledgeService } from '../services/knowledge';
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

export interface OmniboxDeps {
  /** The worker's knowledge search; it ignores a page's profile and reads its own. */
  search: KnowledgeService['search'];
  navigate: NavigateService['navigate'];
  sidepanel: Pick<SidepanelService, 'showSearch'>;
  /** The focused window, for the panel to open on. */
  currentWindowId(): Promise<number | undefined>;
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
  private windowId: number | undefined;
  /** Object ids last suggested: entering one opens the object. */
  private suggested = new Set<string>();

  constructor(private readonly deps: OmniboxDeps) {}

  started(): void {
    this.suggested = new Set();
    this.readWindow();
  }

  changed(text: string, suggest: (rows: Suggestion[]) => void): void {
    this.stop();
    this.readWindow();
    const q = text.trim();
    if (q === '' || q.length > MAX_PARAM) {
      suggest([]);
      return;
    }
    const seq = this.seq;
    this.timer = setTimeout(() => {
      this.timer = undefined;
      void this.deps.search(q, { limit: SUGGESTIONS, profile: null }).then(
        (page) => {
          if (seq !== this.seq) return;
          const rows = page.items.slice(0, SUGGESTIONS);
          this.suggested = new Set(rows.map((o) => o.id));
          suggest(rows.map((o) => ({ content: o.id, description: describeObject(o) })));
        },
        (err: unknown) => console.warn('omnibox: search:', (err as Error)?.name ?? 'error'),
      );
    }, DEBOUNCE_MS);
  }

  /**
   * Open the panel on the current window: a picked suggestion as its
   * object, anything else as a search. Not async before the panel opens.
   */
  entered(text: string, _disposition: string): Promise<void> {
    this.stop();
    const at = this.windowId !== undefined ? { windowId: this.windowId } : {};
    if (this.suggested.has(text)) return this.deps.navigate({ kind: 'object', id: text }, at);
    return this.deps.sidepanel.showSearch(text, at);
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

  private readWindow(): void {
    this.deps.currentWindowId().then(
      (id) => {
        this.windowId = id;
      },
      () => {
        this.windowId = undefined;
      },
    );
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
