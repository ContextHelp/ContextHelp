// Where ctxt opens, and the toolbar button. There is no popup: a gesture
// (toolbar click, command, menu, omnibox) opens the sidebar page, in the
// browser's side panel (Firefox: sidebar) or, per the "Open ctxt in"
// setting, in a panel-sized popup window (src/open-in.ts). Exo's panel
// primitive does both: open(target, { prefer }) resolves which surface it
// used, and falls back to a window (then a tab) when the native panel is
// missing or rejects.
//
// The open runs synchronously inside the gesture: Chrome and Firefox
// refuse the native panel once the handler has awaited. So the setting and
// the Brave answer are held in memory here, loaded at worker start and
// kept current; nothing is read before panel.open.
import { gestureTab } from './gestures';
import { preferFor, type OpenIn, type PanelPrefer } from './open-in';

/** Where an open lands: Chrome needs a window or tab; Firefox opens in the current window. */
export interface PanelTarget {
  tabId?: number;
  windowId?: number;
}

/** Which surface an open used, as Exo's panel resolves it. */
export interface PanelOpenResult {
  mode: 'panel' | 'window' | 'tab';
  /** The native panel's rejection a window or tab replaced. */
  cause?: unknown;
}

/**
 * The part of Exo's panel primitive the worker uses. The worker
 * entrypoint passes the live one, so app code stays free of CLI imports.
 */
export interface PanelLike {
  open(target?: PanelTarget, options?: { prefer?: PanelPrefer }): Promise<PanelOpenResult>;
  openOnActionClick(enabled?: boolean): Promise<void>;
}

/** How the worker opens ctxt from a gesture: the surface the settings ask for. */
export interface PanelOpen {
  open(target: PanelTarget): Promise<PanelOpenResult>;
}

export interface OpenerOptions {
  /**
   * Brave as this context sees it before the stored answer is in: the
   * worker's own navigator.brave, when it has one.
   */
  braveHint?: boolean;
  /** Where a fallback is reported. */
  warn?: (message: string, cause?: unknown) => void;
}

/** What the opener needs to decide: the setting and whether this is Brave. */
export interface OpenerState {
  openIn: OpenIn;
  brave: boolean;
}

/**
 * Opens ctxt where the settings ask, from memory. Until `load` runs (a
 * gesture that woke the worker comes before any storage read) it asks for
 * what the defaults give: automatic, Brave only when this context can say
 * so itself.
 */
export class PanelOpener implements PanelOpen {
  private state: OpenerState | undefined;
  private readonly settled: Array<(prefer: PanelPrefer) => void> = [];
  private readonly loaded: Promise<void>;
  private resolveLoaded!: () => void;

  constructor(
    private readonly panel: PanelLike,
    private readonly opts: OpenerOptions = {},
  ) {
    this.loaded = new Promise((r) => (this.resolveLoaded = r));
  }

  /** The surface a gesture asks for now. */
  prefer(): PanelPrefer {
    const s = this.state;
    return s ? preferFor(s.openIn, s.brave) : preferFor('auto', this.opts.braveHint ?? false);
  }

  /** Whether the setting and the Brave answer are in memory. */
  get known(): boolean {
    return this.state !== undefined;
  }

  /** Set (or change) what the opener decides from; every subscriber hears the surface. */
  load(next: Partial<OpenerState>): void {
    const base = this.state ?? { openIn: 'auto', brave: this.opts.braveHint ?? false };
    this.state = { ...base, ...next };
    this.resolveLoaded();
    const prefer = this.prefer();
    for (const fn of this.settled) fn(prefer);
  }

  /** Called with the surface on every load. */
  onSettled(fn: (prefer: PanelPrefer) => void): void {
    this.settled.push(fn);
  }

  /** Resolves once `load` has run. */
  whenLoaded(): Promise<void> {
    return this.loaded;
  }

  /**
   * Open ctxt on `target`, synchronously: the platform call runs before
   * this returns. A window or tab in place of the asked surface is
   * reported, never silent.
   */
  open(target: PanelTarget, prefer: PanelPrefer = this.prefer()): Promise<PanelOpenResult> {
    return this.panel.open(target, { prefer }).then((r) => {
      this.report(r, prefer);
      return r;
    });
  }

  private report(r: PanelOpenResult, prefer: PanelPrefer): void {
    const warn = this.opts.warn ?? ((m: string, c?: unknown) => (c === undefined ? console.warn(m) : console.warn(m, c)));
    if (r.cause !== undefined) warn(`panel: the side panel did not open; opened a ${r.mode} instead:`, r.cause);
    else if (r.mode !== prefer) warn(`panel: no ${prefer === 'panel' ? 'side panel' : 'window'} in this browser; opened a ${r.mode} instead`);
  }
}

/** The toolbar action's click event; the browser passes the active tab. */
export interface ActionClicked {
  addListener(fn: (tab?: { id?: number; windowId?: number }) => void): void;
}

/**
 * The toolbar button, registered at the worker's top level on every start
 * (Firefox drops listeners when its background script unloads).
 *
 * Side panel: today's behaviour. Exo's openOnActionClick makes Chrome open
 * the side panel itself and gives Firefox a click listener that toggles
 * the sidebar. Window: that behaviour is turned off, so the browser hands
 * the click to the action listener here, which opens the window. A window
 * needs no user gesture, so a click that woke the worker before the
 * setting was read waits for it.
 */
export function registerToolbar(panel: PanelLike, opener: PanelOpener, clicked: ActionClicked): void {
  const behave = (enabled: boolean) =>
    panel.openOnActionClick(enabled).catch((err: unknown) => {
      console.error('panel: set action-click behaviour:', err);
    });
  void behave(true);
  opener.onSettled((prefer) => void behave(prefer === 'panel'));
  clicked.addListener((tab) => {
    const t = gestureTab(tab);
    const target: PanelTarget = { ...(t?.id !== undefined ? { tabId: t.id } : {}), ...(t?.windowId !== undefined ? { windowId: t.windowId } : {}) };
    const inWindow = () => {
      if (opener.prefer() !== 'window') return;
      opener.open(target, 'window').catch((err: unknown) => console.error('panel: open from the toolbar:', err));
    };
    if (opener.known) inWindow();
    else void opener.whenLoaded().then(inWindow);
  });
}
