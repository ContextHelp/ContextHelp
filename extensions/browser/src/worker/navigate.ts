import type { PanelLike } from '../panel';
import type { RouteStore } from '../routes/handoff';
import { parsePath, toPath, type Target } from '../routes/targets';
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

  navigate(target: Target, at: Opening = {}): Promise<void> {
    let path: string;
    try {
      path = toPath(target);
      if (typeof path !== 'string' || !parsePath(path)) throw new Error('navigate: unknown target');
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
    return (claim?.surface ?? this.fallback).open(target, path, at);
  }
}

/**
 * The sidebar as a surface: open the panel first, synchronously (Chrome on
 * the gesture's tab or window, Firefox in the current window, both through
 * the Exo panel primitive), then leave the route for it to take.
 */
export function sidebarSurface(panel: PanelLike, store: RouteStore): Surface {
  return {
    open(_target, path, at) {
      const opened = panel.open(at);
      const handed = store.set({ path, windowId: at.windowId });
      return Promise.all([opened, handed]).then(() => undefined);
    },
  };
}
