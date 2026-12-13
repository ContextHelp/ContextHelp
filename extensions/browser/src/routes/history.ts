/**
 * Route history behind one interface: in memory for the sidebar (its URL
 * never changes), in the location hash for a full-tab page. Locations are
 * route paths (src/routes/targets.ts).
 */
export interface RouteHistory {
  location(): string;
  push(path: string): void;
  back(): void;
  /** True when back() returns to a view this history opened. */
  canGoBack(): boolean;
  subscribe(listener: () => void): () => void;
}

function listeners() {
  const set = new Set<() => void>();
  return {
    add(l: () => void) {
      set.add(l);
      return () => void set.delete(l);
    },
    emit: () => set.forEach((l) => l()),
  };
}

/** History held in memory: the sidebar's. */
export function createMemoryHistory(initial = '/'): RouteHistory {
  const stack = [initial];
  const subs = listeners();
  return {
    location: () => stack[stack.length - 1],
    push(path) {
      if (path === stack[stack.length - 1]) return;
      stack.push(path);
      subs.emit();
    },
    back() {
      if (stack.length < 2) return;
      stack.pop();
      subs.emit();
    },
    canGoBack: () => stack.length > 1,
    subscribe: subs.add,
  };
}

/** The window parts hash history reads and writes. */
export type HashWindow = Pick<Window, 'location' | 'history' | 'addEventListener' | 'removeEventListener'>;

/** History in the location hash (`#/objects/o1`): a full-tab page's. */
export function createHashHistory(win: HashWindow): RouteHistory {
  let pushed = 0;
  const subs = listeners();
  const location = () => win.location.hash.replace(/^#/, '') || '/';
  win.addEventListener('hashchange', subs.emit);
  return {
    location,
    push(path) {
      if (path === location()) return;
      pushed += 1;
      win.location.hash = path;
      subs.emit();
    },
    back() {
      if (pushed === 0) return;
      pushed -= 1;
      win.history.back();
    },
    canGoBack: () => pushed > 0,
    subscribe: subs.add,
  };
}
