import type { PanelOpen } from '../panel';
import type { RouteStore, SwitcherStore } from '../routes/handoff';
import { InvalidRoute, parsePath, toPath, type Target } from '../routes/targets';
import type { NavigateService, Opening } from '../services/navigate';

/** A place targets open in: the sidebar, later a full-tab page. */
export interface Surface {
  /** Open `target` (at `path`). Must start any gesture-bound call synchronously. */
  open(target: Target, path: string, at: Opening): Promise<void>;
}

export type Matcher = (target: Target) => boolean;

/**
 * Routes each target to the latest registered surface that claims it, else
 * to the fallback (the sidebar). Not async anywhere before the surface
 * opens: the gesture must still hold when the panel opens.
 */
export class Navigator implements NavigateService {
  private readonly claims: Array<{ surface: Surface; matcher: Matcher }> = [];

  constructor(private readonly fallback: Surface) {}

  /** Claim the targets `matcher` accepts; returns the release. */
  register(surface: Surface, matcher: Matcher): () => void {
    const claim = { surface, matcher };
    this.claims.unshift(claim);
    return () => {
      const i = this.claims.indexOf(claim);
      if (i >= 0) this.claims.splice(i, 1);
    };
  }

  navigate(target: Target, at?: Opening | null): Promise<void> {
    let path: string;
    let opening: Opening;
    try {
      path = toPath(target);
      if (!parsePath(path)) throw new InvalidRoute('navigate: unknown target');
      opening = checkOpening(at);
    } catch (err) {
      return Promise.reject(err);
    }
    const claim = this.claims.find(({ matcher }) => {
      try {
        return matcher(target);
      } catch {
        return false;
      }
    });
    return (claim?.surface ?? this.fallback).open(target, path, opening);
  }
}

/** A browser tab or window id: a safe positive integer. */
function isId(v: unknown): boolean {
  return v === undefined || (Number.isSafeInteger(v) && (v as number) > 0);
}

/**
 * The opening as given over RPC, checked, never coerced. Absent may arrive
 * as null: JSON messaging turns a missing trailing argument into null.
 */
function checkOpening(at: unknown): Opening {
  if (at === undefined || at === null) return {};
  if (typeof at !== 'object') throw new InvalidRoute('navigate: opening must be an object');
  const { tabId, windowId } = at as Record<string, unknown>;
  if (!isId(tabId) || !isId(windowId)) throw new InvalidRoute('navigate: tabId and windowId must be positive integers');
  return { tabId: tabId as number | undefined, windowId: windowId as number | undefined };
}

/**
 * The sidebar as a surface: open the panel first, synchronously (Chrome on
 * the gesture's tab or window, Firefox in the current window, both through
 * the Exo panel primitive; a window instead where the settings ask for one,
 * src/panel.ts), then leave the route for it to take.
 */
export function sidebarSurface(panel: PanelOpen, store: RouteStore): Surface {
  return {
    open(_target, path, at) {
      const opened = panel.open(at);
      const handed = store.set({ path, windowId: at.windowId });
      return Promise.all([opened, handed]).then(() => undefined);
    },
  };
}

/**
 * Open the sidebar's profile list (switch-profile command): open the panel
 * first, synchronously, as `sidebarSurface` does, then leave the request
 * for the sidebar to take. A panel that does not open is asked nothing.
 */
export function sidebarSwitcher(panel: PanelOpen, store: SwitcherStore, now: () => number = Date.now) {
  return (at: Opening): Promise<void> =>
    panel.open(at).then(() => store.set({ ...(at.windowId !== undefined ? { windowId: at.windowId } : {}), at: now() }));
}
