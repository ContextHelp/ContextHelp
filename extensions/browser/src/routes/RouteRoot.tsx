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

function RouteView({ home }: { home: ReactNode }) {
  const history = useHistory();
  const location = useLocation();
  const target = useRoute();
  // After a route change, focus moves to the new view (not on first load),
  // so keyboard and screen reader users land where the content changed.
  const view = useRef<HTMLDivElement>(null);
  const first = useRef(true);
  useEffect(() => {
    if (first.current) {
      first.current = false;
      return;
    }
    view.current?.focus();
  }, [location]);
  return (
    <>
      {target?.kind !== 'home' && history.canGoBack() && (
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
}

/**
 * Root of the shared route components, for any surface: the sidebar with
 * memory history, a full-tab page with hash history. Width and height come
 * from the container; it brings the shared stylesheet (src/ui/styles.css).
 */
export function RouteRoot({ history, home, header, view }: RouteRootProps) {
  return (
    <RouterProvider history={history}>
      <div data-testid="route-root" className="flex w-full min-w-0 flex-col gap-2 p-3">
        {header}
        {view ?? <RouteView home={home} />}
      </div>
    </RouterProvider>
  );
}
