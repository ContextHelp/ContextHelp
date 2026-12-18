import { ArrowLeft } from 'lucide-react';
import { useEffect, useRef, type ReactNode } from 'react';
import '../ui/styles.css';
import { Button } from '../ui/primitives/button';
import type { RouteHistory } from './history';
import { RouterProvider, useHistory, useLocation, useNavigate, useRoute } from './router';
import { HOME, type Target } from './targets';
import { BrowseView } from './views/BrowseView';
import { EntityView } from './views/EntityView';
import { ListView } from './views/ListView';
import { ObjectView } from './views/ObjectView';
import { RecentView } from './views/RecentView';
import { ThisPageView } from './views/ThisPageView';

/** The route component for a target; `home` is the surface's own start view. */
function viewFor(t: Target, home: ReactNode): ReactNode {
  switch (t.kind) {
    case 'home':
      return home;
    case 'object':
      return <ObjectView id={t.id} />;
    case 'entity':
      return <EntityView slug={t.slug} />;
    case 'browse':
      return <BrowseView q={t.q} />;
    case 'list':
      return <ListView id={t.id} />;
    case 'page':
      return <ThisPageView />;
    case 'recent':
      return <RecentView />;
  }
}

function NotFound() {
  const navigate = useNavigate();
  return (
    <div className="flex flex-col items-start gap-2">
      <p className="py-2 text-sm text-muted-foreground">Nothing to show here.</p>
      <Button type="button" variant="outline" size="sm" onClick={() => navigate(HOME)}>
        Back to start
      </Button>
    </div>
  );
}

/** Marks a surface's nav (the sidebar's Capture / Recent tabs): a route picked there keeps focus on it. */
export const ROUTE_NAV = { 'data-route-nav': '' } as const;

/**
 * After a route change, focus moves to the new view (not on first load), so
 * keyboard and screen reader users land where the content changed. `shown`
 * is the root's last route: a view remounted by its frame (a tab panel
 * around one route, none around the next) still sees the change, and one
 * remounted on the same route (options closed) leaves focus be.
 */
function RouteView({ home, shown }: { home: ReactNode; shown: { current: string | null } }) {
  const history = useHistory();
  const location = useLocation();
  const target = useRoute();
  const view = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const before = shown.current;
    shown.current = location;
    if (before === null || before === location) return;
    // Picked from the nav: focus stays on its tab, so arrow keys go on through it.
    if (document.activeElement?.closest('[data-route-nav]')) return;
    view.current?.focus();
  }, [location, shown]);
  return (
    <>
      {/* Home and Recent are where the panel's nav goes: no Back on either. */}
      {target?.kind !== 'home' && target?.kind !== 'recent' && history.canGoBack() && (
        <Button type="button" variant="ghost" size="sm" className="self-start" onClick={() => history.back()}>
          <ArrowLeft aria-hidden />
          Back
        </Button>
      )}
      {/* Keyed by path: a view's local state (a search draft) starts fresh per route. */}
      <div key={location} ref={view} tabIndex={-1} className="flex min-w-0 flex-col gap-3 outline-none">
        {target ? viewFor(target, home) : <NotFound />}
      </div>
    </>
  );
}

export interface RouteRootProps {
  history: RouteHistory;
  /** What the home route shows: the surface's start view. */
  home: ReactNode;
  /** Shown above every view (the sidebar's header); none when omitted. */
  header?: ReactNode;
  /** Shown in place of the routed view while set (the sidebar's options); the route stays. */
  view?: ReactNode;
  /** Shown under every view (the sidebar's footer); none when omitted. */
  footer?: ReactNode;
  /** Wraps the view area (the sidebar puts it in the nav's tab panel); as is when omitted. */
  frame?: (view: ReactNode) => ReactNode;
}

/**
 * Root of the shared route components, for any surface: the sidebar with
 * memory history, a full-tab page with hash history. Width comes from the
 * container; it is the viewport's height, the view scrolling in its own
 * region between the header and the footer (so the footer covers nothing
 * and needs no ground of its own). It
 * brings the shared stylesheet (src/ui/styles.css).
 */
export function RouteRoot({ history, home, header, view, footer, frame = (v) => v }: RouteRootProps) {
  const shown = useRef<string | null>(null);
  return (
    <RouterProvider history={history}>
      <div data-testid="route-root" className="flex h-dvh w-full min-w-0 flex-col">
        {header}
        {frame(
          <main className="flex min-h-0 min-w-0 flex-1 flex-col gap-3 overflow-y-auto p-4">
            {view ?? <RouteView home={home} shown={shown} />}
          </main>,
        )}
        {footer}
      </div>
    </RouterProvider>
  );
}
